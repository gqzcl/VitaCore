package codexcapture

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const AgyStateVersion = 2

var agyUUIDRe = regexp.MustCompile(`^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

type AgySessionState struct {
	Cursor    int   `json:"cursor"`
	IdleStamp int64 `json:"idle_stamp,omitempty"`
}

type AgyState struct {
	Version  int                        `json:"version"`
	Since    float64                    `json:"since"`
	Sessions map[string]AgySessionState `json:"sessions"`
}

type AgyExchange struct {
	UserIndex   int
	AnswerIndex int
	Question    string
	Answer      string
}

type AgyOutcome int

const (
	AgySent AgyOutcome = iota
	AgySkip
	AgyRetry
)

type AgyScanOptions struct {
	Root      string
	StatePath string
	HomeDir   string
	Deliver   func(ctx context.Context, sid string, ex AgyExchange, cwd string) AgyOutcome
}

type agyRow struct {
	ID        string
	URIs      string
	Status    string
	StepCount int
	Killed    int
	Busy      int
}

type agyStep struct {
	StepIndex int             `json:"step_index"`
	Type      string          `json:"type"`
	Source    string          `json:"source"`
	Status    string          `json:"status"`
	Content   string          `json:"content"`
	CreatedAt string          `json:"created_at"`
	ToolCalls json.RawMessage `json:"tool_calls"`
}

func hasToolCalls(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) && !bytes.Equal(trimmed, []byte("[]"))
}

func saveAgyState(path string, st AgyState) error {
	if st.Sessions == nil {
		st.Sessions = make(map[string]AgySessionState)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".agy-tmp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ResolveAgyCWD maps conversation workspace_uris to a valid non-denied cwd.
// Empty or missing non-denied workspaces fall back to homeDir. Purely denied
// temp/system/sensitive workspace lists return ("", false).
func ResolveAgyCWD(urisStr, homeDir string) (string, bool) {
	fallback := filepath.Clean(homeDir)
	if resolved, err := filepath.EvalSymlinks(fallback); err == nil {
		fallback = filepath.Clean(resolved)
	}
	text := strings.TrimSpace(urisStr)
	if text == "" {
		return fallback, true
	}
	var rawList []string
	if strings.HasPrefix(text, "[") {
		var items []any
		if err := json.Unmarshal([]byte(text), &items); err != nil || len(items) == 0 {
			return fallback, true
		}
		for _, item := range items {
			if s, ok := item.(string); ok {
				rawList = append(rawList, s)
			}
		}
	} else {
		rawList = []string{text}
	}

	var localPaths []string
	var allowedExisting []string
	allowedMissing := false

	for _, item := range rawList {
		if item == "" || strings.ContainsAny(item, "\r\n\x00") {
			continue
		}
		var pathStr string
		switch {
		case strings.HasPrefix(item, "file:///"):
			u, err := url.Parse(item)
			if err != nil || u.Host != "" || u.RawQuery != "" || u.Fragment != "" {
				continue
			}
			pathStr = u.Path
		case strings.HasPrefix(item, "/"):
			pathStr = item
		default:
			continue
		}
		norm := filepath.Clean(pathStr)
		localPaths = append(localPaths, norm)
		if isDeniedPathWithHome(norm, homeDir) {
			continue
		}
		info, err := os.Stat(norm)
		if err == nil && info.IsDir() {
			actual, err := filepath.EvalSymlinks(norm)
			if err != nil {
				continue
			}
			if !isDeniedPathWithHome(actual, homeDir) {
				allowedExisting = append(allowedExisting, filepath.Clean(actual))
			}
		} else {
			allowedMissing = true
		}
	}

	if len(localPaths) > 0 && len(allowedExisting) == 0 && !allowedMissing {
		return "", false
	}
	if len(allowedExisting) > 0 {
		return allowedExisting[0], true
	}
	return fallback, true
}

// ExtractAgyExchanges parses Antigravity transcript_full.jsonl and returns
// completed (user, assistant) pairs whose answer step index is > cursor and
// whose final response timestamp is >= since.
func ExtractAgyExchanges(r io.Reader, since float64, cursor, expected int) ([]AgyExchange, error) {
	reader := bufio.NewReaderSize(r, 128*1024)
	type pendingReq struct {
		index int
		text  string
	}
	var pending *pendingReq
	var candidate *AgyExchange
	var out []AgyExchange
	lastIndex := -1

	for {
		line, err := reader.ReadBytes('\n')
		if err == io.EOF {
			if len(line) > 0 {
				if expected >= 0 {
					return nil, errors.New("partial transcript")
				}
				break
			}
			break
		}
		if err != nil {
			return nil, err
		}
		var step agyStep
		if err := json.Unmarshal(line, &step); err != nil {
			return nil, err
		}
		lastIndex = step.StepIndex
		switch step.Type {
		case "USER_INPUT":
			if candidate != nil && candidate.AnswerIndex > cursor {
				out = append(out, *candidate)
			}
			candidate = nil
			pending = nil
			if step.Source != "USER_EXPLICIT" || step.Status != "DONE" {
				continue
			}
			body, _, found := strings.Cut(step.Content, "</USER_REQUEST>")
			if !found || !strings.HasPrefix(body, "<USER_REQUEST>") {
				continue
			}
			req := strings.TrimSpace(strings.TrimPrefix(body, "<USER_REQUEST>"))
			lower := strings.ToLower(req)
			if req == "" || isPrivate(req) || isNoise(req) ||
				strings.HasPrefix(lower, "<!--") ||
				strings.HasPrefix(lower, "#private") ||
				strings.HasPrefix(lower, "#不记录") {
				continue
			}
			pending = &pendingReq{index: step.StepIndex, text: req}
		case "PLANNER_RESPONSE":
			if pending == nil || step.Source != "MODEL" {
				continue
			}
			candidate = nil
			ans := strings.TrimSpace(step.Content)
			if ans != "" && step.Status == "DONE" && !hasToolCalls(step.ToolCalls) {
				ts, err := time.Parse(time.RFC3339Nano, step.CreatedAt)
				if err == nil && float64(ts.UnixNano())/1e9 >= since {
					candidate = &AgyExchange{
						UserIndex:   pending.index,
						AnswerIndex: step.StepIndex,
						Question:    pending.text,
						Answer:      ans,
					}
				}
			}
		case "ERROR_MESSAGE", "SYSTEM_MESSAGE", "GENERIC", "CANCELLED":
			candidate = nil
		}
	}

	if expected >= 0 && lastIndex+1 != expected {
		return nil, errors.New("transcript not synchronized")
	}
	if candidate != nil && candidate.AnswerIndex > cursor {
		out = append(out, *candidate)
	}
	return out, nil
}

// DeliverToStore submits a completed Antigravity exchange through a shared
// codexcapture.Store so privacy, redaction, queueing, and MCP reuse match Codex.
func DeliverToStore(ctx context.Context, store *Store, sid string, ex AgyExchange, cwd string) AgyOutcome {
	turn := strconv.Itoa(ex.UserIndex)
	session := "agy-" + sid
	out := store.Handle(ctx, Event{
		Name:    "UserPromptSubmit",
		CWD:     cwd,
		Session: session,
		Turn:    turn,
		Prompt:  ex.Question,
	})
	if out.Details != nil && strings.Contains(out.Details.Context, "已暂存") {
		store.Handle(ctx, Event{
			Name:    "Stop",
			CWD:     cwd,
			Session: session,
			Turn:    turn,
			Answer:  ex.Answer,
		})
		return AgySent
	}
	if (out.Details == nil && out.Message == "") ||
		(out.Details != nil && (strings.Contains(out.Details.Context, "本轮不记录") ||
			strings.Contains(out.Details.Context, "已隔离，不记录"))) {
		return AgySkip
	}
	return AgyRetry
}

func agyLogPath(root, sid string) (string, os.FileInfo, bool) {
	folder := filepath.Join(root, "brain", sid)
	sysDir := filepath.Join(folder, ".system_generated")
	logsDir := filepath.Join(sysDir, "logs")
	logFile := filepath.Join(logsDir, "transcript_full.jsonl")
	for _, p := range []string{folder, sysDir, logsDir, logFile} {
		info, err := os.Lstat(p)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return "", nil, false
		}
		if p == logFile {
			if !info.Mode().IsRegular() {
				return "", nil, false
			}
			return logFile, info, true
		}
	}
	return "", nil, false
}

func queryAgyRowsOnce(ctx context.Context, dsn string) ([]agyRow, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	const q = `SELECT conversation_id, workspace_uris, status, step_count, killed, not_fully_idle
		FROM conversation_summaries
		WHERE nesting_depth=0 AND parent_conversation_id=''
		  AND (agent_name='' OR agent_name IS NULL)`
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []agyRow
	for rows.Next() {
		var r agyRow
		if err := rows.Scan(&r.ID, &r.URIs, &r.Status, &r.StepCount, &r.Killed, &r.Busy); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func queryAgyRows(ctx context.Context, root string) ([]agyRow, bool, error) {
	dbPath := filepath.Join(root, "conversation_summaries.db")
	info, err := os.Lstat(dbPath)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return nil, false, nil
	}
	baseURI := (&url.URL{Scheme: "file", Path: dbPath}).String()
	rows, err := queryAgyRowsOnce(ctx, baseURI+"?mode=ro&_pragma=busy_timeout(1000)")
	if err == nil {
		return rows, true, nil
	}
	if _, walErr := os.Stat(dbPath + "-wal"); os.IsNotExist(walErr) {
		if immRows, immErr := queryAgyRowsOnce(ctx, baseURI+"?mode=ro&immutable=1"); immErr == nil {
			return immRows, true, nil
		}
	}
	return nil, true, err
}

func initAgyV2State(ctx context.Context, root, statePath string) (AgyState, error) {
	st := AgyState{
		Version:  AgyStateVersion,
		Since:    float64(time.Now().UnixNano()) / 1e9,
		Sessions: make(map[string]AgySessionState),
	}
	rows, exists, err := queryAgyRows(ctx, root)
	if exists && err == nil {
		for _, r := range rows {
			if !agyUUIDRe.MatchString(r.ID) {
				continue
			}
			if r.Status == "CASCADE_RUN_STATUS_IDLE" && r.Busy == 0 && r.Killed == 0 {
				if _, info, ok := agyLogPath(root, r.ID); ok {
					cursor := r.StepCount - 1
					if cursor < -1 {
						cursor = -1
					}
					st.Sessions[r.ID] = AgySessionState{
						Cursor:    cursor,
						IdleStamp: info.ModTime().UnixNano(),
					}
				}
			}
		}
	}
	return st, saveAgyState(statePath, st)
}

func loadAgyState(ctx context.Context, root, statePath string) (AgyState, bool, error) {
	raw, err := os.ReadFile(statePath)
	if err != nil {
		st, initErr := initAgyV2State(ctx, root, statePath)
		return st, true, initErr
	}
	var st AgyState
	if err := json.Unmarshal(raw, &st); err != nil || st.Version != AgyStateVersion {
		st, initErr := initAgyV2State(ctx, root, statePath)
		return st, true, initErr
	}
	if st.Sessions == nil {
		st.Sessions = make(map[string]AgySessionState)
	}
	return st, false, nil
}

// ScanAntigravity scans top-level idle Antigravity sessions and delivers newly
// completed exchanges after the persisted cursor. Migrating from missing or v1
// state pre-stamps currently idle sessions without backfilling old history.
func ScanAntigravity(ctx context.Context, opts AgyScanOptions) error {
	if opts.Deliver == nil {
		return errors.New("deliver callback required")
	}
	st, initialized, err := loadAgyState(ctx, opts.Root, opts.StatePath)
	if err != nil {
		return err
	}
	if initialized {
		return nil
	}

	rows, exists, err := queryAgyRows(ctx, opts.Root)
	if !exists {
		return nil
	}
	if err != nil {
		return fmt.Errorf("query antigravity db: %w", err)
	}

	sinceNs := int64(st.Since * 1e9)
	var firstErr error
	for _, r := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !agyUUIDRe.MatchString(r.ID) {
			continue
		}
		if r.Status != "CASCADE_RUN_STATUS_IDLE" || r.Busy != 0 || r.Killed != 0 || r.StepCount <= 0 {
			continue
		}
		cwd, ok := ResolveAgyCWD(r.URIs, opts.HomeDir)
		if !ok {
			continue
		}
		logFile, info, ok := agyLogPath(opts.Root, r.ID)
		if !ok {
			continue
		}
		stamp := info.ModTime().UnixNano()
		entry, seen := st.Sessions[r.ID]
		if stamp < sinceNs || (seen && stamp == entry.IdleStamp) {
			continue
		}
		cursor := -1
		if seen {
			cursor = entry.Cursor
		}
		data, err := os.ReadFile(logFile)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		afterInfo, err := os.Lstat(logFile)
		if err != nil || afterInfo.ModTime().UnixNano() != stamp {
			continue
		}
		pairs, err := ExtractAgyExchanges(bytes.NewReader(data), st.Since, cursor, r.StepCount)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		retry := false
		for _, ex := range pairs {
			switch opts.Deliver(ctx, r.ID, ex, cwd) {
			case AgySent, AgySkip:
				cursor = ex.AnswerIndex
				st.Sessions[r.ID] = AgySessionState{Cursor: cursor}
				if err := saveAgyState(opts.StatePath, st); err != nil && firstErr == nil {
					firstErr = err
				}
			case AgyRetry:
				retry = true
				if firstErr == nil {
					firstErr = fmt.Errorf("retry needed for %s:%d", r.ID, ex.UserIndex)
				}
			}
			if retry {
				break
			}
		}
		if !retry {
			st.Sessions[r.ID] = AgySessionState{Cursor: cursor, IdleStamp: stamp}
			if err := saveAgyState(opts.StatePath, st); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

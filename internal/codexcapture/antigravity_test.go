package codexcapture

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func makeTestAgyDB(t *testing.T, root string) *sql.DB {
	t.Helper()
	dbPath := filepath.Join(root, "conversation_summaries.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE conversation_summaries(
		conversation_id TEXT PRIMARY KEY,
		workspace_uris TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT '',
		step_count INTEGER NOT NULL DEFAULT 0,
		killed INTEGER NOT NULL DEFAULT 0,
		not_fully_idle INTEGER NOT NULL DEFAULT 0,
		nesting_depth INTEGER NOT NULL DEFAULT 0,
		parent_conversation_id TEXT NOT NULL DEFAULT '',
		agent_name TEXT NOT NULL DEFAULT ''
	)`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func putAgyRow(t *testing.T, db *sql.DB, sid, uris, status string, count, killed, busy, depth int, parent, agent string) {
	t.Helper()
	_, err := db.Exec(`INSERT OR REPLACE INTO conversation_summaries VALUES(?,?,?,?,?,?,?,?,?)`,
		sid, uris, "CASCADE_RUN_STATUS_"+status, count, killed, busy, depth, parent, agent)
	if err != nil {
		t.Fatal(err)
	}
}

func writeAgyTurns(t *testing.T, root, sid string, turns [][2]string, base time.Time) (string, int) {
	t.Helper()
	logFile := filepath.Join(root, "brain", sid, ".system_generated", "logs", "transcript_full.jsonl")
	if err := os.MkdirAll(filepath.Dir(logFile), 0700); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	idx := 0
	for _, pair := range turns {
		ts := base.Add(time.Duration(idx) * time.Second).UTC().Format(time.RFC3339Nano)
		u, _ := json.Marshal(map[string]any{
			"step_index": idx, "type": "USER_INPUT", "source": "USER_EXPLICIT",
			"status": "DONE", "content": "<USER_REQUEST>" + pair[0] + "</USER_REQUEST>", "created_at": ts,
		})
		sb.Write(u)
		sb.WriteByte('\n')
		idx++
		a, _ := json.Marshal(map[string]any{
			"step_index": idx, "type": "PLANNER_RESPONSE", "source": "MODEL",
			"status": "DONE", "content": pair[1], "created_at": ts,
		})
		sb.Write(a)
		sb.WriteByte('\n')
		idx++
	}
	if err := os.WriteFile(logFile, []byte(sb.String()), 0600); err != nil {
		t.Fatal(err)
	}
	return logFile, idx
}

func TestResolveAgyCWD(t *testing.T) {
	realHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if rh, err := filepath.EvalSymlinks(realHome); err == nil {
		realHome = rh
	}
	fakeHome := t.TempDir()
	fakeHomeRes := fakeHome
	if rh, err := filepath.EvalSymlinks(fakeHome); err == nil {
		fakeHomeRes = rh
	}

	if got, ok := ResolveAgyCWD("", fakeHome); !ok || got != fakeHomeRes {
		t.Fatalf("empty uri: got (%q, %v), want (%q, true)", got, ok, fakeHomeRes)
	}
	if got, ok := ResolveAgyCWD("[]", fakeHome); !ok || got != fakeHomeRes {
		t.Fatalf("empty array: got (%q, %v)", got, ok)
	}
	for _, denied := range []string{
		`["file:///private/var/folders/3w/abc/T/tmp.1/src"]`,
		`["file:///tmp/foo"]`,
		fmt.Sprintf(`["file://%s/.ssh"]`, fakeHomeRes),
		fmt.Sprintf(`["file://%s/Library/Caches"]`, fakeHomeRes),
	} {
		if got, ok := ResolveAgyCWD(denied, fakeHome); ok {
			t.Fatalf("expected %s to be denied, got %q", denied, got)
		}
	}
	mixed := fmt.Sprintf(`["file:///tmp/foo","file://%s/Desktop"]`, realHome)
	if got, ok := ResolveAgyCWD(mixed, realHome); !ok || strings.HasPrefix(got, "/tmp") {
		t.Fatalf("expected mixed uri to allow Desktop/home, got (%q, %v)", got, ok)
	}
	deleted := fmt.Sprintf(`["file://%s/__nonexistent_vitacore_dir__"]`, realHome)
	if got, ok := ResolveAgyCWD(deleted, realHome); !ok || got != realHome {
		t.Fatalf("expected deleted non-denied dir to fall back to home, got (%q, %v)", got, ok)
	}
}

func TestExtractAgyExchanges(t *testing.T) {
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339Nano)
	bigAnswer := strings.Repeat("a", 150*1024)
	lines := []map[string]any{
		{"step_index": 0, "type": "USER_INPUT", "source": "USER_EXPLICIT", "status": "DONE", "content": "<USER_REQUEST>q1</USER_REQUEST>", "created_at": ts},
		{"step_index": 1, "type": "PLANNER_RESPONSE", "source": "MODEL", "status": "DONE", "content": "tool step", "tool_calls": []string{"ls"}, "created_at": ts},
		{"step_index": 2, "type": "PLANNER_RESPONSE", "source": "MODEL", "status": "DONE", "content": bigAnswer, "created_at": ts},
		{"step_index": 3, "type": "USER_INPUT", "source": "USER_EXPLICIT", "status": "DONE", "content": "<USER_REQUEST>err q</USER_REQUEST>", "created_at": ts},
		{"step_index": 4, "type": "PLANNER_RESPONSE", "source": "MODEL", "status": "DONE", "content": "partial", "created_at": ts},
		{"step_index": 5, "type": "CANCELLED", "source": "SYSTEM", "status": "DONE", "content": "", "created_at": ts},
		{"step_index": 6, "type": "USER_INPUT", "source": "USER_EXPLICIT", "status": "DONE", "content": "<USER_REQUEST>#private secret</USER_REQUEST>", "created_at": ts},
		{"step_index": 7, "type": "PLANNER_RESPONSE", "source": "MODEL", "status": "DONE", "content": "hidden", "created_at": ts},
		{"step_index": 8, "type": "USER_INPUT", "source": "USER_EXPLICIT", "status": "DONE", "content": "<USER_REQUEST># Overview\nGenerate 0 to 3 hyperpersonalized suggestions for what this user can do with Codex</USER_REQUEST>", "created_at": ts},
		{"step_index": 9, "type": "PLANNER_RESPONSE", "source": "MODEL", "status": "DONE", "content": "noise", "created_at": ts},
	}
	var sb strings.Builder
	for _, m := range lines {
		b, _ := json.Marshal(m)
		sb.Write(b)
		sb.WriteByte('\n')
	}
	ex, err := ExtractAgyExchanges(strings.NewReader(sb.String()), 0, -1, len(lines))
	if err != nil {
		t.Fatal(err)
	}
	if len(ex) != 1 || ex[0].UserIndex != 0 || ex[0].AnswerIndex != 2 || ex[0].Question != "q1" || ex[0].Answer != bigAnswer {
		t.Fatalf("unexpected exchanges: count=%d", len(ex))
	}
	if _, err := ExtractAgyExchanges(strings.NewReader(sb.String()), 0, -1, len(lines)+1); err == nil {
		t.Fatal("expected out-of-sync error")
	}
	if _, err := ExtractAgyExchanges(strings.NewReader(strings.TrimSuffix(sb.String(), "\n")), 0, -1, len(lines)); err == nil {
		t.Fatal("expected partial transcript error")
	}
}

func TestScanAntigravityEndToEnd(t *testing.T) {
	realHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if rh, err := filepath.EvalSymlinks(realHome); err == nil {
		realHome = rh
	}
	root := t.TempDir()
	statePath := filepath.Join(root, "agy.json")
	db := makeTestAgyDB(t, root)
	ctx := context.Background()

	// Pre-existing v1 state with an old idle session that must NOT be backfilled.
	oldSID := uuid.NewString()
	oldLog, oldCount := writeAgyTurns(t, root, oldSID, [][2]string{{"old q", "old a"}}, time.Now().Add(-time.Hour))
	putAgyRow(t, db, oldSID, "", "IDLE", oldCount, 0, 0, 0, "", "")
	if err := os.WriteFile(statePath, []byte(`{"since":1,"seen":{}}`), 0600); err != nil {
		t.Fatal(err)
	}

	var calls []string
	outcome := AgySent
	deliver := func(_ context.Context, sid string, ex AgyExchange, _ string) AgyOutcome {
		calls = append(calls, fmt.Sprintf("%s:%d:%s", sid, ex.UserIndex, ex.Question))
		return outcome
	}
	opts := AgyScanOptions{Root: root, StatePath: statePath, HomeDir: realHome, Deliver: deliver}

	if err := ScanAntigravity(ctx, opts); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("v1->v2 migration must not backfill, got %v", calls)
	}
	raw, _ := os.ReadFile(statePath)
	var st AgyState
	if err := json.Unmarshal(raw, &st); err != nil || st.Version != AgyStateVersion {
		t.Fatalf("unexpected migrated state: %s (%v)", raw, err)
	}

	// Ensure mtimes are strictly newer than migration `since`.
	time.Sleep(20 * time.Millisecond)
	now := time.Now().UTC()

	// 1. Workspace-less short multi-turn chat -> captured.
	sNoWS := uuid.NewString()
	_, nNoWS := writeAgyTurns(t, root, sNoWS, [][2]string{{"q1", "a1"}, {"q2", "a2"}}, now)
	putAgyRow(t, db, sNoWS, "", "IDLE", nNoWS, 0, 0, 0, "", "")

	// 2. Denied temp dir -> skipped.
	sTmp := uuid.NewString()
	_, nTmp := writeAgyTurns(t, root, sTmp, [][2]string{{"bench q", "bench a"}}, now)
	putAgyRow(t, db, sTmp, `["file:///private/var/folders/3w/abc/T/tmp.1/src"]`, "IDLE", nTmp, 0, 0, 0, "", "")

	// 3. Subagent & named agent -> skipped.
	sSub := uuid.NewString()
	_, nSub := writeAgyTurns(t, root, sSub, [][2]string{{"sub q", "sub a"}}, now)
	putAgyRow(t, db, sSub, "", "IDLE", nSub, 0, 0, 1, sNoWS, "")

	sBrowser := uuid.NewString()
	_, nBr := writeAgyTurns(t, root, sBrowser, [][2]string{{"br q", "br a"}}, now)
	putAgyRow(t, db, sBrowser, "", "IDLE", nBr, 0, 0, 0, "", "browser")

	if err := ScanAntigravity(ctx, opts); err != nil {
		t.Fatal(err)
	}
	want := []string{sNoWS + ":0:q1", sNoWS + ":2:q2"}
	if strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", calls, want)
	}

	// Re-scan produces zero duplicates.
	calls = nil
	if err := ScanAntigravity(ctx, opts); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("expected no duplicates, got %v", calls)
	}

	// Appending a new turn to pre-stamped oldSID captures only the new turn.
	time.Sleep(20 * time.Millisecond)
	_, oldCount = writeAgyTurns(t, root, oldSID, [][2]string{{"old q", "old a"}, {"new q", "new a"}}, now)
	_ = oldLog
	putAgyRow(t, db, oldSID, "", "IDLE", oldCount, 0, 0, 0, "", "")
	if err := ScanAntigravity(ctx, opts); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != oldSID+":2:new q" {
		t.Fatalf("expected appended turn, got %v", calls)
	}

	// Retry keeps cursor; skip advances cursor.
	time.Sleep(20 * time.Millisecond)
	calls = nil
	outcome = AgyRetry
	sRetry := uuid.NewString()
	_, nRetry := writeAgyTurns(t, root, sRetry, [][2]string{{"retry q", "retry a"}}, now)
	putAgyRow(t, db, sRetry, "", "IDLE", nRetry, 0, 0, 0, "", "")
	if err := ScanAntigravity(ctx, opts); err == nil || len(calls) != 1 {
		t.Fatalf("expected retry error and 1 call, got err=%v calls=%v", err, calls)
	}
	outcome = AgySent
	if err := ScanAntigravity(ctx, opts); err != nil || len(calls) != 2 {
		t.Fatalf("expected retry to succeed on second scan, got err=%v calls=%v", err, calls)
	}

	time.Sleep(20 * time.Millisecond)
	calls = nil
	outcome = AgySkip
	sSkip := uuid.NewString()
	_, nSkip := writeAgyTurns(t, root, sSkip, [][2]string{{"skip q", "skip a"}}, now)
	putAgyRow(t, db, sSkip, "", "IDLE", nSkip, 0, 0, 0, "", "")
	if err := ScanAntigravity(ctx, opts); err != nil || len(calls) != 1 {
		t.Fatalf("expected skip advance with 1 call, got err=%v calls=%v", err, calls)
	}
	calls = nil
	outcome = AgySent
	if err := ScanAntigravity(ctx, opts); err != nil || len(calls) != 0 {
		t.Fatalf("expected skipped turn not retried, got err=%v calls=%v", err, calls)
	}
}

func TestDeliverToStoreOutcomes(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if rh, err := filepath.EvalSymlinks(home); err == nil {
		home = rh
	}
	spool := t.TempDir()
	var allowed bool
	var allowErr error
	sent := 0
	s := Store{
		Root: home, Project: true, CaptureAll: true, Dir: spool,
		Allow: func() (bool, error) { return allowed, allowErr },
		Send:  func(context.Context, Pair) (int, error) { sent++; return 2, nil },
	}
	ctx := context.Background()
	sid := uuid.NewString()

	allowed, allowErr = true, nil
	if got := DeliverToStore(ctx, &s, sid, AgyExchange{0, 1, "normal q", "normal a"}, home); got != AgySent || sent != 1 {
		t.Fatalf("expected AgySent, got %v sent=%d", got, sent)
	}
	if got := DeliverToStore(ctx, &s, sid, AgyExchange{2, 3, "#private skip", "no"}, home); got != AgySkip {
		t.Fatalf("expected AgySkip for private, got %v", got)
	}
	allowed, allowErr = false, nil
	if got := DeliverToStore(ctx, &s, sid, AgyExchange{4, 5, "iso q", "iso a"}, home); got != AgySkip {
		t.Fatalf("expected AgySkip for isolated policy, got %v", got)
	}
	allowed, allowErr = false, errors.New("offline")
	if got := DeliverToStore(ctx, &s, sid, AgyExchange{6, 7, "off q", "off a"}, home); got != AgyRetry {
		t.Fatalf("expected AgyRetry for offline error, got %v", got)
	}
}

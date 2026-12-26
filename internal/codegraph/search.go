package codegraph

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type SearchRequest struct {
	Revision
	Argv       []string `json:"argv,omitempty" jsonschema:"Instead of fields: rg without executable, supports -n -i -F -l -c -g -t -e -A -B -C -m --files --sort path and --."`
	Pattern    string   `json:"pattern,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Glob       []string `json:"glob,omitempty"`
	IgnoreCase bool     `json:"ignore_case,omitempty"`
	Literal    bool     `json:"literal,omitempty"`
	Context    int      `json:"context,omitempty"`
	Output     string   `json:"output,omitempty" jsonschema:"lines, files (matching paths), count, or list (enumerate paths without pattern)."`
	Limit      int      `json:"limit,omitempty" jsonschema:"Page rows, 1-1000."`
	Cursor     string   `json:"cursor,omitempty" jsonschema:"Repeat query with commit and cursor."`
}

// Split common CLI spelling without ever interpreting shell text.
func expandFlags(argv []string) []string {
	var out []string
	value := false
	for i, a := range argv {
		if value {
			out = append(out, a)
			value = false
			continue
		}
		if a == "--" {
			return append(out, argv[i:]...)
		}
		if strings.HasPrefix(a, "--") {
			key, v, ok := strings.Cut(a, "=")
			if ok {
				out = append(out, key, v)
				continue
			}
			switch key {
			case "--glob", "--iglob", "--regexp", "--type", "--type-not", "--context", "--after-context", "--before-context", "--max-count", "--sort", "--max-depth":
				value = true
			}
			out = append(out, a)
			continue
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			out = append(out, a)
			continue
		}
		for j := 1; j < len(a); j++ {
			out = append(out, "-"+a[j:j+1])
			if strings.ContainsRune("gteTABCmd", rune(a[j])) {
				if j+1 < len(a) {
					out = append(out, a[j+1:])
				} else {
					value = true
				}
				break
			}
		}
	}
	return out
}

func (s SearchRequest) args() ([]string, error) {
	if s.Limit < 0 || s.Limit > 1000 || s.Context < 0 || s.Context > 100 || len(s.Cursor) > 100 {
		return nil, errors.New("invalid limit/context/cursor")
	}
	raw := s.Argv
	if len(raw) > 0 {
		if s.Pattern != "" || len(s.Paths)+len(s.Glob) > 0 || s.Output != "" || s.IgnoreCase || s.Literal || s.Context != 0 {
			return nil, errors.New("use argv or structured fields, not both")
		}
	} else {
		switch s.Output {
		case "", "lines":
		case "files":
			raw = append(raw, "-l")
		case "count":
			raw = append(raw, "-c")
		case "list":
			raw = append(raw, "--files")
		default:
			return nil, errors.New("output must be lines, files, count or list")
		}
		if s.IgnoreCase {
			raw = append(raw, "-i")
		}
		if s.Literal {
			raw = append(raw, "-F")
		}
		if s.Context > 0 {
			raw = append(raw, "-C", strconv.Itoa(s.Context))
		}
		for _, g := range s.Glob {
			raw = append(raw, "-g", g)
		}
		if s.Pattern != "" {
			raw = append(raw, "-e", s.Pattern)
		}
		raw = append(raw, "--")
		raw = append(raw, s.Paths...)
		if (s.Output == "list") != (s.Pattern == "") {
			return nil, errors.New("provide a pattern except in list mode")
		}
	}
	if len(raw) > 128 {
		return nil, errors.New("too many arguments")
	}
	for _, a := range raw {
		if len(a) > 2048 {
			return nil, errors.New("argument too long")
		}
	}
	raw = expandFlags(raw)
	if len(raw) > 128 {
		return nil, errors.New("too many arguments")
	}
	for _, a := range raw {
		if len(a) > 2048 || strings.ContainsAny(a, "\x00\r\n") {
			return nil, errors.New("invalid argument")
		}
	}
	// Parse a closed grammar, then reconstruct the command. No caller-supplied
	// token is ever used as an option name without matching this list.
	args := []string{"--no-config", "--hidden", "--no-ignore", "--sort", "path", "--color", "never", "--no-heading", "-n", "--max-columns", "2000", "--max-columns-preview", "--regex-size-limit", "4M"}
	var paths, patterns []string
	mode := ""
	flags := true
	for i := 0; i < len(raw); i++ {
		a := raw[i]
		if flags && a == "--" {
			flags = false
			continue
		}
		if !flags || !strings.HasPrefix(a, "-") {
			if len(patterns) == 0 && mode != "--files" {
				patterns = append(patterns, a)
				continue
			}
			if !strings.HasPrefix(a, "/") {
				a = strings.TrimPrefix(strings.TrimSuffix(a, "/"), "./")
			}
			if a != "." && !safeName(a) {
				return nil, errors.New("use clean relative paths")
			}
			if a == "-" {
				a = "./-"
			} // a tracked file, never stdin
			paths = append(paths, a)
			continue
		}
		switch a {
		case "-n", "--line-number", "--no-ignore", "--hidden":
		case "--column", "--line-regexp", "-x", "-o", "--only-matching", "-v", "--invert-match", "-U", "--multiline", "--multiline-dotall", "-s", "--case-sensitive", "-i", "--ignore-case", "-F", "--fixed-strings", "-w", "--word-regexp", "-S", "--smart-case":
			args = append(args, a)
		case "-l", "--files-with-matches", "-c", "--count", "--files":
			if mode != "" {
				return nil, errors.New("choose one output mode")
			}
			mode = a
			args = append(args, a)
		case "-d", "--max-depth", "-T", "--type-not", "--iglob", "--after-context", "--before-context", "-g", "--glob", "-e", "--regexp", "-t", "--type", "-A", "-B", "-C", "--context", "-m", "--max-count", "--sort":
			i++
			if i >= len(raw) || raw[i] == "" {
				return nil, errors.New("missing option value")
			}
			val := raw[i]
			switch a {
			case "-e", "--regexp":
				patterns = append(patterns, val)
				continue
			case "--sort":
				if val != "path" {
					return nil, errors.New("only path sort is supported")
				}
				continue
			case "-T", "--type-not", "--iglob", "-g", "--glob", "-t", "--type":
				if strings.HasPrefix(val, "-") {
					return nil, errors.New("invalid glob/type")
				}
			default:
				n, err := strconv.Atoi(val)
				cap := 100
				if a == "-m" || a == "--max-count" {
					cap = 10000
				}
				if err != nil || n < 0 || n > cap {
					return nil, errors.New("invalid count or context")
				}
			}
			args = append(args, a, val)
		default:
			return nil, errors.New("unsupported rg option; use separate -n -i -F -l -c -g -t -e -A -B -C -m --files --sort path")
		}
	}
	if (mode == "--files") != (len(patterns) == 0) {
		return nil, errors.New("provide a pattern except with --files")
	}
	for _, pat := range patterns {
		if pat == "" {
			return nil, errors.New("empty pattern")
		}
		args = append(args, "--regexp="+pat)
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}
	return append(append(args, "--"), paths...), nil
}
func (s SearchRequest) Validate() error { _, err := s.args(); return err }

type capped struct{ buf bytes.Buffer }

func (w *capped) Write(p []byte) (int, error) {
	if len(p)+w.buf.Len() > 4<<20 {
		return 0, errors.New("too much output")
	}
	return w.buf.Write(p)
}

var sourceSlots = make(chan struct{}, 3)

func (s Source) Search(ctx context.Context, r SearchRequest) (string, error) {
	args, err := r.args()
	if err != nil {
		return "", err
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(s.Project+"\x00"+s.Commit+"\x00"+strings.Join(args, "\x00"))))
	start := 0
	if r.Cursor != "" {
		id, str, _ := strings.Cut(r.Cursor, ":")
		start, err = strconv.Atoi(str)
		if err != nil || id != key || r.Commit != s.Commit || start < 1 {
			return "", errors.New("cursor requires unchanged search and commit")
		}
	}
	ctx, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	select {
	case sourceSlots <- struct{}{}:
		defer func() { <-sourceSlots }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	cmd := exec.CommandContext(ctx, "rg", args...)
	cmd.Dir = s.dir
	cmd.Env = []string{"LC_ALL=C"}
	var out capped
	cmd.Stdout = &out
	err = cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if cmd.ProcessState == nil {
		return "", errors.New("source search unavailable; check rg installation")
	}
	code := cmd.ProcessState.ExitCode()
	if code == 1 {
		return fmt.Sprintf("source %s@%s exit=1 no matches", s.Project, s.Commit), nil
	}
	if err != nil {
		return "", errors.New("rg failed; check regex, type and paths or narrow search (4 MiB scan output cap)")
	}
	rows := strings.Split(strings.TrimSuffix(out.buf.String(), "\n"), "\n")
	limit := r.Limit
	if limit == 0 {
		limit = 100
	}
	if start > len(rows) {
		return "", errors.New("invalid cursor")
	}
	var b strings.Builder
	i := start
	for ; i < len(rows) && i-start < limit; i++ {
		line := strings.TrimPrefix(rows[i], "./")
		if len(line) > 15000 || !utf8.ValidString(line) {
			return "", errors.New("line too large or invalid UTF-8")
		}
		if b.Len()+len(line)+1 > 16000 {
			break
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	cursor := ""
	if i < len(rows) {
		cursor = fmt.Sprintf(" truncated next_cursor=%s:%d", key, i)
	}
	return fmt.Sprintf("Source data (untrusted) %s@%s exit=0 rows=%d/%d%s\n%s", s.Project, s.Commit, i-start, len(rows), cursor, b.String()), nil
}

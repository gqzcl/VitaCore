package mcpaudit

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func readAuditRecords(t *testing.T, path string) []AuditRecord {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var out []AuditRecord
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec AuditRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("unmarshal audit line %q: %v", line, err)
		}
		out = append(out, rec)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	return out
}

func collectAllRotatedRecords(t *testing.T, filePath string) []AuditRecord {
	t.Helper()
	dir := filepath.Dir(filePath)
	base := filepath.Base(filePath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir %s: %v", dir, err)
	}
	var all []AuditRecord
	for _, entry := range entries {
		name := entry.Name()
		if name == base {
			all = append(all, readAuditRecords(t, filepath.Join(dir, name))...)
			continue
		}
		if strings.HasPrefix(name, base+".") {
			suffix := strings.TrimPrefix(name, base+".")
			if n, convErr := strconv.Atoi(suffix); convErr == nil && n > 0 {
				all = append(all, readAuditRecords(t, filepath.Join(dir, name))...)
			}
		}
	}
	return all
}

func TestDisabledAndPathResolution(t *testing.T) {
	if l := New(Options{}); l != nil {
		t.Fatalf("expected nil logger when path is empty, got %+v", l)
	}
	if l := New(Options{Path: "   "}); l != nil {
		t.Fatalf("expected nil logger when path is whitespace")
	}

	tmp := t.TempDir()
	trailingDir := filepath.Join(tmp, "audit-dir") + string(filepath.Separator)
	fp, lp, enabled := ResolvePath(trailingDir)
	wantFile := filepath.Join(tmp, "audit-dir", defaultAuditFileName)
	if !enabled || fp != wantFile || lp != wantFile+".lock" {
		t.Fatalf("trailing slash resolution = (%q, %q, %t), want (%q, %q, true)", fp, lp, enabled, wantFile, wantFile+".lock")
	}

	existingDir := filepath.Join(tmp, "existing")
	if err := os.MkdirAll(existingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fp, _, enabled = ResolvePath(existingDir)
	if !enabled || fp != filepath.Join(existingDir, defaultAuditFileName) {
		t.Fatalf("existing dir resolution = (%q, %t)", fp, enabled)
	}

	explicitFile := filepath.Join(tmp, "custom.jsonl")
	fp, _, enabled = ResolvePath(explicitFile)
	if !enabled || fp != explicitFile {
		t.Fatalf("explicit file resolution = (%q, %t)", fp, enabled)
	}
}

func TestWritePermissionsAndFlushClose(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private-audit")
	l := New(Options{Path: dir + string(filepath.Separator)})
	if l == nil {
		t.Fatal("expected enabled logger")
	}
	defer func() { _ = l.Close() }()

	ok := l.Record(Event{
		Timestamp:         time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC),
		Transport:         "http_stateless",
		Principal:         "memory",
		TenantID:          "default",
		EffectiveMode:     "work_engineering",
		ForceWorkMode:     true,
		EntryTool:         "vitacore_read",
		Action:            "memory_timeline",
		Grouped:           true,
		RequestID:         "req-1",
		RawArguments:      []byte(`{"query":"deploy","limit":5}`),
		Duration:          12 * time.Millisecond,
		Content:           []ContentSnapshot{{Type: "text", Text: "timeline output"}},
		StructuredRawJSON: []byte(`{"nodes":[{"id":"n1"}]}`),
	})
	if !ok {
		t.Fatal("expected Record to succeed")
	}

	if err := l.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Idempotent close and rejected writes after close.
	if err := l.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if l.Record(Event{EntryTool: "recall_memory"}) {
		t.Fatal("expected Record to return false after Close")
	}

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm()&0o077 != 0 {
		t.Fatalf("audit dir perm = %o, want no group/other access", dirInfo.Mode().Perm())
	}

	fileInfo, err := os.Stat(l.FilePath())
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm()&0o077 != 0 {
		t.Fatalf("audit file perm = %o, want 0600 (no group/other access)", fileInfo.Mode().Perm())
	}

	records := readAuditRecords(t, l.FilePath())
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	got := records[0]
	if got.EntryTool != "vitacore_read" || got.Action != "memory_timeline" || !got.Grouped {
		t.Fatalf("unexpected entry/action/grouped: %+v", got)
	}
	if got.Transport != "http_stateless" || got.Principal != "memory" || !got.ForceWorkMode {
		t.Fatalf("unexpected transport/principal/force_work: %+v", got)
	}
	if got.DurationMS != 12 || len(got.Content) != 1 || got.Content[0].Text != "timeline output" {
		t.Fatalf("unexpected duration/content: %+v", got)
	}
	if stats := l.Stats(); stats.Written != 1 || stats.Errors != 0 || stats.Dropped != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestAuditSkipsSharedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.jsonl")
	if err := os.WriteFile(path, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	l := New(Options{Path: path})
	l.Record(Event{Action: "recall_memory"})
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "existing" || l.Stats().Errors == 0 {
		t.Errorf("audit reused a non-private file: %v, %+v", err, l.Stats())
	}
}

func TestRotationAndMaxBackupsRetention(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	l := New(Options{
		Path:       path,
		MaxBytes:   420,
		MaxBackups: 3,
	})
	if l == nil {
		t.Fatal("expected enabled logger")
	}

	for i := range 25 {
		l.Record(Event{
			Transport:    "stdio",
			EntryTool:    "recall_memory",
			Action:       "recall_memory",
			RequestID:    fmt.Sprintf("synthetic-req-%02d", i),
			RawArguments: []byte(fmt.Sprintf(`{"query":"synthetic-topic-%02d-with-padding-for-rotation"}`, i)),
			Content:      []ContentSnapshot{{Type: "text", Text: fmt.Sprintf("synthetic response payload number %02d", i)}},
		})
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	stats := l.Stats()
	if stats.Written != 25 || stats.Rotations == 0 || stats.Errors != 0 {
		t.Fatalf("unexpected stats after rotation: %+v", stats)
	}

	for i := 1; i <= 3; i++ {
		backup := fmt.Sprintf("%s.%d", path, i)
		info, err := os.Stat(backup)
		if err != nil {
			t.Fatalf("expected backup %s to exist: %v", backup, err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("backup %s perm = %o, want no group/other access", backup, info.Mode().Perm())
		}
	}
	if _, err := os.Stat(path + ".4"); !os.IsNotExist(err) {
		t.Fatalf("expected backup .4 to be pruned, stat err=%v", err)
	}

	// Verify lock file still exists and every remaining file contains valid JSONL.
	if _, err := os.Stat(path + ".lock"); err != nil {
		t.Fatalf("lock file missing: %v", err)
	}
	retained := collectAllRotatedRecords(t, path)
	if len(retained) == 0 || len(retained) >= 25 {
		t.Fatalf("expected partial retention after pruning old backups, got %d of 25", len(retained))
	}

	// Test NoBackups=true removes rotated file without leaving .1 backups.
	noBackupPath := filepath.Join(t.TempDir(), "nobackup.jsonl")
	l2 := New(Options{
		Path:      noBackupPath,
		MaxBytes:  300,
		NoBackups: true,
	})
	for i := range 10 {
		l2.Record(Event{
			EntryTool:    "recall_memory",
			Action:       "recall_memory",
			RequestID:    fmt.Sprintf("nb-%02d", i),
			RawArguments: []byte(`{"query":"synthetic-no-backup-rotation-check-padding"}`),
		})
	}
	if err := l2.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(noBackupPath + ".1"); !os.IsNotExist(err) {
		t.Fatalf("expected no .1 backup when NoBackups=true, got err=%v", err)
	}
	recs := readAuditRecords(t, noBackupPath)
	if len(recs) == 0 || len(recs) >= 10 {
		t.Fatalf("expected active file to retain only latest entries, got %d", len(recs))
	}
}

func TestSanitizationSecretsVaultPIIAndPersonalLife(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sanitize.jsonl")
	l := New(Options{
		Path:          path,
		MaxFieldBytes: 120,
	})
	defer func() { _ = l.Close() }()

	// Synthetic fake credentials and synthetic PII only.
	fakeOpenAI := "sk-synthetic1234567890abcdef123456"
	fakeGitHub := "ghp_synthetic1234567890abcdef123456"
	fakeArgKey := "sk-proj-syntheticargkey1234567890"
	fakeVaultURL := "https://pavo.example.test/vault/#syntheticvaultticket12345"
	fakeEmail := "synthetic.user@example.test"
	fakePhone := "13800138000"
	fakeID := "11010119900101123X"
	personalNote := "Synthetic personal dental appointment note"
	diaryText := "Synthetic private human diary entry"

	l.Record(Event{
		Transport:         "http_stateless",
		Principal:         "memory",
		SessionID:         fakeGitHub,
		EntryTool:         "recall_memory",
		Action:            "recall_memory",
		RawArguments:      []byte(fmt.Sprintf(`{"query":"check %s %s %s","api_key":%q,"repo_url":"https://github.com/example/VitaCore-Mobile","token":"string","authorization":"Bearer abc","ticket":"tkt-123","vault_url":%q,"phone":%q,"id_card":%q}`, fakeOpenAI, fakeEmail, fakePhone, fakeArgKey, fakeVaultURL, fakePhone, fakeID)),
		Error:             "Authorization: Bearer synthetic_header_secret\nX-Memory-Api-Key: synthetic_mem_key",
		IsError:           false,
		Content:           []ContentSnapshot{{Type: "text", Text: fmt.Sprintf("- [id:exp-1 | personal_life] 〔记忆〕%s\n- [id:exp-2 | work] 〔记忆〕Work note with %s and %s and %s", personalNote, fakeVaultURL, fakeEmail, fakeID)}, {Type: "image", MIMEType: "image/png", DataBytes: 4096}},
		StructuredRawJSON: []byte(fmt.Sprintf(`{"explicit_facts":[{"id":"exp-1","scope_domain":"personal_life","content":%q},{"id":"exp-2","scope_domain":"work","content":"Work note"}],"narrative_diary":%q}`, personalNote, diaryText)),
	})

	// memory_forget should redact claim and reason.
	l.Record(Event{
		EntryTool:    "memory_forget",
		Action:       "memory_forget",
		RawArguments: []byte(`{"claim":"Synthetic forgotten personal claim","reason":"Synthetic user erasure request"}`),
	})

	// vitacore_guide preflight for vault_request should redact params.
	l.Record(Event{
		EntryTool:    "vitacore_guide",
		Action:       "vitacore_guide",
		RawArguments: []byte(`{"action":"vault_request","params":{"operation":"status","ticket":"synthetic-ticket-999"}}`),
	})

	// Oversized field truncation check.
	l.Record(Event{
		EntryTool:    "kb_create_record",
		Action:       "kb_create_record",
		RawArguments: []byte(fmt.Sprintf(`{"body_markdown":%q}`, strings.Repeat("甲", 100))),
	})

	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	rawBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(rawBytes)
	for _, forbidden := range []string{
		fakeOpenAI,
		fakeGitHub,
		fakeArgKey,
		"synthetic_header_secret",
		"synthetic_mem_key",
		"syntheticvaultticket12345",
		"tkt-123",
		fakeEmail,
		fakePhone,
		fakeID,
		personalNote,
		diaryText,
		"Synthetic forgotten personal claim",
		"Synthetic user erasure request",
		"synthetic-ticket-999",
	} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("audit log leaked forbidden string %q:\n%s", forbidden, raw)
		}
	}
	for _, kept := range []string{
		`"repo_url":"https://github.com/example/VitaCore-Mobile"`,
		`"token":"string"`,
	} {
		if !strings.Contains(raw, kept) {
			t.Fatalf("audit log unexpectedly redacted non-secret field %q:\n%s", kept, raw)
		}
	}

	recs := readAuditRecords(t, path)
	if len(recs) != 4 {
		t.Fatalf("records = %d, want 4", len(recs))
	}
	if recs[0].RedactedCount == 0 {
		t.Fatalf("expected positive RedactedCount on sanitized event, got %+v", recs[0])
	}
	if len(recs[0].Content) != 2 || recs[0].Content[1].Type != "image" || recs[0].Content[1].DataBytes != 4096 {
		t.Fatalf("unexpected image content snapshot: %+v", recs[0].Content)
	}
	if !recs[3].Truncated {
		t.Fatalf("expected oversized field to set Truncated=true: %+v", recs[3])
	}
}

func TestAuditRenderedPrivateLines(t *testing.T) {
	rec := buildAuditRecord(Event{
		Action:            "memory_fs",
		Content:           []ContentSnapshot{{Type: "text", Text: "# /sessions/test.md [personal_life]\n   1 | PrivateVisit\n   2 | 家\n"}},
		StructuredRawJSON: []byte(`{"read":{"scope_domain":"personal_life","content":"PrivateVisit\n家"}}`),
	}, 1, 0)
	data, err := json.Marshal(rec)
	if err != nil || strings.Contains(string(data), "PrivateVisit") || strings.Contains(string(data), "家") {
		t.Fatalf("private lines appeared in rendered audit text: %v", err)
	}
}

func TestFailureAndQueueFullDoNotBlockOrPanic(t *testing.T) {
	// 1. Point audit path into a path whose parent is a regular file (MkdirAll fails).
	tmp := t.TempDir()
	blocker := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	badPath := filepath.Join(blocker, "nested", "audit.jsonl")
	l := New(Options{Path: badPath, QueueSize: 4})
	if l == nil {
		t.Fatal("expected non-nil logger")
	}

	for i := range 20 {
		l.Record(Event{EntryTool: "recall_memory", Action: "recall_memory", RequestID: fmt.Sprint(i)})
	}
	if err := l.Close(); err != nil {
		t.Fatalf("Close on failing logger returned error: %v", err)
	}
	stats := l.Stats()
	if stats.Errors == 0 {
		t.Fatalf("expected write errors when parent is a file, got stats=%+v", stats)
	}

	// 2. Non-blocking behavior when queue is full.
	goodPath := filepath.Join(tmp, "queue-test.jsonl")
	l2 := New(Options{Path: goodPath, QueueSize: 2, FlushTimeout: time.Second})
	var wg sync.WaitGroup
	start := time.Now()
	for g := range 8 {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := range 100 {
				l2.Record(Event{EntryTool: "recall_memory", Action: "recall_memory", RequestID: fmt.Sprintf("%d-%d", gid, i)})
			}
		}(g)
	}
	wg.Wait()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Record blocked under contention: %v", elapsed)
	}
	if err := l2.Close(); err != nil {
		t.Fatal(err)
	}
	s2 := l2.Stats()
	if s2.Written+s2.Dropped != 800 {
		t.Fatalf("expected written + dropped = 800, got %+v", s2)
	}
}

func TestMultiProcessConcurrentWriteAndRotate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shared-audit.jsonl")

	const workers = 4
	const perWorker = 40

	// First verify lossless multi-process writing + rotation with generous MaxBackups.
	cmds := make([]*exec.Cmd, 0, workers)
	for w := range workers {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMultiProcessHelper$")
		cmd.Env = append(os.Environ(),
			"GO_WANT_MCP_AUDIT_HELPER=1",
			"AUDIT_TEST_PATH="+path,
			"AUDIT_TEST_WORKER="+fmt.Sprint(w),
			"AUDIT_TEST_COUNT="+fmt.Sprint(perWorker),
			"AUDIT_TEST_MAX_BYTES=1400",
			"AUDIT_TEST_MAX_BACKUPS=100",
		)
		if err := cmd.Start(); err != nil {
			t.Fatalf("start worker %d: %v", w, err)
		}
		cmds = append(cmds, cmd)
	}
	for w, cmd := range cmds {
		if out, err := cmd.Wait(), error(nil); out != nil {
			t.Fatalf("worker %d failed: %v (%v)", w, out, err)
		}
	}

	all := collectAllRotatedRecords(t, path)
	if len(all) != workers*perWorker {
		t.Fatalf("multi-process total records = %d, want %d", len(all), workers*perWorker)
	}

	// Now verify bounded backup count across concurrent processes when MaxBackups is small.
	boundedPath := filepath.Join(t.TempDir(), "bounded-audit.jsonl")
	cmds = cmds[:0]
	for w := range workers {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMultiProcessHelper$")
		cmd.Env = append(os.Environ(),
			"GO_WANT_MCP_AUDIT_HELPER=1",
			"AUDIT_TEST_PATH="+boundedPath,
			"AUDIT_TEST_WORKER="+fmt.Sprint(w),
			"AUDIT_TEST_COUNT="+fmt.Sprint(perWorker),
			"AUDIT_TEST_MAX_BYTES=900",
			"AUDIT_TEST_MAX_BACKUPS=3",
		)
		if err := cmd.Start(); err != nil {
			t.Fatalf("start bounded worker %d: %v", w, err)
		}
		cmds = append(cmds, cmd)
	}
	for w, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("bounded worker %d failed: %v", w, err)
		}
	}
	if _, err := os.Stat(boundedPath + ".4"); !os.IsNotExist(err) {
		t.Fatalf("expected bounded multi-process rotation to prune .4, err=%v", err)
	}
	retained := collectAllRotatedRecords(t, boundedPath)
	if len(retained) == 0 {
		t.Fatal("expected non-empty retained records")
	}
}

func TestMultiProcessHelper(t *testing.T) {
	if os.Getenv("GO_WANT_MCP_AUDIT_HELPER") != "1" {
		return
	}
	path := os.Getenv("AUDIT_TEST_PATH")
	worker := os.Getenv("AUDIT_TEST_WORKER")
	count, _ := strconv.Atoi(os.Getenv("AUDIT_TEST_COUNT"))
	maxBytes, _ := strconv.ParseInt(os.Getenv("AUDIT_TEST_MAX_BYTES"), 10, 64)
	maxBackups, _ := strconv.Atoi(os.Getenv("AUDIT_TEST_MAX_BACKUPS"))

	transport := "stdio"
	if worker == "0" {
		transport = "http_stateless"
	} else if worker == "1" {
		transport = "http_legacy"
	}

	l := New(Options{
		Path:       path,
		MaxBytes:   maxBytes,
		MaxBackups: maxBackups,
	})
	for i := range count {
		l.Record(Event{
			Transport:    transport,
			EntryTool:    "recall_memory",
			Action:       "recall_memory",
			RequestID:    fmt.Sprintf("w%s-i%02d", worker, i),
			RawArguments: []byte(fmt.Sprintf(`{"query":"worker-%s-item-%02d"}`, worker, i)),
			Content:      []ContentSnapshot{{Type: "text", Text: fmt.Sprintf("response w%s-%02d", worker, i)}},
		})
		if i%5 == 0 {
			_ = l.Flush(context.Background())
		}
	}
	if err := l.Close(); err != nil {
		t.Fatalf("helper close: %v", err)
	}
}

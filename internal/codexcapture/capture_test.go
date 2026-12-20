package codexcapture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProjectBoundary(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	nested := filepath.Join(project, "src")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "outside")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	store := Store{Root: root, Project: true}
	if !store.Accepts(project) || store.Accepts(nested) || store.Accepts(link) || store.Accepts(root) || Matches(root, project) {
		t.Fatal("invalid project capture boundary")
	}
}

func fixture(t *testing.T) (Store, Event) {
	t.Helper()
	root := t.TempDir()
	cwd := filepath.Join(root, "2026-12-13", "chat")
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	return Store{Root: root, Dir: filepath.Join(root, "spool"), Allow: func() (bool, error) { return true, nil }, Send: func(context.Context, Pair) (int, error) { t.Fatal("unexpected delivery"); return 0, nil }}, Event{Name: "UserPromptSubmit", CWD: cwd, Session: "s1", Turn: "t1", Prompt: "一起整理书签 ghp_privateexample1234567890ab <vitacore_ephemeral>hidden</vitacore_ephemeral>"}
}

func TestPairAndRetry(t *testing.T) {
	ctx := context.Background()
	s, e := fixture(t)
	calls := 0
	var last Pair
	s.Send = func(_ context.Context, p Pair) (int, error) {
		calls++
		if p.Session != "codex:s1:t1" || !strings.Contains(p.Prompt, "整理书签") || strings.Contains(p.Prompt, "privateexample") || strings.Contains(p.Prompt, "hidden") || strings.Contains(p.Answer, "privatereply") || strings.Contains(p.Answer, "secret-reference") {
			t.Fatal("bad payload")
		}
		if calls == 1 {
			last = p
			return 0, errors.New("offline")
		}
		if last != p {
			t.Fatal("changed replay")
		}
		return 2, nil
	}
	if r := s.Handle(ctx, e); r.Details == nil || !strings.Contains(r.Details.Context, "已暂存") {
		t.Fatal("missing signal")
	}
	e.Name = "Stop"
	e.Answer = "核对完成 sk-ant-privatereply1234567890ab <oai-mem-citation>secret-reference</oai-mem-citation>"
	if s.Handle(ctx, e).Message == "" {
		t.Fatal("expected queue notice")
	}
	s.Handle(ctx, e)
	s.Allow = func() (bool, error) { return false, errors.New("offline") }
	if n, err := s.Retry(ctx); err != nil || n != 1 || calls != 1 {
		t.Fatal("isolation bypass")
	}
	s.Allow = func() (bool, error) { return true, nil }
	if n, err := s.Retry(ctx); err != nil || n != 0 || calls != 2 {
		t.Fatal("retry failed")
	}
	items, err := os.ReadDir(s.Dir)
	if err != nil || len(items) != 1 || filepath.Ext(items[0].Name()) != ".receipt" {
		t.Fatal("expected only receipt")
	}
	path := filepath.Join(s.Dir, items[0].Name())
	raw, _ := os.ReadFile(path)
	stat, _ := os.Stat(path)
	if strings.Contains(string(raw), "整理") || stat.Mode().Perm() != 0600 {
		t.Fatal("receipt leaks content")
	}
	expired := time.Now().Add(-8 * 24 * time.Hour)
	os.Chtimes(path, expired, expired)
	s.Retry(ctx)
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("receipt not expired")
	}
}

func TestBoundaries(t *testing.T) {
	ctx := context.Background()
	s, e := fixture(t)
	outside := t.TempDir()
	link := filepath.Join(filepath.Dir(e.CWD), "symlink")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{outside, link, filepath.Dir(e.CWD), s.Root, e.CWD + "/nested", "."} {
		if Matches(s.Root, path) {
			t.Fatalf("matched %s", path)
		}
	}
	for _, change := range []func(*Event){
		func(e *Event) { e.Mode = "plan" }, func(e *Event) { e.Turn = "" }, func(e *Event) { e.Agent = "child" },
		func(e *Event) { e.Prompt = "这轮不要保存" }, func(e *Event) { e.Prompt = "qq-cat-sandbox" },
		func(e *Event) { e.Prompt = "#不记录 私密" }, func(e *Event) { e.Prompt = "本轮不要记录" }, func(e *Event) { e.CWD = outside },
	} {
		v := e
		change(&v)
		s.Handle(ctx, v)
		v = e
		v.Name = "Stop"
		v.Answer = "xx"
		s.Handle(ctx, v)
	}
	s.Handle(ctx, e)
	e.Name = "Interrupt"
	s.Handle(ctx, e)
	e.Name = "Stop"
	e.Answer = "should not be sent"
	s.Handle(ctx, e)
}

func TestCancelOnModeChange(t *testing.T) {
	s, e := fixture(t)
	ctx := context.Background()
	s.Handle(ctx, e)
	s.Allow = func() (bool, error) { return false, nil }
	e.Name = "Stop"
	e.Answer = "private"
	s.Handle(ctx, e)
	entries, err := os.ReadDir(s.Dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("retained private turn")
	}
}

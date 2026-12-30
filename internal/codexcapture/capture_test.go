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
		func(e *Event) { e.Prompt = "qq-cat-sandbox" },
		func(e *Event) { e.CWD = outside },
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

func TestInternalPathsExcludedFromExplicitRoots(t *testing.T) {
	chat, e := fixture(t)
	project := Store{Root: filepath.Dir(e.CWD), Project: true}
	for _, name := range []string{"qq-cat-sandbox", ".git"} {
		path := filepath.Join(project.Root, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		alias := path + "-alias"
		if err := os.Symlink(path, alias); err != nil {
			t.Fatal(err)
		}
		for _, cwd := range []string{path, alias} {
			if chat.Accepts(cwd) || project.Accepts(cwd) {
				t.Errorf("accepted internal directory %s", cwd)
			}
		}
	}
}

func TestCancelOnPolicyDenial(t *testing.T) {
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

func TestCaptureAllAndDenylist(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if rh, err := filepath.EvalSymlinks(home); err == nil {
		home = rh
	}
	fakeRoot, err := os.MkdirTemp(home, ".vitacore-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(fakeRoot)
	nested := filepath.Join(fakeRoot, "a", "b", "c")
	gitDir := filepath.Join(fakeRoot, ".git", "hooks")
	sandboxDir := filepath.Join(fakeRoot, "qq-cat-sandbox")
	symToTmp := filepath.Join(fakeRoot, "link-tmp")
	for _, d := range []string{nested, gitDir, sandboxDir} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/tmp", symToTmp); err != nil {
		t.Fatal(err)
	}
	store := Store{Root: home, Project: true, CaptureAll: true}
	if !store.Accepts(home) || !store.Accepts(nested) {
		t.Fatal("expected home and nested user dir to be accepted")
	}
	for _, denied := range []string{
		"/", "/tmp", "/private/tmp", "/var", "/private/var",
		"/etc", "/System", "/Library", "/Applications",
		filepath.Join(home, ".ssh"), filepath.Join(home, "Library"),
		gitDir, sandboxDir, symToTmp,
	} {
		if _, err := os.Stat(denied); err == nil && store.Accepts(denied) {
			t.Fatalf("expected denied path to be rejected: %s", denied)
		}
	}
	for _, raw := range []string{
		"/", "/private/var/folders/3w/abc/T/tmp.123/src",
		filepath.Join(home, ".ssh"), filepath.Join(home, ".config/pavo"),
		filepath.Join(home, ".config/vitacore-mobile"), filepath.Join(home, ".Trash"),
		filepath.Join(home, "repo/.git"), filepath.Join(home, "qq-cat-sandbox/sub"),
	} {
		if !isDeniedPath(raw) {
			t.Fatalf("expected isDeniedPath(%s)=true", raw)
		}
	}
	if isDeniedPath(filepath.Join(home, "Desktop/demo")) {
		t.Fatal("expected Desktop/demo to be allowed")
	}
	spool := t.TempDir()
	s := Store{
		Root: home, Project: true, CaptureAll: true, Dir: spool,
		Allow: func() (bool, error) { return true, nil },
		Send:  func(context.Context, Pair) (int, error) { return 2, nil },
	}
	noiseOut := s.Handle(context.Background(), Event{
		Name: "UserPromptSubmit", CWD: nested, Session: "s1", Turn: "t1",
		Prompt: "# Overview\nGenerate 0 to 3 hyperpersonalized suggestions for what this user can do with Codex in this local project",
	})
	if noiseOut.Details != nil || noiseOut.Message != "" {
		t.Fatalf("expected noise prompt to be silently skipped, got %+v", noiseOut)
	}
	entries, err := os.ReadDir(spool)
	if err != nil || len(entries) != 0 {
		t.Fatal("noise prompt should not create pending file")
	}
	s.Allow = func() (bool, error) { return false, nil }
	isoOut := s.Handle(context.Background(), Event{
		Name: "UserPromptSubmit", CWD: nested, Session: "s2", Turn: "t2", Prompt: "normal chat",
	})
	if isoOut.Details == nil || !strings.Contains(isoOut.Details.Context, "本轮采集已隔离，不记录。") {
		t.Fatalf("unexpected isolated output: %+v", isoOut)
	}
	s.Allow = func() (bool, error) { return false, errors.New("offline") }
	offOut := s.Handle(context.Background(), Event{
		Name: "UserPromptSubmit", CWD: nested, Session: "s3", Turn: "t3", Prompt: "normal chat",
	})
	if offOut.Details == nil || !strings.Contains(offOut.Details.Context, "本轮采集暂不可用，稍后重试。") {
		t.Fatalf("unexpected offline output: %+v", offOut)
	}
}

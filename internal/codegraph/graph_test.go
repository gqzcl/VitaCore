package codegraph

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInputs(t *testing.T) {
	for _, p := range []string{".env", ".ssh/data.go", "persona-repo/style.ts", "scripts/secrets/config.py", "../src.go", "node_modules/lib.js", "data.json", "config.yaml"} {
		if source(p) {
			t.Errorf("included %q", p)
		}
	}
	if !source("internal/memory/retriever.go") {
		t.Fatal("source rejected")
	}
	for _, q := range []Query{
		{Project: "../other", Op: "status"}, {Project: "ok", Ref: "refs/heads/../bad", Op: "status"},
		{Project: "ok", Op: "search"}, {Project: "ok", Op: "status", Commit: "short"},
		{Project: "ok", Op: "delete"}, {Project: "ok", Op: "impact", Symbol: "x", Limit: 51},
	} {
		if q.Validate() == nil {
			t.Errorf("accepted %+v", q)
		}
	}
	a := SQLite{Dir: t.TempDir(), Tenant: "A"}
	b := SQLite{Dir: a.Dir, Tenant: "B"}
	q := Query{Project: "ok", Op: "status", Ref: DefaultRef}
	pa, _ := a.path(q)
	pb, _ := b.path(q)
	if pa == pb {
		t.Fatal("shared tenant path")
	}
}

// Opt in with an installed, pinned CLI. No network or database server needed.
func TestSQLiteLifecycle(t *testing.T) {
	bin := os.Getenv("PAVO_TEST_SPANNERCG")
	if bin == "" {
		t.Skip("set PAVO_TEST_SPANNERCG to the executable")
	}
	repo := t.TempDir()
	db := SQLite{Dir: t.TempDir(), Tenant: "test"}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(path, text string) {
		t.Helper()
		file := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func() string {
		git("add", "-A")
		git("-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", "test")
		return git("rev-parse", "HEAD")
	}
	git("init", "-b", "main")
	write("entry.go", "package demo\nfunc Caller(){Target()}\nfunc Target(){}\n")
	write("other.go", "package demo\nfunc Obsolete(){}\n")
	write("persona-repo/private.go", "package demo\nfunc Private(){}\n")
	sha := commit()
	git("branch", "feature")
	write("entry.go", "package demo\nfunc Dirty(){}\n")
	build := func(ref string) Result {
		t.Helper()
		r, err := db.Index(t.Context(), repo, "demo", ref, bin, false)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if got := build(DefaultRef); got.Snapshot.Files != 2 || got.Snapshot.Commit != sha {
		t.Fatal(got)
	}
	if got := build(DefaultRef); got.State != "unchanged" {
		t.Fatal(got)
	}
	build("refs/heads/feature")
	q := Query{Project: "demo", Ref: DefaultRef, Op: "callers", Symbol: "Target", Commit: sha}
	query := func() Result {
		t.Helper()
		got, err := db.Query(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := query(); got.State != "matched" || len(got.Matches) != 1 || got.Matches[0].Name != "Caller" {
		t.Fatal(got)
	}
	write("entry.go", "package demo\nfunc NewCaller(){Target()}\nfunc Target(){}\n")
	git("rm", "other.go")
	next := commit()
	if _, err := db.Index(t.Context(), repo, "demo", DefaultRef, filepath.Join(repo, "missing"), true); err == nil {
		t.Fatal("failed build published")
	}
	if got := query(); got.State != "matched" {
		t.Fatal("lost previous graph")
	}
	if got := build(DefaultRef); got.Snapshot.Files != 1 || got.Snapshot.Commit != next {
		t.Fatal(got)
	}
	if got := query(); got.State != "mismatch" || len(got.Matches) != 0 {
		t.Fatal(got)
	}
	q.Ref = "refs/heads/feature"
	if got := query(); len(got.Matches) != 1 || got.Matches[0].Name != "Caller" {
		t.Fatal(got)
	}
	q.Ref, q.Commit = DefaultRef, next
	if got := query(); len(got.Matches) != 1 || got.Matches[0].Name != "NewCaller" {
		t.Fatal(got)
	}
	file, _ := db.path(q)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	build(DefaultRef)
	if got := query(); len(got.Matches) != 1 || got.Matches[0].Name != "NewCaller" {
		t.Fatal(got)
	}
}

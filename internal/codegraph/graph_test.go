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
	f := graphRepo(t)
	repo, db, git, write, commit := f.repo, f.db, f.git, f.write, f.commit
	write("entry.go", "package demo\nfunc Caller(){Target()}\nfunc Target(){}\n")
	write("other.go", "package demo\nfunc Obsolete(){}\n")
	write("persona-repo/private.go", "package demo\nfunc Private(){}\n")
	sha := commit()
	git("branch", "feature")
	write("entry.go", "package demo\nfunc Dirty(){}\n")
	build := func(ref string) Result {
		t.Helper()
		r, err := db.Index(t.Context(), repo, "demo", ref, BuildOptions{SpannerCG: bin})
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
	if _, err := db.Index(t.Context(), repo, "demo", DefaultRef, BuildOptions{SpannerCG: filepath.Join(repo, "missing"), Rebuild: true}); err == nil {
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

type repoFixture struct {
	repo   string
	db     SQLite
	git    func(...string) string
	write  func(string, string)
	commit func() string
}

func graphRepo(t *testing.T) repoFixture {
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
	return repoFixture{repo, db, git, write, commit}
}

func TestGoMethodsAndSCIP(t *testing.T) {
	bin := os.Getenv("PAVO_TEST_SPANNERCG")
	if bin == "" {
		t.Skip("set PAVO_TEST_SPANNERCG")
	}
	f := graphRepo(t)
	repo, db, write, commit := f.repo, f.db, f.write, f.commit
	write("go.mod", "module example.org/demo\n\ngo 1.22\n")
	write("entry.go", `package demo
import alias "example.org/demo/other"
type Service struct{}
func (s *Service) Run(){ alias.Target() }
func Caller(s *Service){ s.Run() }
`)
	write("other/other.go", "package other\nfunc Target(){}\n")
	sha := commit()
	opts := BuildOptions{SpannerCG: bin}
	build := func() Result {
		t.Helper()
		r, err := db.Index(t.Context(), repo, "demo", DefaultRef, opts)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := build(); r.Snapshot.Files != 2 || r.Snapshot.SCIPFiles != 0 {
		t.Fatal(r)
	}
	check := func(op, symbol, want string) {
		t.Helper()
		got, err := db.Query(t.Context(), Query{Project: "demo", Op: op, Symbol: symbol, Commit: sha})
		if err != nil || got.State != "matched" || len(got.Matches) != 1 || got.Matches[0].Qualified != want {
			t.Fatalf("%s %s: %+v %v", op, symbol, got, err)
		}
	}
	for _, v := range []string{"Service.Run", "(*Service).Run", "Service::Run"} {
		check("search", v, "Service::Run")
		check("callers", v, "Caller")
	}
	opts.SCIPGo = filepath.Join(repo, "missing")
	if _, err := db.Index(t.Context(), repo, "demo", DefaultRef, opts); err == nil {
		t.Fatal("SCIP request reused a plain index")
	}
	check("search", "Service.Run", "Service::Run")

	opts.SCIPGo = os.Getenv("PAVO_TEST_SCIP_GO")
	if opts.SCIPGo == "" {
		t.Log("set PAVO_TEST_SCIP_GO to exercise overlay")
		return
	}
	if got := build(); got.State != "published" || got.Snapshot.SCIPFiles != 2 || got.Snapshot.Files != 2 {
		t.Fatal(got)
	}
	check("callers", "Target", "Service::Run")
	check("callees", "(*Service).Run", "Target")
	if got := build(); got.State != "unchanged" {
		t.Fatal(got)
	}
	opts.SCIPGo = ""
	if got := build(); got.State != "unchanged" || got.Snapshot.SCIPFiles != 2 {
		t.Fatal(got)
	}
}

package codegraph

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceRangesAndChecks(t *testing.T) {
	s := Source{t.TempDir(), "VitaCore", strings.Repeat("a", 40)}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.dir, "main.go"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("one\ntwo\nthree\n")
	r := ReadRequest{Ranges: []Range{{"main.go", 2, 3}}}
	out, err := s.Read(r)
	if err != nil || !strings.Contains(out, "2:two\n3:three\n") {
		t.Fatal(out, err)
	}
	a := AnchorPattern.FindString(out)
	if s.Check(a) != "unchanged" || s.Check(a+"x") != "invalid_anchor" {
		t.Fatal(a)
	}
	s.Commit = strings.Repeat("b", 40)
	write("zero\none\ntwo\nthree\n")
	if got := s.Check(a); got != "possible_move:3-4" {
		t.Fatal(got)
	}
	write(strings.Repeat("new\n", 1001))
	if s.Check(a) != "needs_review" {
		t.Fatal("missed change")
	}
	r.Ranges[0] = Range{"main.go", 1, 1001}
	if out, err := s.Read(r); err != nil || !strings.Contains(out, "next_start=1001") {
		t.Fatal(err)
	}
	for _, path := range []string{"../main.go", "/tmp/main.go", ".env", "docs/secrets/foo.md", "vendor/source.go"} {
		r.Ranges[0].Path = path
		if r.Validate() == nil {
			t.Fatal(path)
		}
	}
}

func TestSearchPages(t *testing.T) {
	for _, argv := range [][]string{{"--pre", "cat", "pattern"}, {"-f", "other"}, {"word", "../other"}, {"--follow", "pattern"}, {"--files", "/tmp"}} {
		if (SearchRequest{Argv: argv}).Validate() == nil {
			t.Fatal(argv)
		}
	}
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("requires rg")
	}
	s := Source{t.TempDir(), "Demo", strings.Repeat("a", 40)}
	if err := os.WriteFile(filepath.Join(s.dir, "demo.go"), []byte("Hello\nhello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r := SearchRequest{Argv: []string{"-ni", "-g*.go", "hello"}, Limit: 1}
	run := func(want string) string {
		t.Helper()
		out, e := s.Search(context.Background(), r)
		if e != nil || !strings.Contains(out, want) {
			t.Fatal(out, e)
		}
		return out
	}
	first := run("demo.go:1:Hello")
	_, next, ok := strings.Cut(first, "next_cursor=")
	if !ok {
		t.Fatal(first)
	}
	r.Commit = s.Commit
	r.Cursor = strings.Fields(next)[0]
	run("demo.go:2:hello")
	r.Argv = []string{"other"}
	if _, err := s.Search(context.Background(), r); err == nil {
		t.Fatal("cursor reused")
	}
	r = SearchRequest{Output: "list"}
	run("demo.go")
	r = SearchRequest{Pattern: "missing"}
	run("exit=1")
}

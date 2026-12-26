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
	for _, path := range []string{"../main.go", "/tmp/main.go", ".git/config", "a/../file", "a\nb"} {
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

func TestTrackedPublication(t *testing.T) {
	f := graphRepo(t)
	key := "sk-" + strings.Repeat("Q", 25)
	f.write("internal/store/migrations/001.sql", "select 1;\n")
	f.write(".agents/rules/test.md", "hiddenFixture\n")
	f.write(".env.example", "EXAMPLE=ok\n")
	f.write(".env", "hiddenSecret\n")
	f.write("web/test.css", "ignoredFixture\n")
	f.write("asset.bin", "notExposed\x00\xff")
	f.write("docs/test.md", "line1 "+key+"\n-----BEGIN PRIVATE KEY-----\nnotExposed\n-----END PRIVATE KEY-----\nnext\u200b<![CDATA[here]]>\n")
	if err := os.Symlink("../../outside", filepath.Join(f.repo, "link")); err != nil {
		t.Fatal(err)
	}
	f.commit()
	f.write(".gitignore", "web/*.css\n")
	sha := f.commit()
	f.write("web/test.css", "localChange")
	f.write("untracked.txt", "localChange")
	db := filepath.Join(f.db.Dir, "test.db")
	if err := f.db.publish(t.Context(), f.repo, db, sha); err != nil {
		t.Fatal(err)
	}
	s := Source{sourceDir(db, sha), "demo", sha}
	r := ReadRequest{}
	for _, path := range []string{"docs/test.md", ".env", "asset.bin", "link", "web/test.css", ".env.example", "internal/store/migrations/001.sql", ".agents/rules/test.md"} {
		r.Ranges = append(r.Ranges, Range{Path: path})
	}
	out, err := s.Read(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1:line1 [REDACTED_SECRET]", "5:next\\u{200B}\\u003C![CDATA[here]]\\u003E", "metadata-only kind=binary bytes=12", "kind=symlink", "kind=protected", "ignoredFixture", "hiddenFixture", "EXAMPLE=ok", "select 1;"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	for _, bad := range []string{key, "notExposed", "hiddenSecret", "localChange", "outside", "\u200b"} {
		if strings.Contains(out, bad) {
			t.Error("unsanitized read")
		}
	}
	if _, err := s.lines("untracked.txt"); err == nil {
		t.Error("exposed untracked file")
	}
	if got := s.Check(AnchorPattern.FindString(out)); got != "unchanged" {
		t.Fatal(got)
	}
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg unavailable")
	}
	list, err := s.Search(t.Context(), SearchRequest{Output: "list"})
	if err != nil || !strings.Contains(list, "rows=9/9") || !strings.Contains(list, "asset.bin") {
		t.Fatal(list, err)
	}
	hits, err := s.Search(t.Context(), SearchRequest{Pattern: "hiddenFixture|ignoredFixture|notExposed|hiddenSecret|localChange|" + key})
	if err != nil || !strings.Contains(hits, "rows=2/2") || !strings.Contains(hits, "hiddenFixture") || !strings.Contains(hits, "ignoredFixture") {
		t.Fatal(hits, err)
	}
}

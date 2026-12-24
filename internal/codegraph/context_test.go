package codegraph

import (
	"os"
	"strings"
	"testing"
)

func TestDefinitionBoundaries(t *testing.T) {
	src := "package sample\n//line fake.go:700\nfunc Hello(s string) string { return \"你好\" + s }\n" +
		"func Long(){\nprintln(1)\nif true {\n" + strings.Repeat("println(2)\n", 55) + "}\n}\n" +
		"func Secret(){println(\"postgres://name:password@example.invalid/test\")}\n" +
		"func Invisible(){println(\"x\u200by\")}\n" +
		"func (a A) X(){};func (b B) X(){}\n"
	defs := goDefinitions("demo.go", []byte(src))
	if len(defs) != 2 || defs[0].File != "demo.go" || defs[0].Line != 3 ||
		defs[0].Signature != "func Hello(s string) string" || defs[0].Body != "{ return \"你好\" + s }" || defs[0].Truncated {
		t.Fatalf("wrong declaration bounds: %+v", defs)
	}
	if !defs[1].Truncated || defs[1].Body != "{\nprintln(1)" {
		t.Fatalf("partial statement: %+v", defs[1])
	}
	if got := goDefinitions("broken.go", []byte("package demo\nfunc Bad(")); len(got) != 0 {
		t.Fatal(got)
	}
}
func TestDefinitionPublication(t *testing.T) {
	bin := os.Getenv("PAVO_TEST_SPANNERCG")
	if bin == "" {
		t.Skip("set PAVO_TEST_SPANNERCG")
	}
	f := graphRepo(t)
	f.write("demo.go", "package demo\nfunc Wrapper() int { return Target() }\nfunc Target() int { return 42 }\n")
	f.write("persona-repo/hidden.go", "package demo\nfunc Hidden(){}\n")
	sha := f.commit()
	f.write("demo.go", "package demo\nfunc Target() int { return 99 }\n")
	build := func(enabled bool) Result {
		t.Helper()
		r, err := f.db.Index(t.Context(), f.repo, "demo", DefaultRef, BuildOptions{SpannerCG: bin, WithContext: enabled})
		if err != nil || r.Snapshot.WithContext != enabled {
			t.Fatalf("%+v %v", r, err)
		}
		return r
	}
	q := Query{Project: "demo", Op: "callees", Symbol: "Wrapper", Commit: sha}
	read := func(q Query, n int) Result {
		t.Helper()
		r, err := f.db.Query(t.Context(), q)
		if err != nil || len(r.Definitions) != n {
			t.Fatalf("query %+v: %+v %v", q, r, err)
		}
		return r
	}
	build(false)
	read(q, 0)
	if build(true).State != "published" || build(true).State != "unchanged" {
		t.Fatal("wrong cache selection")
	}
	r := read(q, 2)
	if r.Definitions[0].Signature != "func Wrapper() int" || r.Definitions[1].Body != "{ return 42 }" {
		t.Fatal(r)
	}
	q.NoContext = true
	if len(read(q, 0).Matches) != 1 {
		t.Fatal("lost graph matches")
	}
	q.NoContext = false
	q.Commit = strings.Repeat("1", 40)
	if read(q, 0).State != "mismatch" {
		t.Fatal("stale query")
	}
	q.Commit = sha
	q.Op = "search"
	read(q, 0)
	q.Op = "callers"
	q.Symbol = "Hidden"
	if read(q, 0).State != "not_found" {
		t.Fatal("included excluded path")
	}
	q.Symbol = "Target"
	read(q, 1)
	if build(false).State != "published" {
		t.Fatal("context still cached")
	}
	read(q, 0)
}

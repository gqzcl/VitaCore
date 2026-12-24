package codegraph

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestQueryLimits(t *testing.T) {
	for _, q := range []Query{
		{Op: "search", Dirs: []string{"../escape"}}, {Op: "search", Depth: 1}, {Op: "impact", GoDirect: true}, {Op: "callers", Depth: 4},
		{Op: "callees", Depth: -1}, {Op: "explore", Offset: 1}, {Op: "search", Offset: -1},
		{Op: "callers", BudgetBytes: 511}, {Op: "callees", BudgetBytes: 65537},
	} {
		q.Project, q.Symbol = "demo", "x"
		if q.Validate() == nil {
			t.Errorf("accepted %+v", q)
		}
	}
}

func TestExplicitGoCalls(t *testing.T) {
	sites := goCallSites("x.go", []byte("package d\n//line other.go:100\nfunc F(){ register(s.Callback); (s.Run[int])(); X[A,B]() }"))
	want := []callSite{{"x.go", 3, "register"}, {"x.go", 3, "Run"}, {"x.go", 3, "X"}}
	if !reflect.DeepEqual(sites, want) {
		t.Fatal(sites)
	}
}

func TestCallPages(t *testing.T) {
	bin := os.Getenv("PAVO_TEST_SPANNERCG")
	if bin == "" {
		t.Skip("set PAVO_TEST_SPANNERCG")
	}
	f := graphRepo(t)
	f.write("go.mod", "module example.org/demo\n\ngo 1.22\n")
	f.write("graph.go", `package demo
func Root(){ Left(); Left(); Right() }
func Left(){ Leaf() }
func Right(){ Leaf() }
func Leaf(){ Root() }
func register(fn func()){}
func Init(){ register(Leaf) }
`)
	f.write("graph_test.go", "package demo\nfunc TestOnly(){ Leaf() }\n")
	var code strings.Builder
	code.WriteString("package demo\nfunc Hub(){}\n")
	for i := 0; i < 56; i++ {
		fmt.Fprintf(&code, "func Caller%d(){ Hub() }\n", i)
	}
	f.write("many.go", code.String())
	f.write("huge.go", "package demo\nfunc Very"+strings.Repeat("Long", 100)+"(){ }\n")
	sha := f.commit()
	opts := BuildOptions{SpannerCG: bin, WithContext: true}
	build := func() {
		t.Helper()
		if _, err := f.db.Index(t.Context(), f.repo, "demo", DefaultRef, opts); err != nil {
			t.Fatal(err)
		}
	}
	build()
	q := Query{Project: "demo", Commit: sha, Op: "callers", Symbol: "Hub"}
	read := func() Result {
		t.Helper()
		got, err := f.db.Query(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	q.Dirs = []string{"many"}
	if got := read(); got.State != "not_found" || got.Target != nil {
		t.Fatal(got)
	}
	q.Dirs = nil
	q.NoContext = true
	if got := read(); got.Target == nil || got.Target.Symbol != "Hub" || got.Target.Line != 2 || len(got.Definitions) != 0 {
		t.Fatal(got)
	}
	q.NoContext = false
	first := read()
	if first.Total != 56 || len(first.Matches) != 50 || first.NextOffset != 50 || !first.Truncated {
		t.Fatal(first)
	}
	q.Offset = first.NextOffset
	last := read()
	if last.Total != 56 || len(last.Matches) != 6 || last.Truncated || len(last.Definitions) > 0 {
		t.Fatal(last)
	}
	q.Commit = strings.Repeat("a", 40)
	if got := read(); got.State != "mismatch" || len(got.Matches) > 0 {
		t.Fatal(got)
	}
	q.Commit, q.Offset, q.BudgetBytes = sha, 0, 512
	var all []Match
	for {
		r := read()
		all = append(all, r.Matches...)
		if !r.Truncated {
			break
		}
		if r.NextOffset <= q.Offset {
			t.Fatal(r)
		}
		q.Offset = r.NextOffset
	}
	if !reflect.DeepEqual(all, append(first.Matches, last.Matches...)) {
		t.Fatal("budget changed ordering or lost edges")
	}
	q.Op, q.Symbol, q.Offset = "search", "VeryLong", 0
	if got := read(); got.RequiredBytes <= 512 || got.NextOffset != 0 || !got.Truncated {
		t.Fatal(got)
	}
	q.Op, q.Symbol, q.BudgetBytes = "explore", "where does Leaf run", 0
	if got := read(); len(got.Matches) == 0 || got.Matches[0].Name != "Leaf" || len(got.Definitions) != 0 {
		t.Fatal(got)
	}
	q.Op, q.Symbol, q.Depth, q.ExcludeTests = "callees", "Root", 3, true
	r := read()
	if r.Total != 5 || len(r.Matches) != 5 || r.Matches[2].Via == nil || r.Matches[3].Via == nil ||
		r.Matches[2].Via.Symbol == r.Matches[3].Via.Symbol || r.Matches[4].Name != "Root" || r.Matches[4].Depth != 3 {
		t.Fatal(r)
	}
	q.Op, q.Symbol, q.Depth, q.GoDirect = "callers", "Leaf", 2, true
	if got := read(); got.State != "requires_scip" || len(got.Matches) > 0 {
		t.Fatal(got)
	}
	opts.SCIPGo = os.Getenv("PAVO_TEST_SCIP_GO")
	if opts.SCIPGo == "" {
		return
	}
	build()
	got := read()
	if got.Total != 4 || len(got.Matches) != 4 || got.Matches[2].Via == nil || got.Matches[2].Name != "Root" || got.Matches[3].Name != "Root" {
		t.Fatal(got)
	}
	q.ExcludeTests = false
	if withTests := read(); withTests.Total != 5 {
		t.Fatal(withTests)
	}
}

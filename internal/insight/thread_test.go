package insight

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestThreadFiveFacets(t *testing.T) {
	inputs := []Moment{}
	for i, text := range []string{"VitaCore前端分页遇到超时。尝试调整了分页。", "pavo前端分页测试通过。经验是先测小样本。下一步等待部署。"} {
		id := string(rune('a' + i))
		inputs = append(inputs, Moment{Source: Source{ID: id, Session: id, Scope: "project", Text: text}, At: time.Unix(100000*int64(i+1), 0).UTC()})
	}
	got := Thread(inputs)
	if len(got) != 1 || !slices.Equal(got[0].EvidenceIDs, []string{"a", "b"}) {
		t.Fatal(got)
	}
	for _, label := range []string{"背景", "经过", "结果", "经验", "后续"} {
		if strings.Count(got[0].Summary, label+" · ") != 1 {
			t.Fatal(got)
		}
	}
	if !reflect.DeepEqual(got, Thread([]Moment{inputs[1], inputs[0], inputs[1]})) {
		t.Fatal("unstable replay")
	}
	for _, field := range []string{"scope", "session", "topic", "missing", "duplicate"} {
		copy := slices.Clone(inputs)
		switch field {
		case "scope":
			copy[1].Scope = "work"
		case "session":
			copy[1].Session = "a"
		case "topic":
			copy[1].Text = "VitaCore授权测试通过"
		case "missing":
			copy[1].At = time.Time{}
		case "duplicate":
			copy[1].Text = copy[0].Text
		}
		if len(Thread(copy)) != 0 {
			t.Fatal(field)
		}
	}
}

func TestThreadSeparation(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		days int
		want bool
	}{
		{"", "", 1, false},
		{"分页", "搜索框", 1, false},
		{"web/src/Room.tsx 分页", "web/src/Room.tsx 授权弹窗", 1, false},
		{"PR #12 分页", "PR #13 分页", 1, false},
		{"#12 分页", "另一个任务 #12 分页", 1, false},
		{"分页", "分页", 14, false},
		{"#12 分页", "issue #12 分页", 12, true},
		{"#12 分页", "issue #12 分页", 90, false},
		{"internal/memory/a.go", "internal/memory/b.go", 2, false},
		{"npm run build", "npm run test", 1, false},
		{"事项：修复跳转。", "事项：修复跳转。", 10, true},
	} {
		at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		got := Thread([]Moment{{Source: Source{ID: "a", Scope: "project", Session: "one", Text: "VitaCore前端" + tc.a + "。背景遇到异常。"}, At: at}, {Source: Source{ID: "b", Scope: "project", Session: "two", Text: "pavo前端" + tc.b + "。结果测试通过。"}, At: at.AddDate(0, 0, tc.days)}})
		if (len(got) > 0) != tc.want || len(got) > 0 && (got[0].Confidence < 75 || got[0].Basis == "") {
			t.Errorf("%+v: %+v", tc, got)
		}
	}
}
func TestThreadNoBridge(t *testing.T) {
	var input []Moment
	for _, text := range []string{"#12 分页", "分页", "#13 分页"} {
		input = append(input, Moment{Source: Source{Text: "VitaCore前端" + text}, At: time.Unix(1, 0)})
	}
	if groups := Clusters(input, 8); len(groups) != 2 || len(groups[0].Indices) != 2 {
		t.Fatal(groups)
	}
}

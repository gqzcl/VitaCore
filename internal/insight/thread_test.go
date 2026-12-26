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
	for i, text := range []string{"VitaCore前端遇到超时。尝试调整了分页。", "pavo前端测试通过。经验是先测小样本。下一步等待部署。"} {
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

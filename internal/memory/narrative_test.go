package memory

import "testing"

func TestRestoreNarrativeContext(t *testing.T) {
	const process = "{{agent}}报告已修复 VitaCore 管理台的分页错误。"
	b := ExtractedBatch{Process: process, Summary: "已修复 VitaCore 管理台的分页错误。", Cognition: "以后优先检查页码。", OneSentenceSum: "已修复。", Evidence: "已修复。"}
	b.restoreNarrativeContext()
	if b.Summary != process || b.Process != process || b.Cognition != process+"\n以后优先检查页码。" || b.OneSentenceSum != process || b.Evidence != "已修复。" {
		t.Fatalf("%+v", b)
	}
	for _, s := range []string{"小林喜欢蓝色标签。", "VitaCore 管理台支持分页。", "{{owner}}偏好蓝色标签。", ""} {
		b.Cognition = s
		b.restoreNarrativeContext()
		if b.Cognition != s {
			t.Errorf("changed %q", s)
		}
	}
	fragment := ExtractedBatch{Summary: "喜欢蓝色。", Process: "更喜欢蓝色。"}
	fragment.restoreNarrativeContext()
	if fragment.Summary != "喜欢蓝色。" {
		t.Fatal("invented context")
	}
}

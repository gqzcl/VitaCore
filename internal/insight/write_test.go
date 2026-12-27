package insight

import (
	"strings"
	"testing"
)

func TestWriteHints(t *testing.T) {
	for _, text := range []string{"vita-core/main.go", "pavo recall --budget 210", "VitaCore-Mobile", "“vita core”", "vite vitacore"} {
		if NormalizeSummary(text) != text {
			t.Fatal(text)
		}
	}
	h := strings.Join(WriteHints(strings.Repeat("改", 361), "project", true), " ")
	for _, want := range []string{"标准项目名", "锚点", "结果", "后续", "session_id", "360"} {
		if !strings.Contains(h, want) {
			t.Fatal(h)
		}
	}
	if len(WriteHints("喜欢蓝色", "personal_life", true)) != 0 {
		t.Fatal("no project rubric for preferences")
	}
}

package dream

import (
	"encoding/json"
	"github.com/vitacore/vitacore/internal/memory"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLongDreamContext(t *testing.T) {
	first := strings.Repeat("早", pageSize) + "长消息结尾"
	input := dailyScopeInput{Scope: "work", Items: []dailyInputItem{{Text: first, Ref: "T1", Kind: "turn"}, {Text: "晚间纠正", Ref: "T2", Kind: "turn"}}}
	var received strings.Builder
	n := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Messages []struct{ Content string } }
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) != 2 {
			t.Error("missing context")
			return
		}
		var page struct {
			Items   []dailyInputItem
			Earlier string `json:"earlier_notes"`
		}
		if json.Unmarshal([]byte(request.Messages[1].Content), &page) != nil {
			t.Error("invalid page")
			return
		}
		n++
		for _, item := range page.Items {
			received.WriteString(item.Text)
		}
		raw := `{"notes":"保留 T1 依据"}`
		if n == 2 {
			if !strings.Contains(page.Earlier, "T1") || !strings.Contains(request.Messages[0].Content, "最后一页") {
				t.Error("lost earlier context")
			}
			raw = `{"models":[]}`
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": raw}}}})
	}))

	l := dreamLLM{baseURL: server.URL, model: "test"}
	_, err := l.readDay(t.Context(), memory.BackgroundRequest{}, input, synthesisSystemPrompt)
	server.Close()
	if err != nil || n != 2 || received.String() != first+"晚间纠正" {
		t.Fatal(err, n, received.Len())
	}
}

package codexcapture

import (
	"context"
	"strings"
	"testing"
)

func TestRecallOnlyAfterOptIn(t *testing.T) {
	s, e := fixture(t)
	hits := 0
	s.Recall = func(ctx context.Context, text string, review bool) (string, []string) {
		hits++
		if strings.Contains(text, "private-example") {
			t.Fatal("uncleaned prompt")
		}
		return "<vitacore_ephemeral>测试上下文</vitacore_ephemeral>", nil
	}
	out := s.Handle(t.Context(), e)
	if out.Details == nil || !strings.Contains(out.Details.Context, "测试上下文") {
		t.Fatal("missing recall")
	}
	e.Prompt = "#不记录 还记得上次的测试吗？"
	s.Handle(t.Context(), e)
	e.Prompt = "还记得上次的测试吗？"
	s.Allow = func() (bool, error) { return false, nil }
	s.Handle(t.Context(), e)
	if hits != 1 {
		t.Fatalf("unexpected calls: %d", hits)
	}
}

func TestCorrectionStop(t *testing.T) {
	for _, changed := range []bool{false, true} {
		s, e := fixture(t)
		e.Prompt = "多用 Google agy 只是那一次需要"
		calls, sent := 0, 0
		s.Recall = func(ctx context.Context, text string, review bool) (string, []string) {
			if !review {
				t.Fatal("missed correction")
			}
			calls++
			if changed && calls > 1 {
				return "", []string{"new"}
			}
			return "", []string{"old"}
		}
		s.Send = func(_ context.Context, p Pair) (int, error) {
			sent++
			if p.CheckIDs != "" || p.Answer != "最终回答" {
				t.Fatal(p)
			}
			return 2, nil
		}
		s.Handle(t.Context(), e)
		e.Name = "Stop"
		e.Answer = "最终回答"
		if !changed {
			e.Answer = "口头答应"
			if r := s.Handle(t.Context(), e); r.Decision != "block" || sent != 0 {
				t.Fatal(r)
			}
			e.Active = true
			e.Answer = "最终回答"
		}
		if r := s.Handle(t.Context(), e); r.Decision != "" || sent != 1 || calls != 2 {
			t.Fatal(r, calls, sent)
		}
	}
}

func TestHookGuidanceMatchesIntent(t *testing.T) {
	s, e := fixture(t)
	for prompt, want := range map[string]bool{"继续上次的部署": true, "打印版本号": false, "不用查之前的进展": false} {
		e.Prompt = prompt
		out := s.Handle(t.Context(), e)
		if out.Details == nil || strings.Contains(out.Details.Context, "recall_memory") != want || !strings.Contains(out.Details.Context, "勿重复 commit_memory") {
			t.Fatal(prompt, out.Details)
		}
	}
}

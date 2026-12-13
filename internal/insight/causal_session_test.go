package insight

import (
	"slices"
	"strings"
	"testing"
)

func TestSessionKey(t *testing.T) {
	const (
		threadA      = "0194f3e2-7c9a-7b10-8123-456789abcdef"
		threadAUpper = "0194F3E2-7C9A-7B10-8123-456789ABCDEF"
		turn1        = "0194f3e3-0001-7b10-8123-456789abcdef"
		turn2        = "0194f3e3-0002-7b10-8123-456789abcdef"
	)

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"standard_turn_1", "codex:" + threadA + ":" + turn1, "codex:" + threadA},
		{"standard_turn_2", "codex:" + threadA + ":" + turn2, "codex:" + threadA},
		{"standard_uppercase_uuid", "codex:" + threadAUpper + ":" + strings.ToUpper(turn1), "codex:" + threadA},
		{"already_thread_level", "codex:" + threadA, "codex:" + threadA},
		{"non_uuid_segments", "codex:s1:t1", "codex:s1:t1"},
		{"non_uuid_turn", "codex:" + threadA + ":turn-1", "codex:" + threadA + ":turn-1"},
		{"non_uuid_thread", "codex:thread-1:" + turn1, "codex:thread-1:" + turn1},
		{"extra_colon_segment", "codex:" + threadA + ":" + turn1 + ":extra", "codex:" + threadA + ":" + turn1 + ":extra"},
		{"no_hyphen_hex", "codex:0194f3e27c9a7b108123456789abcdef:0194f3e300017b108123456789abcdef", "codex:0194f3e27c9a7b108123456789abcdef:0194f3e300017b108123456789abcdef"},
		{"other_prefix", "claude:" + threadA + ":" + turn1, "claude:" + threadA + ":" + turn1},
		{"uppercase_prefix", "CODEX:" + threadA + ":" + turn1, "CODEX:" + threadA + ":" + turn1},
		{"surrounding_spaces", " codex:" + threadA + ":" + turn1 + " ", " codex:" + threadA + ":" + turn1 + " "},
		{"empty", "", ""},
		{"plain_session", "session-a", "session-a"},
		{"missing_segments", "codex::" + turn1, "codex::" + turn1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SessionKey(tc.in)
			if got != tc.want {
				t.Fatalf("SessionKey(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if again := SessionKey(got); again != got {
				t.Fatalf("SessionKey not idempotent: SessionKey(%q) = %q", got, again)
			}
		})
	}
}

func TestChineseExplicitCausalLinks(t *testing.T) {
	positives := []struct {
		text string
		want Link
	}{
		{"之所以启动失败，是因为配置错误。", Link{"配置错误", "启动失败", false}},
		{"之所以启动失败是因为配置错误", Link{"配置错误", "启动失败", false}},
		{"服务之所以启动失败，是因为配置错误。", Link{"配置错误", "服务启动失败", false}},
		{"由于配置错误，启动失败。", Link{"配置错误", "启动失败", false}},
		{"由于配置错误, 启动失败", Link{"配置错误", "启动失败", false}},
		{"由于配置错误，所以启动失败。", Link{"配置错误", "启动失败", false}},
		{"由于配置错误，因此启动失败。", Link{"配置错误", "启动失败", false}},
		{"由于配置错误，导致启动失败。", Link{"配置错误", "启动失败", false}},
		{"配置错误，因此启动失败。", Link{"配置错误", "启动失败", false}},
		{"配置错误, 因此启动失败", Link{"配置错误", "启动失败", false}},
		{"配置错误，因此引发任务积压。", Link{"配置错误", "任务积压", false}},
		{"配置错误并不会导致启动失败。", Link{"配置错误", "启动失败", true}},
		{"配置错误没有引发超时。", Link{"配置错误", "超时", true}},
		{"配置错误并未造成服务中断。", Link{"配置错误", "服务中断", true}},
		{"Cache misses did not lead to timeouts.", Link{"Cache misses", "timeouts", true}},
		{"说明文档缺失导致配置错误。", Link{"说明文档缺失", "配置错误", false}},
		{"名称冲突导致部署失败。", Link{"名称冲突", "部署失败", false}},
		{"同事提交的配置错误导致部署失败。", Link{"同事提交的配置错误", "部署失败", false}},
	}
	for _, tc := range positives {
		got := Links(tc.text)
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("Links(%q) = %+v, want [%+v]", tc.text, got, tc.want)
		}
	}
}

func TestCausalLinksGuardrails(t *testing.T) {
	rejected := []struct {
		category string
		text     string
	}{
		// Speculation / hedging
		{"speculation", "之所以启动失败，大概是因为配置错误。"},
		{"speculation", "由于配置错误，可能启动失败。"},
		{"speculation", "配置错误，因此似乎启动失败。"},
		{"speculation", "或许由于配置错误，启动失败。"},
		{"speculation", "配置错误，因此启动失败吧。"},
		{"speculation", "疑似配置错误导致启动失败。"},
		{"speculation", "大概率是因为配置错误，所以启动失败。"},
		{"speculation", "由于配置错误，待确认是否启动失败。"},
		{"speculation", "如果配置错误，因此启动失败。"},
		{"speculation", "要是配置错误，就启动失败。"},
		{"speculation", "我觉得由于配置错误，启动失败。"},
		{"speculation", "我认为配置错误，因此启动失败。"},
		{"speculation", "Cache misses probably caused timeouts."},
		{"speculation", "Cache misses seem to cause timeouts."},

		// Questions
		{"question", "之所以启动失败，是因为配置错误吗"},
		{"question", "由于配置错误，启动失败吗？"},
		{"question", "配置错误，因此启动失败呢"},
		{"question", "之所以启动失败，是不是因为配置错误"},
		{"question", "为什么由于配置错误，启动失败"},
		{"question", "难道配置错误，因此启动失败"},
		{"question", "Did cache misses cause timeouts"},

		// Negation
		{"negation", "之所以启动失败，不是因为配置错误。"},
		{"negation", "之所以启动失败，并不是因为配置错误。"},
		{"negation", "之所以启动失败，并非因为配置错误。"},
		{"negation", "并非由于配置错误，启动失败。"},
		{"negation", "不是由于配置错误，启动失败。"},
		{"negation", "绝非由于配置错误，启动失败。"},
		{"negation", "由于配置错误，并没有启动失败。"},
		{"negation", "由于配置错误，未发生超时。"},
		{"negation", "配置错误，因此没有启动失败。"},
		{"negation", "配置错误，因此并未超时。"},
		{"negation", "没有配置错误，因此服务正常。"},
		{"negation", "之所以没有超时，是因为缓存命中。"},
		{"negation", "否认配置错误导致启动失败。"},
		{"negation", "排除配置错误导致启动失败。"},
		{"negation", "阻止过载导致服务崩溃。"},
		{"negation", "Cache misses didn't cause timeouts."},

		// Quotes & indirect speech
		{"quote", "“之所以启动失败，是因为配置错误。”"},
		{"quote", "「由于配置错误，启动失败。」"},
		{"quote", "『配置错误，因此启动失败。』"},
		{"quote", "‘配置错误导致启动失败。’"},
		{"quote", "\"Cache misses caused timeouts.\""},
		{"quote", "'Cache misses caused timeouts.'"},
		{"quote", "`配置错误导致启动失败`"},
		{"quote", "> 由于配置错误，启动失败。"},
		{"quote", "同事说：“先重启了。因为配置错误，所以启动失败。”"},
		{"quote", "日志写着：“第一步完成。由于配置错误，启动失败。”"},
		{"quote", "同事说：“由于配置错误，启动失败"},
		{"quote", "他说：“同事引用了‘配置错误导致超时’。”"},
		{"quote", "同事说配置错误，因此启动失败。"},
		{"quote", "他说因为配置错误，所以启动失败。"},
		{"quote", "报告指出由于配置错误，启动失败。"},
		{"quote", "文档提到之所以启动失败，是因为配置错误。"},
		{"quote", "据称由于配置错误，启动失败。"},
		{"quote", "听说配置错误导致启动失败。"},
		{"quote", "He said cache misses caused timeouts."},
		{"quote", "According to the log, cache misses caused timeouts."},

		// Mere temporal sequence
		{"sequence", "先重启，然后恢复。"},
		{"sequence", "重启之后，服务恢复了。"},
		{"sequence", "部署后，接着出现告警。"},
		{"sequence", "先改了配置，随后出现超时。"},
		{"sequence", "更新完代码，紧接着构建失败。"},
		{"sequence", "一重启就恢复了。"},
		{"sequence", "由于先重启，然后恢复。"},
		{"sequence", "配置错误，因此接着告警。"},
		{"sequence", "After restart, the service recovered."},

		// Self-causation & nested causal clauses
		{"self_cause", "之所以配置错误，是因为配置错误。"},
		{"self_cause", "由于配置错误，配置错误。"},
		{"self_cause", "配置错误，因此配置错误。"},
		{"nested", "因为配置错误，所以连接失败导致超时。"},
		{"nested", "由于配置错误，连接失败因此超时。"},
		{"nested", "之所以超时，是因为配置错误，因此告警。"},
	}

	for _, tc := range rejected {
		if got := Links(tc.text); len(got) > 0 {
			t.Errorf("[%s] unexpected causal link for %q: %+v", tc.category, tc.text, got)
		}
	}
}

func TestLinksMixedQuotedAndUnquoted(t *testing.T) {
	text := "同事说：“先重启了。因为旧故障，所以启动失败。” 后来核实。由于磁盘满，写入失败。"
	got := Links(text)
	want := []Link{{Cause: "磁盘满", Effect: "写入失败", Denied: false}}
	if !slices.Equal(got, want) {
		t.Fatalf("Links(%q) = %+v, want %+v", text, got, want)
	}
}

func TestObserveCodexThreadMergingAndOriginalIDs(t *testing.T) {
	const (
		threadA = "0194f3e2-7c9a-7b10-8123-456789abcdef"
		threadB = "0194f3e2-7c9a-7b10-8123-456789abcde0"
		turn1   = "0194f3e3-0001-7b10-8123-456789abcdef"
		turn2   = "0194f3e3-0002-7b10-8123-456789abcdef"
		turn3   = "0194f3e3-0003-7b10-8123-456789abcdef"
	)

	sameThread := []Source{
		{ID: "ep-1", Session: "codex:" + threadA + ":" + turn1, Scope: "personal_life", Text: "由于网络抖动，连接中断。"},
		{ID: "ep-2", Session: "codex:" + threadA + ":" + turn2, Scope: "personal_life", Text: "之所以连接中断，是因为代理重启。"},
		// Different scope must not combine with personal_life.
		{ID: "ep-cross", Session: "codex:" + threadB + ":" + turn3, Scope: "work", Text: "配置错误，因此连接中断。"},
	}
	if got := Observe(sameThread); len(got) != 0 {
		t.Fatalf("same codex thread or cross-domain should not form observation: %+v", got)
	}
	// Original source session IDs must not be mutated.
	if sameThread[0].Session != "codex:"+threadA+":"+turn1 || sameThread[1].Session != "codex:"+threadA+":"+turn2 {
		t.Fatalf("source session mutated: %+v", sameThread)
	}

	twoThreads := append(sameThread, Source{
		ID:      "ep-3",
		Session: "codex:" + threadB + ":" + turn3,
		Scope:   "personal_life",
		Text:    "配置错误，因此连接中断。",
	})
	got := Observe(twoThreads)
	if len(got) != 1 {
		t.Fatalf("expected 1 observation across 2 codex threads, got %+v", got)
	}
	if got[0].Scope != "personal_life" || !slices.Equal(got[0].EvidenceIDs, []string{"ep-1", "ep-3"}) {
		t.Fatalf("unexpected observation metadata: %+v", got[0])
	}
	if !strings.Contains(got[0].Summary, "2 个不同会话记录了相同结果「连接中断」") || !strings.Contains(got[0].Summary, "网络抖动、配置错误") {
		t.Fatalf("unexpected observation summary: %q", got[0].Summary)
	}

	// Non-standard codex IDs stay distinct (returned verbatim by SessionKey).
	nonStandard := []Source{
		{ID: "ns-1", Session: "codex:s1:t1", Scope: "work", Text: "由于网络抖动，连接中断。"},
		{ID: "ns-2", Session: "codex:s1:t2", Scope: "work", Text: "配置错误，因此连接中断。"},
	}
	gotNS := Observe(nonStandard)
	if len(gotNS) != 1 || !slices.Equal(gotNS[0].EvidenceIDs, []string{"ns-1", "ns-2"}) {
		t.Fatalf("non-standard session IDs should remain distinct: %+v", gotNS)
	}

	// Quoted causal text must not be promoted into observations.
	quoted := []Source{
		{ID: "q-1", Session: "s1", Scope: "work", Text: "同事说：“由于配置错误，连接中断。”"},
		{ID: "q-2", Session: "s2", Scope: "work", Text: "同事说：“配置错误，因此连接中断。”"},
	}
	if gotQ := Observe(quoted); len(gotQ) != 0 {
		t.Fatalf("quoted causal text should not form observation: %+v", gotQ)
	}
}

package insight

import (
	"strings"
	"testing"
)

func TestLinks(t *testing.T) {
	for _, test := range []struct {
		text string
		want Link
	}{
		{"因为配置错误，所以启动失败。", Link{"配置错误", "启动失败", false}},
		{"启动失败导致任务积压", Link{"启动失败", "任务积压", false}},
		{"配置错误并未导致启动失败", Link{"配置错误", "启动失败", true}},
		{"Timeouts because cache misses.", Link{"cache misses", "Timeouts", false}},
		{"Cache misses did not cause timeouts.", Link{"Cache misses", "timeouts", true}},
	} {
		got := Links(test.text)
		if len(got) != 1 || got[0] != test.want {
			t.Errorf("%q: %+v", test.text, got)
		}
	}
	for _, input := range []string{"先重启，然后恢复", "可能是数据库导致超时", "修复导致重启吗？", "如果缓存导致超时就告警", "A restart might cause errors.", "避免过载导致失败", "数据库导致数据库"} {
		if got := Links(input); len(got) > 0 {
			t.Errorf("spurious cause %q: %+v", input, got)
		}
	}
}

func TestObservationScopesAndSessions(t *testing.T) {
	sources := []Source{
		{"one", "a", "work", "每次部署后，我都会检查连接状态。"},
		{"two", "a", "work", "每次切换后，我都会检查连接状态。"},
		{"three", "b", "personal_life", "每次回家后，我都会检查连接状态。"},
		{"four", "", "work", "每次开机后，我都会检查连接状态。"},
	}
	if got := Observe(sources); len(got) > 0 {
		t.Fatal(got)
	}
	got := Observe(append(sources, Source{"five", "b", "work", "每次重启后，我都会检查连接状态。"}))
	if len(got) != 1 || strings.Join(got[0].EvidenceIDs, ",") != "one,five" || !strings.Contains(got[0].Summary, "部署、重启") {
		t.Fatal(got)
	}
}

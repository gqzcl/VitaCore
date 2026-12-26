package insight

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// Signals are equality keys only. Never send paths, commands or ticket
// numbers from another record in the explanation.
var signals = []struct {
	name    string
	pattern *regexp.Regexp
	weight  int
}{
	{"工单", regexp.MustCompile(`(?i)(?:pr|issue|工单|合并请求)\s*#?\s*[0-9]+|#[0-9]+|\b[A-Z]{2,12}-[0-9]+\b`), 98},
	{"文件", regexp.MustCompile(`(?:[[:alnum:]_.@-]+/)*[[:alnum:]_-]+\.(?:go|tsx?|jsx?|py|sql|css|sh|md|ya?ml|json)\b`), 70},
	{"模块", regexp.MustCompile(`\b(?:internal|web/src|cmd|integrations)/[a-zA-Z0-9_-]+(?:/[a-zA-Z0-9_-]+)*\b`), 65},
	{"命令", regexp.MustCompile(`(?:go test|npm run|pavo) [./a-zA-Z0-9_-]+`), 66},
	{"任务对象", regexp.MustCompile(`分页|翻页|登录弹窗|权限弹窗|授权弹窗|签名证书|暗色模式|深色模式|筛选器|证据跳转|缓存失效|重复提交|超时熔断|搜索框|修正链|时间线展开`), 82},
}
var splitCue = regexp.MustCompile(`另一个任务|独立任务|另一个需求|另一件事|另起任务|与此前无关|另开工单`)

type fingerprint struct {
	topic, scope, stream string
	named, isolated      bool
	at                   time.Time
	tokens               [][]string
}

func identify(m Moment) fingerprint {
	f := fingerprint{topic: TaskKey(m.Text), scope: m.Scope, stream: m.Stream, at: m.At, named: taskLabel.MatchString(m.Text), isolated: splitCue.MatchString(m.Text)}
	for _, s := range signals {
		hits := s.pattern.FindAllString(m.Text, 9)
		if len(hits) > 8 {
			f.isolated = true
		}
		for i, h := range hits {
			if s.name == "工单" {
				h = strings.ToLower(strings.ReplaceAll(h, " ", ""))
				h = strings.ReplaceAll(h, "issue#", "#")
			}
			if h == "翻页" {
				h = "分页"
			}
			if h == "暗色模式" {
				h = "深色模式"
			}
			hits[i] = h
		}
		slices.Sort(hits)
		hits = slices.Compact(hits)
		if s.name == "工单" && len(hits) > 1 {
			f.isolated = true
		}
		f.tokens = append(f.tokens, hits)
	}
	return f
}

type match struct {
	score  int
	reason string
}

func compareTasks(a, b fingerprint) match {
	if a.topic == "" || a.topic != b.topic || a.scope != b.scope || a.stream != b.stream || a.isolated || b.isolated || a.at.IsZero() || b.at.IsZero() {
		return match{}
	}
	age := a.at.Sub(b.at).Abs()
	score := 0
	var reasons []string
	if a.named && b.named && len([]rune(a.topic)) >= 4 {
		score = 94
		reasons = append(reasons, "同名事项")
	}
	for i, s := range signals {
		x, y := a.tokens[i], b.tokens[i]
		if len(x) == 0 || len(y) == 0 {
			continue
		}
		// A shared generic module cannot override conflicting concrete tasks.
		if !slices.Equal(x, y) {
			return match{}
		}
		// A module inferred from the same path isn't independent evidence.
		if s.name == "模块" && slices.Contains(reasons, "相同文件") {
			continue
		}
		if score > 0 {
			score = min(99, max(score, s.weight)+5)
		} else {
			score = s.weight
		}
		reasons = append(reasons, "相同"+s.name)
	}
	switch {
	case age > 60*24*time.Hour:
		return match{}
	case age > 21*24*time.Hour:
		score -= 20
	case age > 7*24*time.Hour:
		score -= 10
	case age > 72*time.Hour:
		score -= 5
	}
	if score < 75 {
		return match{}
	}
	return match{score, strings.Join(reasons, "、")}
}

type Cluster struct {
	Indices    []int
	Confidence int
	Basis      string
}

// Require agreement with every member, not just a bridging record. Callers
// provide chronological input. Ambiguous matches remain ungrouped.
func Clusters(input []Moment, limit int) []Cluster {
	var groups []Cluster
	ids := make([]fingerprint, len(input))
	buckets := map[string][]int{}
	for i, m := range input {
		f := identify(m)
		ids[i] = f
		pick := -1
		var weakest match
		for _, j := range buckets[f.topic] {
			g := groups[j]
			if len(g.Indices) >= limit {
				continue
			}
			candidate := match{g.Confidence, g.Basis}
			for _, prior := range g.Indices {
				pair := compareTasks(ids[prior], f)
				if pair.score < candidate.score {
					candidate = pair
				}
				if candidate.score == 0 {
					break
				}
			}
			if candidate.score == 0 {
				continue
			}
			if pick >= 0 {
				pick = -1
				f.isolated = true
				ids[i] = f
				break
			}
			pick = j
			weakest = candidate
		}
		if pick < 0 {
			if f.topic != "" && !f.isolated {
				buckets[f.topic] = append(buckets[f.topic], len(groups))
			}
			groups = append(groups, Cluster{Indices: []int{i}, Confidence: 100})
		} else {
			g := &groups[pick]
			g.Indices = append(g.Indices, i)
			g.Basis = weakest.reason
			g.Confidence = weakest.score
		}
	}
	return groups
}

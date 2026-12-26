package insight

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

type Moment struct {
	Source
	At     time.Time
	Lesson bool
	Stream string
}

// A shared project alone isn't evidence that two discussions concern the
// same task. Require an exact task label or project plus a shared feature.
var taskLabel = regexp.MustCompile(`(?:主题|事项|任务)[：:]\s*([^，。；;\n]{2,32})`)
var aliases = regexp.MustCompile(`(?i)\b(?:vita[ _-]?core|pavo)\b`)
var projectToken = regexp.MustCompile(`(?i)\b[a-z][a-z0-9_-]{4,48}\b`)
var feature = regexp.MustCompile(`前端|记忆召回|时间线|授权|登录|签名|发布|构建|数据库迁移|容器网络|冷同步|剪贴板|面试|售后`)
var facets = []struct {
	label string
	cue   *regexp.Regexp
}{
	{"后续", regexp.MustCompile(`后续|下一步|待办|尚待|待验证|计划|还需|有待|未完成|待部署`)},
	{"经验", regexp.MustCompile(`经验|教训|下次|适用条件`)},
	{"结果", regexp.MustCompile(`结果|结论|最终|验证通过|已完成|已修复|已解决|仍失败|测试通过`)},
	{"背景", regexp.MustCompile(`背景|起因|为了|由于|需求|遇到`)},
	{"经过", regexp.MustCompile(`经过|尝试|排查|执行|改为|实施|部署了|调整了`)},
}

func TaskKey(text string) string {
	if m := taskLabel.FindStringSubmatch(text); len(m) > 1 {
		return strings.ToLower(strings.TrimSpace(m[1]))
	}
	p := projectToken.FindString(aliases.ReplaceAllString(text, "VitaCore"))
	f := feature.FindString(text)
	if p == "" || f == "" || !strings.ContainsAny(p, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") && !strings.EqualFold(p, "vitacore") {
		return ""
	}
	return strings.ToLower(p) + " · " + f
}

// Thread is a read-only projection. Cite the original records instead of
// saving a second copy. Keep the first background and latest other facets.
func Thread(input []Moment) []core.Observation {
	moments := slices.Clone(input)
	slices.SortFunc(moments, func(a, b Moment) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		if c := strings.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		return strings.Compare(a.Text, b.Text)
	})
	type key struct{ scope, topic, stream string }
	groups := map[key][]Moment{}
	var keys []key
	for _, m := range moments {
		k := key{m.Scope, TaskKey(m.Text), m.Stream}
		if k.topic == "" || m.ID == "" || m.Session == "" || m.At.IsZero() {
			continue
		}
		if _, ok := groups[k]; !ok {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], m)
	}
	var best []core.Observation
	var newest time.Time
	for _, k := range keys {
		type point struct {
			label, text string
			m           Moment
		}
		slots := map[string]point{}
		seen := map[string]bool{}
		for _, m := range groups[k] {
			for _, part := range sentenceBreak.Split(m.Text, -1) {
				part = strings.Join(strings.Fields(part), " ")
				if part == "" || seen[part] || strings.ContainsAny(part, "?？") {
					continue
				}
				seen[part] = true
				label := ""
				for _, f := range facets {
					if f.cue.MatchString(part) {
						label = f.label
						break
					}
				}
				if label == "" && m.Lesson {
					label = "经验"
				}
				if label == "" {
					continue
				}
				if label == "背景" && slots[label].text != "" {
					continue
				}
				r := []rune(part)
				if len(r) > 56 {
					part = string(r[:24]) + "…" + string(r[len(r)-30:])
				}
				slots[label] = point{label, part, m}
			}
		}
		var events []point
		for _, label := range []string{"背景", "经过", "结果", "经验", "后续"} {
			if p, ok := slots[label]; ok {
				events = append(events, p)
			}
		}
		slices.SortStableFunc(events, func(a, b point) int { return a.m.At.Compare(b.m.At) })
		sessions := map[string]bool{}
		var ids, lines []string
		for _, e := range events {
			sessions[SessionKey(e.m.Session)] = true
			if !slices.Contains(ids, e.m.ID) {
				ids = append(ids, e.m.ID)
			}
			lines = append(lines, e.m.At.Format("2006-01-02")+" "+e.label+" · "+e.text)
		}
		if len(sessions) < 2 || len(ids) < 2 || !events[len(events)-1].m.At.After(newest) {
			continue
		}
		newest = events[len(events)-1].m.At
		best = []core.Observation{{Scope: k.scope, Summary: "时间线 · " + k.topic + "\n" + strings.Join(lines, "\n"), EvidenceIDs: ids}}
	}
	return best
}

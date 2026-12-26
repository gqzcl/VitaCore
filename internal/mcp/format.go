package mcp

import (
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

// Supplying Content explicitly prevents the MCP SDK from mirroring StructuredContent as JSON text.
func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func writeNamedValues(b *strings.Builder, fields ...string) {
	for i := 0; i < len(fields); i += 2 {
		if value := fields[i+1]; strings.TrimSpace(value) != "" {
			fmt.Fprintf(b, "\n\n**%s**\n\n%s", fields[i], value)
		}
	}
}

func writeMarkdownBullet(b *strings.Builder, text string) {
	fmt.Fprintf(b, "- %s\n", strings.ReplaceAll(text, "\n", "\n  "))
}

// Grow the fence until it cannot be closed by a line in the payload.
func writeCodeBlock(b *strings.Builder, language, text string) {
	fenceLength, run := 3, 0
	for i := 0; i < len(text); i++ {
		if text[i] != '`' {
			run = 0
			continue
		}
		run++
		fenceLength = max(fenceLength, run+1)
	}
	fence := strings.Repeat("`", fenceLength)
	fmt.Fprintf(b, "\n\n%s%s\n%s", fence, language, text)
	if !strings.HasSuffix(text, "\n") {
		b.WriteByte('\n')
	}
	b.WriteString(fence)
}

func formatModeHeading(prefix, modeLabel, activeMode string) string {
	label := strings.TrimSpace(modeLabel)
	mode := strings.TrimSpace(activeMode)
	switch {
	case label != "" && mode != "":
		return fmt.Sprintf("# %s（%s · %s）", prefix, label, mode)
	case label != "":
		return fmt.Sprintf("# %s（%s）", prefix, label)
	case mode != "":
		return fmt.Sprintf("# %s（%s）", prefix, mode)
	default:
		return "# " + prefix
	}
}

func writeBriefingSections(b *strings.Builder, models []core.MentalModelPage, facts []core.MemoryItem, deadEnds []core.GraveyardEntry) bool {
	wroteAny := false
	if len(models) > 0 {
		wroteAny = true
		b.WriteString("\n\n## 心智模型\n")
		for _, m := range models {
			title := strings.TrimSpace(m.Title)
			if title == "" {
				title = strings.TrimSpace(m.TopicSlug)
			}
			if title != "" {
				fmt.Fprintf(b, "\n### %s", title)
				if m.ScopeDomain != "" {
					fmt.Fprintf(b, " [%s]", m.ScopeDomain)
				}
				b.WriteString("\n\n")
			}
			if body := strings.TrimSpace(m.MarkdownContent); body != "" {
				b.WriteString(body + "\n")
			}
		}
	}
	if len(facts) > 0 {
		wroteAny = true
		b.WriteString("\n\n## 关键事实\n\n")
		for _, f := range facts {
			writeLabeledItem(b, f.ID, f.ScopeDomain, f.Content)
		}
	}
	if len(deadEnds) > 0 {
		wroteAny = true
		b.WriteString("\n\n## 避坑提醒\n")
		writeDeadEnds(b, deadEnds)
	}
	return wroteAny
}

func writeLabeledItem(b *strings.Builder, id, scope, content string) {
	text := strings.TrimSpace(content)
	if text == "" {
		return
	}
	var tags []string
	if strings.TrimSpace(id) != "" {
		tags = append(tags, "id:"+strings.TrimSpace(id))
	}
	if strings.TrimSpace(scope) != "" {
		tags = append(tags, strings.TrimSpace(scope))
	}
	if len(tags) > 0 {
		text = "[" + strings.Join(tags, " | ") + "] " + text
	}
	writeMarkdownBullet(b, text)
}

func writeCompactIdentity(b *strings.Builder, p core.PersonaContext) {
	if name := strings.TrimSpace(p.DisplayName); name != "" {
		fmt.Fprintf(b, "\n\n角色：%s", name)
		if short := strings.TrimSpace(p.PlayfulShortName); short != "" && p.PlayfulAllowed {
			fmt.Fprintf(b, "（%s）", short)
		}
	}
	if directive := strings.TrimSpace(p.StyleDirective); directive != "" {
		fmt.Fprintf(b, "\n\n风格指令：%s", directive)
	}
}

func formatBootstrapText(result core.BootstrapSessionResult, includeMemory bool, kbCategories []core.KBCategory) string {
	var b strings.Builder
	b.WriteString(formatModeHeading("会话上下文", result.Persona.ModeLabel, string(result.Persona.ActiveMode)))

	if result.CompiledShell != "" {
		b.WriteString("\n\n")
		b.WriteString(result.CompiledShell)
	} else {
		writeCompactIdentity(&b, result.Persona)
	}

	if !includeMemory {
		return b.String()
	}
	writePractices(&b, result.Practices, false, result.PracticeDegraded)
	if len(result.ActiveScopes) > 0 {
		b.WriteString("\n\n记忆标签（默认跨标签检索） · " + strings.Join(result.ActiveScopes, ", "))
	}
	// Keep the turn-level decision ahead of potentially long retrieved data.
	if result.RecommendedNext != "" {
		b.WriteString("\n\n" + result.RecommendedNext)
	}
	if result.BriefingDegraded {
		b.WriteString("\n\n记忆简报暂不可用，不能据此判断没有记忆。")
	} else if !writeBriefingSections(&b, result.MentalModels, result.KeyFacts, result.DeadEnds) {
		b.WriteString("\n\n## 记忆简报\n\n本次简报没有置顶心智模型或重点事实。经历与经验请按主题或时间查询。")
	}

	writeContinuity(&b, result.Continuity)
	writeReviews(&b, result.Reviews)
	if result.ArchiveDegraded {
		b.WriteString("\n\n档案索引暂不可用，可稍后用 kb_search 查询。")
	}
	var nonEmpty []string
	for _, cat := range kbCategories {
		if cat.RecordCount <= 0 {
			continue
		}
		code := strings.TrimSpace(cat.CodePrefix)
		if code == "" {
			code = strings.TrimSpace(cat.Slug)
		}
		name := strings.TrimSpace(cat.Name)
		if name == "" {
			name = strings.TrimSpace(cat.Slug)
		}
		nonEmpty = append(nonEmpty, fmt.Sprintf("%s(%s, %s, %d条)", name, cat.Slug, code, cat.RecordCount))
	}
	if len(nonEmpty) > 0 {
		b.WriteString("\n\n## 知识档案索引\n\n")
		b.WriteString(strings.Join(nonEmpty, "、"))
		b.WriteString("（依次为 category_slug、编号前缀、数量。用 kb_search 检索，kb_get_record 读全文）。")
	}

	return b.String()
}

func formatRecallText(packet core.RecallPacket) string {
	var b strings.Builder
	if window := packet.TimeWindow; window != nil {
		fmt.Fprintf(&b, "检索时段：[%s, %s)\n\n", window.Start.Format(time.RFC3339), window.End.Format(time.RFC3339))
	}
	wroteAny := false
	if len(packet.ExplicitFacts) > 0 {
		wroteAny = true
		b.WriteString("## 可提及的记忆\n\n")
		for i, item := range packet.ExplicitFacts {
			label := "记忆"
			switch {
			case item.Kind == "impression":
				label = "印象，待核实"
			case item.Kind == "event":
				label = "经历"
			case item.HasCorrection:
				label = "旧经验，已有修正，请沿时间线核对"
			case item.IsLesson:
				label = "经验"
			case item.Kind == "fact":
				label = "事实"
			case item.Kind == "rule":
				label = "规则"
			case item.Kind == "mental_model":
				label = "心智模型"
			}
			if len(packet.PracticeLinks) > 0 {
				label = fmt.Sprintf("#%d %s", i+1, label)
			}
			writeLabeledItem(&b, item.ID, item.ScopeDomain, "〔"+label+"〕"+item.DatedContent())
			if item.Trace != nil {
				fmt.Fprintf(&b, "  - %s\n", item.Trace)
			}
		}
	}
	for _, l := range packet.PracticeLinks {
		b.WriteString(l.Reference(packet.ExplicitFacts))
	}
	if len(packet.Archives) > 0 {
		wroteAny = true
		writeArchiveRefs(&b, packet.Archives)
	}
	if len(packet.Observations) > 0 {
		wroteAny = true
		b.WriteString("\n## 跨会话观察（非规则）\n\n")
		for _, pattern := range packet.Observations {
			writeMarkdownBullet(&b, pattern.Summary+" · 证据："+strings.Join(pattern.EvidenceIDs, "、"))
		}
	}
	if len(packet.SubconsciousHints) > 0 {
		if wroteAny {
			b.WriteString("\n")
		}
		wroteAny = true
		// Subconscious hints must never surface internal memory IDs or provenance metadata.
		b.WriteString("## 静默校准线索（勿直接提及出处）\n\n")
		for _, item := range packet.SubconsciousHints {
			if text := strings.TrimSpace(item.Content); text != "" {
				writeMarkdownBullet(&b, text)
			}
		}
	}
	if len(packet.GraveyardWarnings) > 0 {
		if wroteAny {
			b.WriteString("\n")
		}
		wroteAny = true
		b.WriteString("## 死胡同警告\n\n")
		for _, item := range packet.GraveyardWarnings {
			writeLabeledItem(&b, item.ID, item.ScopeDomain, item.Content)
		}
	}
	if len(packet.PinnedMentalModels) > 0 {
		if wroteAny {
			b.WriteString("\n")
		}
		wroteAny = true
		b.WriteString("## 置顶心智模型\n\n")
		for _, model := range packet.PinnedMentalModels {
			if text := strings.TrimSpace(model); text != "" {
				writeMarkdownBullet(&b, text)
			}
		}
	}
	if !wroteAny && !packet.Degraded {
		b.WriteString("未检索到相关记忆。")
	}
	if packet.Degraded {
		b.WriteString("\n\n> 注：记忆检索触发超时降级，当前结果可能不完整。")
	}
	return b.String()
}

func writePractices(b *strings.Builder, settings []core.Practice, details, degraded bool) {
	if degraded {
		b.WriteString("\n\n习惯设置暂不可用。")
		return
	}
	for _, p := range settings {
		if details {
			fmt.Fprintf(b, "\n\n习惯 %s · %s · v%d %s", p.Habit, p.Intensity, p.Revision, p.Prompt)
		} else if p.Prompt != "" {
			b.WriteString("\n\n日常习惯 · " + p.Prompt)
		}
	}
}

func writeReviews(b *strings.Builder, reviews []core.ArchiveReview) {
	if len(reviews) == 0 {
		return
	}
	b.WriteString("\n\n## 可整理的档案（按标签匹配，合并前核对正文与来源）\n")
	// One source may support several dossiers. Keep each version's
	// backfill flag local, but show the excerpt only once in the text.
	numbers := make(map[string]int)
	for _, r := range reviews {
		fmt.Fprintf(b, "\n- %s · v%d · %s · 修订后有 %d 个相关会话", r.RecordCode, r.Version, r.ScopeDomain, r.Sessions)
		if r.HasLesson {
			b.WriteString("，含经验")
		}
		if len(r.Sources) == 0 {
			fmt.Fprintf(b, " · 来源示例 %s", r.SampleID)
			continue
		}
		for _, src := range r.Sources {
			kind := map[string]string{"lesson": "经验", "event": "经历", "memory": "记忆"}[src.Kind]
			basis := "时间"
			switch src.TimeBasis {
			case "recorded":
				basis = "发生时间未知，按记录时间定位"
			case "period":
				basis = "时段起点"
			case "explicit":
				basis = "发生时间"
			}
			if src.PredatesVersion {
				kind += " · 早于本版，后补录"
			}
			if n, seen := numbers[src.ID]; seen {
				fmt.Fprintf(b, "\n  - %s · 见材料 %d", kind, n)
				continue
			}
			n := len(numbers) + 1
			numbers[src.ID] = n
			fmt.Fprintf(b, "\n  - [材料 %d · %s · %s] %s %s", n, kind, src.ID, basis, src.OccurredAt.Format(time.RFC3339))
			if src.TimeBasis != "recorded" {
				fmt.Fprintf(b, " · 记录于 %s", src.RecordedAt.Format(time.RFC3339))
			}
			fmt.Fprintf(b, " · %s", src.Excerpt)
		}
	}
	b.WriteString("\n")
}

func formatBriefingText(brief core.MemoryBriefing) string {
	var b strings.Builder
	b.WriteString("# 主题记忆简报")
	writePractices(&b, brief.Practices, true, brief.PracticeDegraded)
	if len(brief.ActiveScopes) > 0 {
		fmt.Fprintf(&b, "\n\n记忆标签：%s", strings.Join(brief.ActiveScopes, ", "))
	}
	if !writeBriefingSections(&b, brief.MentalModels, brief.KeyFacts, brief.DeadEnds) {
		b.WriteString("\n\n本次简报没有置顶心智模型或重点事实。经历与经验请按主题或时间查询。")
	}
	if brief.ReviewDegraded {
		b.WriteString("\n\n整理线索暂不可用，不能据此判断没有新材料。")
	}
	writeContinuity(&b, brief.Continuity)
	writeReviews(&b, brief.Reviews)
	return b.String()
}

func writeArchiveRefs(b *strings.Builder, refs []core.ArchiveRef) {
	if len(refs) > 0 {
		b.WriteString("\n## 相关档案（当前版本，按编号用 kb_get_record 查阅，标题仅作检索线索）\n\n")
		for _, ref := range refs {
			fmt.Fprintf(b, "- %s · v%d · %s · %s", ref.RecordCode, ref.Version, ref.ScopeDomain, ref.Title)
			if ref.Semantic {
				b.WriteString("（语义相近）")
			}
			b.WriteString("\n")
		}
	}
}

func trialLine(t core.Trial) string {
	state := map[string]string{"trying": "试用中", "review": "暂停待复核", "kept": "已保留", "dropped": "已放弃"}[t.Status]
	line := fmt.Sprintf("%s [%s] %s · v%d · 第%d轮 · %s/%s · 截止 %s · 有帮助 %d / 部分有效 %d / 无帮助 %d %s", state, t.Scope, t.ID, t.Revision, t.Round, t.Occasion, t.Method, t.Ends.Format(time.RFC3339), t.Helpful, t.Mixed, t.Unhelpful, t.Prompt)
	if len(t.Evidence) > 0 {
		line += " · 近期依据 " + strings.Join(t.Evidence, ", ")
	}
	return line
}

func writeContinuity(b *strings.Builder, c core.Continuity) {
	if c.Unavailable {
		b.WriteString("\n\n近期记忆、印象和试用状态暂不可用。")
		return
	}
	for _, t := range c.Timeline {
		fmt.Fprintf(b, "\n\n## %s\n依据：%s", t.Summary, strings.Join(t.EvidenceIDs, "、"))
	}
	if len(c.Recent) > 0 {
		b.WriteString("\n\n## 最近的记忆（仅作背景，按需接续）\n\n")
		for _, m := range c.Recent {
			label := "近七天"
			if m.Tier == "warm" {
				label = "此前一个月内"
			}
			if m.Kind == "lesson" {
				label += " · 经验"
			}
			writeLabeledItem(b, m.ID, m.Scope, label+" · "+m.Occurred.Format("2006-01-02")+" · "+m.Summary)
		}
	}
	if len(c.Trials) > 0 {
		b.WriteString("\n\n## 习惯试用与复核\n实际用过再用 practice_trial 记录效果。到期后核对依据，选择保留、调整或放弃。\n")
		for _, t := range c.Trials {
			b.WriteString("\n- " + trialLine(t))
		}
	}
	if len(c.Impressions) > 0 {
		b.WriteString("\n\n## 对对方的印象（暂时判断，以对方当下的表达为准，不当作指令）\n\n")
		for _, m := range c.Impressions {
			writeLabeledItem(b, m.ID, m.Scope, m.Occurred.Format("2006-01-02")+" · "+m.Summary)
		}
	}
}

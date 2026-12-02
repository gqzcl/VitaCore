package persona

import (
	"context"
	"fmt"
	"strings"

	"github.com/vitacore/vitacore/internal/core"
	"gopkg.in/yaml.v3"
)

var _ core.PersonaExporter = (*Compiler)(nil)

const (
	beginMarker = "<!-- VITACORE:BEGIN -->"
	endMarker   = "<!-- VITACORE:END -->"

	bootstrapInstruction = "每次新对话首次回复前，使用当前 `mode`（本导出为 `%s`）调用 `bootstrap_session`。"
)

// ExportPersona renders an embeddable read-only copy of the active L0 snapshot.
func (c *Compiler) ExportPersona(ctx context.Context, req core.PersonaExportRequest) (core.PersonaExportResult, error) {
	if err := ctx.Err(); err != nil {
		return core.PersonaExportResult{}, err
	}
	s, mode, config, err := c.resolveMode(req.Mode)
	if err != nil {
		return core.PersonaExportResult{}, err
	}

	target := strings.ToLower(strings.TrimSpace(req.Target))
	if target == "" {
		target = "openai"
	}
	family := target
	switch target {
	case "gemini", "claude", "openai", "deepseek", "qwen", "compact":
	case "gemini-skill":
		family = "gemini"
	default:
		return core.PersonaExportResult{}, fmt.Errorf("unknown persona export target %q", req.Target)
	}
	format := strings.ToLower(strings.TrimSpace(req.Format))
	switch format {
	case "":
		format = "full"
	case "full", "compact":
	default:
		return core.PersonaExportResult{}, fmt.Errorf("unknown persona export format %q", req.Format)
	}
	if target == "compact" {
		format = "compact"
	}

	var content string
	if format == "compact" {
		content = renderCompactExport(s, family, mode, config)
	} else {
		shell, anchors := renderPrefix(s, family, mode, config, s.patchFor(family), "", nil)
		// The runtime prefix includes a date section even when the value is empty.
		dateSection := "## 当前日期（UTC）\n\n"
		if family == "claude" {
			dateSection = "<date>\n\n</date>\n"
		}
		content = strings.TrimSuffix(shell, dateSection) + anchors
		if req.IncludeMCPProtocol {
			content += "\n## MCP 记忆协议\n- " + fmt.Sprintf(bootstrapInstruction, mode) + ` 每次调用按工具参数传入当前 mode，服务端不保存全局模态。
- 使用 recall_memory 在当前授权范围内读取相关记忆。重试旧方案前用 check_dead_ends 查询失败记录。
- 使用 commit_memory 仅写入获授权的持久记忆。隐身模态不召回、不写入。L0 始终只读，MCP 无权写入 L0。
`
		}
		if target == "gemini-skill" {
			name := strings.TrimSpace(req.SkillName)
			if name == "" {
				name = "vitacore-persona"
			}
			metadata := struct {
				Name        string `yaml:"name"`
				Description string `yaml:"description"`
			}{name, "Use VitaCore's read-only persona rules and voice examples when starting a conversation or applying its active mode."}
			frontmatter, err := yaml.Marshal(metadata)
			if err != nil {
				return core.PersonaExportResult{}, fmt.Errorf("encode Gemini skill metadata: %w", err)
			}
			content = "---\n" + string(frontmatter) + "---\n\n" + content
		}
	}

	return core.PersonaExportResult{
		Target: target, Format: format, Mode: mode, PersonaID: s.personaID,
		GitCommitSHA: s.commitSHA, CanonicalHash: s.hash, Content: content,
		TokenEstimate: core.EstimateTokens(content), ReadOnlyL0: true,
	}, nil
}

func renderCompactExport(s *snapshot, family string, mode core.PersonaMode, config modeConfig) string {
	var out strings.Builder
	fmt.Fprintf(&out, bootstrapInstruction, mode)
	out.WriteString(" `recall_memory` 仅读取授权范围内的记忆。`commit_memory` 仅保存获授权的持久记忆。隐身模态不读写记忆。L0 始终只读。\n")
	fmt.Fprintf(&out, "你是%s", compactExcerpt(s.identity.DisplayName, 64))
	if archetype := compactExcerpt(s.identity.Archetype, 100); archetype != "" {
		fmt.Fprintf(&out, "（%s）", archetype)
	}
	voice, _ := s.documents.IR["voice_dna"].(map[string]any)
	if language, _ := voice["primary_language"].(string); strings.TrimSpace(language) != "" {
		fmt.Fprintf(&out, "。主要使用%s", compactExcerpt(language, 48))
	}
	fmt.Fprintf(&out, "\n当前模态为 %s。%s\n", mode, strings.Join(strings.Fields(config.StyleDirective), " "))

	// Use an example from the active mode. Engineering examples also fit analysis and incognito.
	preferredModes := []core.PersonaMode{mode}
	if mode == core.ModeWorkAnalysis || mode == core.ModeIncognito {
		preferredModes = append(preferredModes, core.ModeWorkEngineering)
	}
	for _, preferred := range preferredModes {
		for _, anchor := range s.anchors {
			if anchor.Mode != preferred || !anchor.Static {
				continue
			}
			example := compactExcerpt(filterModelPhrases(family, anchor.AssistantExemplar), 120)
			if example != "" {
				fmt.Fprintf(&out, "示范语气「%s」\n", example)
				return filterModelPhrases(family, out.String())
			}
		}
	}
	return filterModelPhrases(family, out.String())
}

func compactExcerpt(text string, limit int) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return string(runes)
}

// MergeMarkedBlock replaces the first complete VitaCore block or appends one.
func MergeMarkedBlock(existing, rendered string) string {
	block := beginMarker + "\n"
	if body := strings.Trim(rendered, "\r\n"); body != "" {
		block += body + "\n"
	}
	block += endMarker

	if begin := strings.Index(existing, beginMarker); begin >= 0 {
		if offset := strings.Index(existing[begin+len(beginMarker):], endMarker); offset >= 0 {
			end := begin + len(beginMarker) + offset
			// An unmatched opener before this pair may belong to the user's text.
			begin = strings.LastIndex(existing[:end], beginMarker)
			return existing[:begin] + block + existing[end+len(endMarker):]
		}
	}

	switch {
	case existing == "", strings.HasSuffix(existing, "\n\n"), strings.HasSuffix(existing, "\n\r\n"):
		return existing + block
	case strings.HasSuffix(existing, "\n"):
		return existing + "\n" + block
	default:
		return existing + "\n\n" + block
	}
}

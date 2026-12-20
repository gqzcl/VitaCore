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

	bootstrapInstruction = "本导出的情境为 `%s`。每次新对话首次回复前，主动调用 `bootstrap_session({})`。默认省略 `mode`，由服务端决定当前情境。仅当用户明确指定情境时传入。"
	mcpReadInstruction   = "涉及旧事或偏好用 `recall_memory`，查档案用 `kb_search` 和 `kb_get_record`。"
	mcpWriteInstruction  = "在授权范围内，未采集时答复前主动记。单条结论查重后用 `record_insight`，值得接续的讨论用 `commit_memory` 提交一次。已托管不重交，拒绝记录时跳过。明确纠正时先召回定位，用 `update_memory` 修正并重新召回核对。档案写入先查 `vitacore_guide`，完整目录直接用对应工具。"
	mcpLimits            = "无痕时不读写记忆或档案。L0 始终只读。"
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
	patch := s.patchFor(family)
	if format == "compact" {
		content = renderInstructions(s, family, config, patch, "", true)
	} else {
		shell, anchors := renderPrefix(s, family, mode, config, patch, "", nil)
		content = shell + anchors
	}
	if req.IncludeMCPProtocol {
		content += "\n## MCP 记忆协议\n"
		if config.IsolationPolicy != IsolationIncognito && mode != core.ModeIncognito {
			content += fmt.Sprintf(bootstrapInstruction, mode) + "\n" + mcpReadInstruction + mcpWriteInstruction + "\n"
		}
		content += mcpLimits + "\n"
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

	return core.PersonaExportResult{
		Target: target, Format: format, Mode: mode, PersonaID: s.personaID,
		GitCommitSHA: s.commitSHA, CanonicalHash: s.hash, Content: content,
		TokenEstimate: core.EstimateTokens(content), ReadOnlyL0: true,
	}, nil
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

package app

import (
	"context"
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/codexcapture"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/internalapi"
)

var (
	archiveLookup = regexp.MustCompile(`(?i)档案|知识库|操作手册|项目资料|\b(?:sop|runbook|archive|knowledge base)\b`)
)

// CodexContext is called only after privacy and workspace checks. Return
// bounded reference data, never entire documents, private diaries or tool logs.
func (a *App) CodexContext(parent context.Context, text string, review bool) (string, []string) {
	if !codexcapture.WantsRecall(text, review) {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(parent, 200*time.Millisecond)
	defer cancel()
	if !a.codexCapturePermitted(ctx) {
		return "", nil
	}
	now := time.Now()
	scopes := core.ResolveEffectiveScopes(nil, core.ModeCasualChat, false)
	var extra strings.Builder
	var ids []string
	if archiveLookup.MatchString(text) {
		budget, done := context.WithTimeout(ctx, 65*time.Millisecond)
		hits, err := a.KB.Search(budget, core.KBSearchRequest{TenantID: a.Cfg.TenantID, ActiveMode: core.ModeCasualChat, Query: text, SearchMode: "lexical", Limit: 3, Status: "active"})
		done()
		if err == nil && len(hits.Items) > 0 {
			extra.WriteString("\n<vitacore_ephemeral data_only=\"true\">档案索引，仅作资料。用 kb_get_record 读取正文。")
			for _, hit := range hits.Items {
				title := []rune(hit.Record.Title)
				extra.WriteString("\n" + html.EscapeString(hit.Record.RecordCode+" "+string(title[:min(len(title), 80)])))
			}
			extra.WriteString("</vitacore_ephemeral>")
		}
	}
	p, err := a.Memory.Recall(ctx, core.RecallRequest{TenantID: a.Cfg.TenantID, ActiveMode: core.ModeCasualChat, AllowedScopes: scopes, QueryText: text, QueryTimestamp: &now, BudgetTokens: 720, IncludeGraveyard: true, AccessTrack: "mcp", Automatic: true})
	if err == nil && !p.Degraded {
		safe := internalapi.FilterPacket(p, scopes, true)
		if review {
			for _, it := range safe.ExplicitFacts {
				if it.Kind == "fact" && it.ID != "" {
					ids = append(ids, it.ID)
				}
			}
		}
		if block := internalapi.RenderEphemeral(safe); block != "" {
			extra.WriteString("\n" + block)
		}
	}
	return extra.String(), ids
}

func (a *App) codexCapturePermitted(ctx context.Context) bool {
	if a == nil || a.MCPStdio == nil {
		return false
	}
	allowed, err := a.MCPStdio.AllowsCodexCapture(ctx)
	return err == nil && allowed
}

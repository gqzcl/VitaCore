package app

import (
	"context"
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/internalapi"
)

var (
	recallCue     = regexp.MustCompile(`(?i)记得|记忆里|回忆|回顾|当时|上次|之前|以前|原来怎么|后来|昨天|前天|上周|上个|最近几|曾经|那次|那天|那时候|我们一起|还记|我的偏好|我的习惯|按惯例|往常|老规矩|接着上|沿用|照旧|按之前|怎么解决的|踩过|又遇到|又失败|经验|复盘|档案|知识库|时间线|上回|之前说过|\b(?:remember|last time|previously|yesterday|timeline|last week|used to|as usual|past decision)\b`)
	archiveLookup = regexp.MustCompile(`(?i)档案|知识库|操作手册|项目资料|\b(?:sop|runbook|archive|knowledge base)\b`)
	noLookup      = regexp.MustCompile(`(?i)不要.{0,8}(?:查|读取|回忆|检索)|别查|不许查|禁止.{0,6}(?:查|回忆)|只凭|仅凭|不要使用记忆|do not (?:search|recall|use)|don't (?:search|recall|use)`)
)

// CodexContext is called only after privacy and workspace checks. Return
// bounded reference data, never entire documents, private diaries or tool logs.
func (a *App) CodexContext(parent context.Context, text string, review bool) (string, []string) {
	if (!review && !recallCue.MatchString(text)) || noLookup.MatchString(text) || len(text) > 4096 {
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

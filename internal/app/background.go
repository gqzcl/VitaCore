package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/kb"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/persona"
)

// Only the host selects tenant and domain. Resolve on every call because
// the worker and the admin gateway need not share a process.
func (e *runtimeExtractor) background(compiler *persona.Compiler, mem *memory.Service, archives *kb.Service) memory.BackgroundReader {
	return func(ctx context.Context, r memory.BackgroundRequest) (memory.Background, error) {
		var bg memory.Background
		denied := errors.New("background scope unavailable")
		if r.Tenant != e.cfg.TenantID || !slices.Contains(core.ResolveEffectiveScopes(nil), r.Scope) {
			return bg, denied
		}
		p, err := compiler.ReadActiveContext(ctx, r.Model)
		if err != nil {
			return bg, err
		}
		scopes := core.ResolveEffectiveScopes([]string{r.Scope})
		if len(scopes) == 0 ||
			!slices.Contains(p.AllowedDomains, r.Scope) || slices.Contains(p.BlockedDomains, r.Scope) || slices.Contains(p.BlockedDomains, "*") {
			return bg, denied
		}
		bg.Shell = p.CompactModelText
		if r.Dream {
			bg.Shell = p.ModelText
			if strings.TrimSpace(bg.Shell) == "" {
				return bg, denied
			}
		}
		if r.ShellOnly || r.Query == "" {
			return bg, nil
		}
		if r.Dream && r.Knowledge && r.FollowUp {
			result, err := archives.Search(ctx, core.KBSearchRequest{TenantID: r.Tenant, ScopeDomain: r.Scope, Query: r.Query, SearchMode: "lexical", Status: "active", IncludeBody: true, Limit: 3})
			if err != nil {
				return bg, err
			}
			var notes []string
			for _, hit := range result.Items {
				rec := hit.Record
				if rec.ScopeDomain != r.Scope || rec.Status != "active" || rec.DeletedAt != nil {
					continue
				}
				switch core.TrustTier(rec.SourceTrustTier) {
				case core.TrustUserExplicit, core.TrustUserImplicit, core.TrustAssistantDerived:
					text := []rune(rec.RecordCode + " " + rec.Title + " " + rec.Summary + " " + hit.Snippet + " " + rec.BodyMarkdown)
					notes = append(notes, string(text[:min(len(text), 430)]))
				}
			}
			bg.ArchiveSummary = strings.Join(notes, "\n")
			if len(notes) == 0 {
				bg.ArchiveSummary = "未找到当前情境下可用的档案。"
			}
			return bg, nil
		}
		packet, err := mem.RecallBackground(ctx, core.RecallRequest{
			TenantID: r.Tenant, AllowedScopes: scopes,
			QueryText: r.Query, Automatic: !r.FollowUp, IncludeArchives: r.FollowUp, IncludeGraveyard: true,
			BudgetTokens: 1500, AccessTrack: "internal",
		}, r.ExcludeIDs)
		if err != nil || packet.Degraded {
			return bg, nil
		}
		bg.Packet = packet
		for _, ref := range packet.Archives {
			if ref.ScopeDomain != r.Scope {
				continue
			}
			d, err := archives.GetRecord(ctx, core.KBGetRecordRequest{TenantID: r.Tenant, Ref: ref.RecordCode})
			rec := d.Record
			if err != nil || rec.ScopeDomain != r.Scope || rec.CurrentVersion != ref.Version || rec.RecordCode != ref.RecordCode || rec.Status != "active" {
				break
			}
			switch core.TrustTier(rec.SourceTrustTier) {
			case core.TrustUserExplicit, core.TrustUserImplicit, core.TrustAssistantDerived:
				bg.ArchiveSummary = rec.Title + " " + rec.Summary
			}
			break
		}
		return bg, nil
	}
}

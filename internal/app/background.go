package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/kb"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/persona"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// Only the host selects tenant, domain and mode. Resolve on every call because
// the worker and the admin gateway need not share a process.
func (e *runtimeExtractor) background(compiler *persona.Compiler, mem *memory.Service, archives *kb.Service) memory.BackgroundReader {
	return func(ctx context.Context, r memory.BackgroundRequest) (memory.Background, error) {
		var bg memory.Background
		denied := errors.New("background scope unavailable")
		if r.Tenant != e.cfg.TenantID || !slices.Contains(core.ResolveEffectiveScopes(nil, "", false), r.Scope) {
			return bg, denied
		}
		mode := core.PersonaMode(e.cfg.DefaultMode)
		row, err := sqlcgen.New(e.pool).GetRuntimeSetting(ctx, sqlcgen.GetRuntimeSettingParams{TenantID: r.Tenant, SettingKey: "active_default_mode"})
		if err == nil {
			mode = core.PersonaMode(strings.TrimSpace(row.SettingValue))
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return bg, err
		}
		p, isolation, err := compiler.ReadActiveContext(ctx, mode, r.Model)
		if err != nil {
			return bg, err
		}
		work := e.cfg.ForceWorkMode || isolation == persona.IsolationWorkIsolated
		scopes := core.ResolveEffectiveScopes([]string{r.Scope}, p.ActiveMode, work)
		if isolation == persona.IsolationIncognito || len(scopes) == 0 ||
			!slices.Contains(p.AllowedDomains, r.Scope) || slices.Contains(p.BlockedDomains, r.Scope) || slices.Contains(p.BlockedDomains, "*") {
			return bg, denied
		}
		bg.Shell = p.CompactModelText
		if r.ShellOnly || r.Query == "" {
			return bg, nil
		}
		packet, err := mem.RecallBackground(ctx, core.RecallRequest{
			TenantID: r.Tenant, AllowedScopes: scopes, ActiveMode: p.ActiveMode, HasWorkTools: work,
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
			d, err := archives.GetRecord(ctx, core.KBGetRecordRequest{TenantID: r.Tenant, Ref: ref.RecordCode, ActiveMode: p.ActiveMode, HasWorkTools: work})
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

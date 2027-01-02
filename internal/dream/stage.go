package dream

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

const (
	episodesTable = "memory_episodes"
	edgesTable    = "kg_edges"
	rulesTable    = "experience_rules"
	modelsTable   = "mental_models"
	pairsTable    = "kg_entity_cooccurrences"
)

type proposal struct {
	phase, action, risk string
	target              rowKey
	before              json.RawMessage
	after               any
	quotes              []quoteRef
}

type episodeChange struct {
	TargetState string     `json:"target_state"`
	Retention   float32    `json:"retention_score"`
	KeepID      *uuid.UUID `json:"canonical_episode_id,omitempty"`
}

type edgeChange struct {
	TrustState string   `json:"trust_state"`
	Evidence   evidence `json:"evidence"`
}

type pairChange struct {
	Scope    string      `json:"scope_domain"`
	First    uuid.UUID   `json:"entity_id_1"`
	Second   uuid.UUID   `json:"entity_id_2"`
	Count    int32       `json:"cooccurrence_count"`
	Last     time.Time   `json:"last_cooccurred_at"`
	Sessions []string    `json:"evidence_session_ids"`
	Turns    []uuid.UUID `json:"evidence_turn_ids"`
}

type evidence struct {
	QuoteContexts []quoteContext `json:"quote_contexts,omitempty"`
	SummaryDigest string         `json:"summary_digest,omitempty"`
	Synthesized   bool           `json:"synthesized,omitempty"`
	Scope         string         `json:"scope_domain"`
	Turns         []uuid.UUID    `json:"turn_ids"`
	Quotes        []quoteRef     `json:"quote_refs"`
	Episodes      []uuid.UUID    `json:"episode_ids,omitempty"`
	Events        []uuid.UUID    `json:"event_ids,omitempty"`
}

type stageData struct {
	tenant         string
	watermark      time.Time
	turns          []sqlcgen.ConversationTurn
	byTurn         map[uuid.UUID]sqlcgen.ConversationTurn
	episodes       []sqlcgen.MemoryEpisode
	forgotten      map[string]bool
	noninteractive map[string]bool
}

func (e *Engine) stage(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, run sqlcgen.DreamRun, synthesized preSynthesizedModels, summary *diarySummary) error {
	data, err := loadStageData(ctx, tx, q, run)
	if err != nil {
		return err
	}
	light, err := data.light(ctx, tx)
	if err != nil {
		return fmt.Errorf("light phase: %w", err)
	}
	rem, dropped, err := e.rem(ctx, tx, q, data, synthesized)
	if err != nil {
		return fmt.Errorf("REM phase: %w", err)
	}
	if !synthesized.Enabled {
		standalone, err := stageSummaries(ctx, tx, run)
		if err != nil {
			return fmt.Errorf("standalone review: %w", err)
		}
		rem = append(rem, standalone...)
	}
	deep, err := data.forgetting(ctx, tx, q, e.now())
	if err != nil {
		return fmt.Errorf("deep forgetting pass: %w", err)
	}
	// Prefer the retention decision when both passes act on the same episode.
	demoted := make(map[uuid.UUID]bool)
	for _, p := range deep {
		demoted[p.target.ID] = true
	}
	light = slices.DeleteFunc(light, func(p proposal) bool {
		if p.action != "dedup_episode" {
			return false
		}
		return demoted[p.target.ID] || demoted[*p.after.(episodeChange).KeepID]
	})

	*summary = summarizeDiary(light, rem, deep, dropped)
	if err := stageMaskLessons(ctx, tx, run); err != nil {
		return fmt.Errorf("stage mask lessons: %w", err)
	}
	if err := data.indexDay(ctx, tx, run, synthesized.Focus); err != nil {
		return fmt.Errorf("index dream day: %w", err)
	}
	return persistProposals(ctx, q, run, data, slices.Concat(light, rem, deep), *summary)
}
func persistProposals(ctx context.Context, q *sqlcgen.Queries, run sqlcgen.DreamRun, data stageData, proposals []proposal, summary diarySummary) error {
	episodes := make(map[uuid.UUID]sqlcgen.MemoryEpisode, len(data.episodes))
	for _, ep := range data.episodes {
		episodes[ep.EpisodeID] = ep
	}
	var diff strings.Builder
	for _, p := range proposals {
		after, err := json.MarshalIndent(p.after, "", "  ")
		if err != nil {
			return err
		}
		quotes := make([]string, 0, len(p.quotes))
		for _, ref := range p.quotes {
			quotes = append(quotes, ref.Text)
		}
		quoteJSON, err := json.Marshal(quotes)
		if err != nil {
			return err
		}
		key, err := json.Marshal(p.target)
		if err != nil {
			return err
		}
		hash := sha256.New()
		hash.Write([]byte(p.action))
		hash.Write(key)
		hash.Write(after)
		evidenceSessions, evidenceTurns, err := data.proposalLineage(p, episodes)
		if err != nil {
			return err
		}
		row, err := q.InsertDreamProposal(ctx, sqlcgen.InsertDreamProposalParams{
			DreamRunID: run.DreamRunID, OperationHash: fmt.Sprintf("%x", hash.Sum(nil)),
			Phase: p.phase, ActionType: p.action, RiskLevel: p.risk, TargetTable: p.target.Table,
			TargetID:    pgtype.UUID{Bytes: p.target.ID, Valid: p.target.ID != uuid.Nil},
			BeforeState: p.before, AfterState: after, EvidenceQuotes: quoteJSON, Decision: "pending",
			EvidenceSessionIds: evidenceSessions, EvidenceTurnIds: evidenceTurns,
		})
		if err != nil {
			return err
		}
		writeDiff(&diff, row.ProposalID, p, after)
	}
	return q.UpdateDreamRunStaged(ctx, sqlcgen.UpdateDreamRunStagedParams{
		TenantID: run.TenantID, DreamRunID: run.DreamRunID,
		NarrativeDiary: optionalText(summary.template()), UnifiedDiffMd: pgtype.Text{String: diff.String(), Valid: true},
	})
}

func quoteLineage(quotes []quoteRef, byTurn map[uuid.UUID]sqlcgen.ConversationTurn) ([]string, []uuid.UUID) {
	sessions := make([]string, 0, len(quotes))
	turns := make([]uuid.UUID, 0, len(quotes))
	for _, ref := range quotes {
		turns = append(turns, ref.TurnID)
		if turn, ok := byTurn[ref.TurnID]; ok {
			sessions = append(sessions, turn.SessionID)
		}
	}
	return sessions, turns
}

func normalizeLineage(sessions []string, turns []uuid.UUID) ([]string, []uuid.UUID) {
	sessions = slices.DeleteFunc(sessions, func(id string) bool { return id == "" })
	turns = slices.DeleteFunc(turns, func(id uuid.UUID) bool { return id == uuid.Nil })
	slices.Sort(sessions)
	slices.SortFunc(turns, compareUUID)
	if len(sessions) == 0 {
		sessions = []string{}
	}
	if len(turns) == 0 {
		turns = []uuid.UUID{}
	}
	return slices.Compact(sessions), slices.Compact(turns)
}

func (d stageData) proposalLineage(p proposal, episodes map[uuid.UUID]sqlcgen.MemoryEpisode) ([]string, []uuid.UUID, error) {
	sessions, turns := quoteLineage(p.quotes, d.byTurn)
	if p.before != nil {
		// Snapshots retain lineage even when the affected row predates this run's window.
		var prior struct {
			SourceSessionID string      `json:"source_session_id"`
			SourceTurnIDs   []uuid.UUID `json:"source_turn_ids"`
			Sessions        []string    `json:"evidence_session_ids"`
			Turns           []uuid.UUID `json:"evidence_turn_ids"`
		}
		if err := json.Unmarshal(p.before, &prior); err != nil {
			return nil, nil, fmt.Errorf("read %s proposal lineage: %w", p.action, err)
		}
		sessions = append(sessions, prior.SourceSessionID)
		sessions = append(sessions, prior.Sessions...)
		turns = append(turns, prior.SourceTurnIDs...)
		turns = append(turns, prior.Turns...)
	}
	switch change := p.after.(type) {
	case episodeChange:
		if change.KeepID != nil {
			kept := episodes[*change.KeepID]
			sessions = append(sessions, kept.SourceSessionID)
			turns = append(turns, kept.SourceTurnIds...)
		}
	case edgeChange:
		turns = append(turns, change.Evidence.Turns...)
	case ruleChange:
		sessions = append(sessions, change.Sessions...)
		turns = append(turns, change.Turns...)
	case modelChange:
		sessions = append(sessions, change.EvidenceSessionIDs...)
		turns = append(turns, change.EvidenceTurnIDs...)
		turns = append(turns, change.Evidence.Turns...)
	case pairChange:
		sessions = append(sessions, change.Sessions...)
		turns = append(turns, change.Turns...)
	}
	for _, id := range turns {
		if turn, ok := d.byTurn[id]; ok {
			sessions = append(sessions, turn.SessionID)
		}
	}
	sessions, turns = normalizeLineage(sessions, turns)
	return sessions, turns, nil
}

func writeDiff(out *strings.Builder, id uuid.UUID, p proposal, after []byte) {
	fmt.Fprintf(out, "--- a/%s/%s\n+++ b/%s/%s\n", p.target.Table, id, p.target.Table, id)
	var oldLines []string
	if len(p.before) != 0 {
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, p.before, "", "  "); err == nil {
			oldLines = strings.Split(pretty.String(), "\n")
		}
	}
	newLines := strings.Split(string(after), "\n")
	oldStart := 1
	if len(oldLines) == 0 {
		oldStart = 0
	}
	fmt.Fprintf(out, "@@ -%d,%d +1,%d @@ %s %s %s\n", oldStart, len(oldLines), len(newLines), p.phase, p.action, p.risk)
	for _, line := range oldLines {
		fmt.Fprintln(out, "-"+line)
	}
	for _, line := range newLines {
		fmt.Fprintln(out, "+"+line)
	}
}

func loadStageData(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, run sqlcgen.DreamRun) (stageData, error) {
	data := stageData{tenant: run.TenantID, watermark: run.WatermarkTo.Time,
		byTurn: make(map[uuid.UUID]sqlcgen.ConversationTurn), noninteractive: make(map[string]bool)}
	var err error
	data.forgotten, err = forgottenSessions(ctx, tx, data.tenant)
	if err != nil {
		return data, err
	}
	turns, err := q.ListInteractiveTurnsForDream(ctx, sqlcgen.ListInteractiveTurnsForDreamParams{
		TenantID: data.tenant, CreatedAt: run.WatermarkFrom, CreatedAt_2: run.WatermarkTo,
	})
	if err != nil {
		return data, err
	}
	for _, turn := range turns {
		if interactive(turn, data.tenant, data.forgotten) {
			data.byTurn[turn.TurnID] = turn
			data.turns = append(data.turns, turn)
		}
	}
	episodes, err := q.ListInteractiveEpisodesForDream(ctx, sqlcgen.ListInteractiveEpisodesForDreamParams{
		TenantID: data.tenant, OccurredAt: run.WatermarkFrom, OccurredAt_2: run.WatermarkTo,
	})
	if err != nil {
		return data, err
	}
	// An episode can fall within the watermark even when its underlying
	// conversation happened earlier. Load that lineage for verification only.
	missing := make(map[uuid.UUID]bool)
	for _, ep := range episodes {
		for _, id := range ep.SourceTurnIds {
			if _, ok := data.byTurn[id]; !ok {
				missing[id] = true
			}
		}
	}
	if len(missing) > 0 {
		ids := make([]uuid.UUID, 0, len(missing))
		for id := range missing {
			ids = append(ids, id)
		}
		historical, err := q.GetTurnsByIDs(ctx, sqlcgen.GetTurnsByIDsParams{TenantID: data.tenant, Column2: ids})
		if err != nil {
			return data, err
		}
		for _, turn := range historical {
			if interactive(turn, data.tenant, data.forgotten) && turn.CreatedAt.Time.Before(data.watermark) {
				data.byTurn[turn.TurnID] = turn
			}
		}
	}
	// Episodes without explicit turn IDs still carry session lineage.
	rows, err := tx.Query(ctx, `SELECT DISTINCT session_id FROM conversation_turns
		WHERE tenant_id = $1 AND session_kind <> 'interactive'`, data.tenant)
	if err != nil {
		return data, err
	}
	sessions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return data, err
	}
	for _, session := range sessions {
		data.noninteractive[session] = true
	}
	for _, ep := range episodes {
		if data.forgotten[ep.SourceSessionID] || data.noninteractive[ep.SourceSessionID] {
			continue
		}
		if len(ep.SourceTurnIds) != 0 && !data.hasLineage(ep.SourceTurnIds, ep.SourceSessionID, ep.ScopeDomain) {
			continue
		}
		data.episodes = append(data.episodes, ep)
	}
	slices.SortFunc(data.episodes, func(a, b sqlcgen.MemoryEpisode) int {
		if order := a.OccurredAt.Time.Compare(b.OccurredAt.Time); order != 0 {
			return order
		}
		return slices.Compare(a.EpisodeID[:], b.EpisodeID[:])
	})
	slices.SortFunc(data.turns, func(a, b sqlcgen.ConversationTurn) int {
		if order := a.CreatedAt.Time.Compare(b.CreatedAt.Time); order != 0 {
			return order
		}
		return slices.Compare(a.TurnID[:], b.TurnID[:])
	})
	return data, nil
}

func (d stageData) hasLineage(ids []uuid.UUID, session, scope string) bool {
	for _, id := range ids {
		t, ok := d.byTurn[id]
		if !ok || t.SessionID != session || t.ScopeDomain != scope {
			return false
		}
	}
	return true
}

func forgottenSessions(ctx context.Context, tx pgx.Tx, tenant string) (map[string]bool, error) {
	rows, err := tx.Query(ctx, `SELECT session_id FROM forgotten_sessions WHERE tenant_id = $1`, tenant)
	if err != nil {
		return nil, err
	}
	sessions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	result := make(map[string]bool, len(sessions))
	for _, session := range sessions {
		result[session] = true
	}
	return result, nil
}

func (d stageData) forgetting(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, at time.Time) ([]proposal, error) {
	episodes, err := q.ListActiveEpisodesForForgetting(ctx, d.tenant)
	if err != nil {
		return nil, err
	}
	var proposals []proposal
	for _, ep := range episodes {
		if d.forgotten[ep.SourceSessionID] || d.noninteractive[ep.SourceSessionID] {
			continue
		}
		retention := episodeRetention(ep, at)
		target := lifecycleTarget(retention, ep.IsPinned)
		if target == "" || target == string(ep.LifecycleState) {
			continue
		}
		risk := "low_auto"
		if target == "archived" {
			risk = "high_review"
		}
		proposals = append(proposals, proposal{
			phase: "deep", action: "lifecycle_demote", risk: risk,
			target: rowKey{Table: episodesTable, ID: ep.EpisodeID},
			after:  episodeChange{TargetState: target, Retention: float32(retention)},
		})
	}
	if err := loadBeforeStates(ctx, tx, d.tenant, proposals); err != nil {
		return nil, err
	}
	return proposals, nil
}

func existingProposal(ctx context.Context, tx pgx.Tx, tenant, phase, action, risk string, key rowKey, change any, quotes []quoteRef) (proposal, error) {
	before, err := readRow(ctx, tx, tenant, key, false)
	return proposal{phase: phase, action: action, risk: risk, target: key, before: before, after: change, quotes: quotes}, err
}

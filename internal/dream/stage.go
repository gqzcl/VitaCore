package dream

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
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
	Scope    string      `json:"scope_domain"`
	Turns    []uuid.UUID `json:"turn_ids"`
	Quotes   []quoteRef  `json:"quote_refs"`
	Episodes []uuid.UUID `json:"episode_ids,omitempty"`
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

func (e *Engine) stage(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, run sqlcgen.DreamRun) error {
	data, err := loadStageData(ctx, tx, q, run)
	if err != nil {
		return err
	}
	light, err := data.light(ctx, tx)
	if err != nil {
		return fmt.Errorf("light phase: %w", err)
	}
	rem, dropped, err := e.rem(ctx, tx, q, data)
	if err != nil {
		return fmt.Errorf("REM phase: %w", err)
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

	var diff strings.Builder
	for _, p := range slices.Concat(light, rem, deep) {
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
		row, err := q.InsertDreamProposal(ctx, sqlcgen.InsertDreamProposalParams{
			DreamRunID: run.DreamRunID, OperationHash: fmt.Sprintf("%x", hash.Sum(nil)),
			Phase: p.phase, ActionType: p.action, RiskLevel: p.risk, TargetTable: p.target.Table,
			TargetID:    pgtype.UUID{Bytes: p.target.ID, Valid: p.target.ID != uuid.Nil},
			BeforeState: p.before, AfterState: after, EvidenceQuotes: quoteJSON, Decision: "pending",
		})
		if err != nil {
			return err
		}
		writeDiff(&diff, row.ProposalID, p, after)
	}
	diary := fmt.Sprintf("# DREAMS.md\n\n> **For human inspection only. NEVER inject this diary into LLM context.**\n\n"+
		"## Light\n\n%d proposals for duplicates and co-occurrences.\n\n"+
		"## REM\n\n%d grounded proposals passed the Deep gates. %d candidates were dropped.\n\n"+
		"## Deep\n\n%d lifecycle proposals. All staged proposals await human review.\n", len(light), len(rem), dropped, len(deep))
	return q.UpdateDreamRunStaged(ctx, sqlcgen.UpdateDreamRunStagedParams{
		TenantID: run.TenantID, DreamRunID: run.DreamRunID,
		NarrativeDiary: optionalText(diary), UnifiedDiffMd: pgtype.Text{String: diff.String(), Valid: true},
	})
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
			if interactive(turn, data.tenant, data.forgotten) && !turn.CreatedAt.Time.After(data.watermark) {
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
		p, err := existingProposal(ctx, tx, d.tenant, "deep", "lifecycle_demote", risk,
			rowKey{Table: episodesTable, ID: ep.EpisodeID}, episodeChange{TargetState: target, Retention: float32(retention)}, nil)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		proposals = append(proposals, p)
	}
	return proposals, nil
}

func existingProposal(ctx context.Context, tx pgx.Tx, tenant, phase, action, risk string, key rowKey, change any, quotes []quoteRef) (proposal, error) {
	before, err := readRow(ctx, tx, tenant, key, false)
	return proposal{phase: phase, action: action, risk: risk, target: key, before: before, after: change, quotes: quotes}, err
}

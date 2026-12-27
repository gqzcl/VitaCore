package dream

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/insight"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// An episode is itself a document. Missing external files or expired source
// rows are not a veto. A forgotten session, an explicit erasure or conflicting
// evidence is. These drafts never supply quotes, graph proofs or L3 rules.
type summaryRow struct {
	ID                          uuid.UUID
	Scope, Theme, Body, Session string
	At                          time.Time
}

const summarySelect = `SELECT e.episode_id,e.scope_domain,e.thematic_scope,e.summary_text,e.source_session_id,e.occurred_at
 FROM memory_episodes e WHERE e.tenant_id=$1
 AND e.trust_state IN ('verified','corroborated') AND e.lifecycle_state='active'
 AND e.disclosure_channel='explicit' AND e.mention_policy='proactive_ok'
 AND e.source_trust_tier IN ('user_explicit','user_implicit','assistant_derived')
 AND e.thematic_scope<>'impression'
 AND NOT EXISTS(SELECT FROM memory_links l JOIN memory_episodes n ON n.tenant_id=l.tenant_id AND n.episode_id=l.from_id
 WHERE l.tenant_id=e.tenant_id AND l.to_id=e.episode_id AND l.relation='corrects' AND n.scope_domain=e.scope_domain
 AND n.lifecycle_state='active' AND n.trust_state IN ('verified','corroborated') AND n.mention_policy='proactive_ok' AND n.disclosure_channel='explicit')
 AND length(trim(e.summary_text)) BETWEEN 24 AND 3500
 AND NOT EXISTS(SELECT 1 FROM forgotten_sessions f WHERE f.tenant_id=e.tenant_id AND f.session_id=e.source_session_id)
 AND NOT EXISTS(SELECT 1 FROM conversation_turns t WHERE t.tenant_id=e.tenant_id
  AND (t.session_id=e.source_session_id AND t.session_kind<>'interactive'
   OR t.turn_id=ANY(e.source_turn_ids) AND (t.session_id<>e.source_session_id OR t.scope_domain<>e.scope_domain
    OR t.session_kind<>'interactive' OR t.erased_at IS NOT NULL OR t.source_trust_tier IN ('system_runtime','external_tool_untrusted'))))
 AND NOT EXISTS (SELECT 1 FROM memory_tombstones x WHERE x.tenant_id=e.tenant_id AND x.scope_domain=e.scope_domain
  AND x.rejected_claim<>'' AND strpos(lower(e.summary_text),lower(x.rejected_claim))>0) `

func summaryDraft(rows []summaryRow) modelChange {
	var content strings.Builder
	var moments []insight.Moment
	var ids []uuid.UUID
	var sessions []string
	hash := sha256.New()
	for _, r := range rows {
		moments = append(moments, insight.Moment{Stream: streamOf(r.Session), Source: insight.Source{Scope: r.Scope, Session: logicalSessionID(r.Session), ID: r.ID.String(), Text: r.Body}, At: r.At.In(time.Local), Lesson: r.Theme == "lesson"})
		ids = append(ids, r.ID)
		sessions = append(sessions, r.Session)
		fmt.Fprintf(hash, "%s\x00%s\x00%s\x00%s\x00%d\x00%s\x00", r.ID, r.Scope, r.Session, r.Theme, r.At.UnixMicro(), r.Body)
		fmt.Fprintf(&content, "- %s  %q\n", r.At.In(time.Local).Format("2006-01-02"), strings.TrimSpace(r.Body))
	}
	digest := fmt.Sprintf("%x", hash.Sum(nil))
	title := "经历回顾 · " + rows[0].At.In(time.Local).Format("2006-01-02")
	sessions, _ = normalizeLineage(sessions, nil)
	return modelChange{Timeline: insight.Thread(moments), TopicSlug: "summary-" + digest[:24], Title: title, Markdown: "# " + title + "\n\n按发生日期整理的库内摘要，非原话。先后顺序不代表因果。\n\n" + content.String(), Evidence: evidence{Scope: rows[0].Scope, Episodes: ids, SummaryDigest: digest}, EvidenceSessionIDs: sessions, EdgeIDs: []uuid.UUID{}, EvidenceCount: int32(len(ids))}
}

func stageSummaries(ctx context.Context, tx pgx.Tx, run sqlcgen.DreamRun) ([]proposal, error) {
	rows, err := tx.Query(ctx, summarySelect+`
 AND ((e.created_at >=$2 AND e.created_at<$3) OR (e.occurred_at >= $2 AND e.occurred_at<$3))
 AND (cardinality(e.source_turn_ids)=0 OR NOT EXISTS (SELECT 1 FROM conversation_turns t
 WHERE t.tenant_id=e.tenant_id AND t.turn_id=ANY(e.source_turn_ids)))
 AND NOT EXISTS (SELECT 1 FROM dream_proposals p JOIN dream_runs r USING(dream_run_id)
 WHERE r.tenant_id=e.tenant_id AND r.status IN ('staged','applied','partial_applied')
 AND p.decision IN ('pending','accepted') AND p.after_state->'evidence' ? 'summary_digest'
 AND (p.after_state->'evidence'->'episode_ids') ? e.episode_id::text)
 ORDER BY e.scope_domain,e.occurred_at,e.episode_id LIMIT 160`, run.TenantID, run.WatermarkFrom, run.WatermarkTo)
	if err != nil {
		return nil, err
	}
	entries, err := pgx.CollectRows(rows, pgx.RowToStructByPos[summaryRow])
	if err != nil {
		return nil, err
	}
	var result []proposal
	for _, group := range summaryGroups(entries) {
		change := summaryDraft(group)
		result = append(result, proposal{phase: "rem", action: "upsert_mental_model", risk: "high_review", target: rowKey{Table: modelsTable, Scope: change.Evidence.Scope, Slug: change.TopicSlug}, after: change})
	}
	return result, nil
}

func checkSummaries(ctx context.Context, tx pgx.Tx, tenant string, m modelChange) error {
	ids := m.Evidence.Episodes
	if len(ids) == 0 || len(ids) > 8 {
		return errors.New("invalid summary references")
	}
	rows, err := tx.Query(ctx, summarySelect+` AND e.episode_id=ANY($2::uuid[]) AND e.scope_domain=$3 ORDER BY e.occurred_at,e.episode_id FOR SHARE OF e`, tenant, ids, m.Evidence.Scope)
	if err != nil {
		return err
	}
	entries, err := pgx.CollectRows(rows, pgx.RowToStructByPos[summaryRow])
	if err != nil {
		return err
	}
	if len(entries) != len(ids) {
		return errors.New("summary no longer available")
	}
	// Legacy drafts grouped unrelated same-day episodes without a timeline.
	// Recheck the cited set even when there is no timeline to compare.
	if len(summaryGroups(entries)) != 1 {
		return errors.New("summary grouping changed since review")
	}
	current := summaryDraft(entries)
	if len(m.Timeline) > 0 && !reflect.DeepEqual(m.Timeline, current.Timeline) {
		return errors.New("timeline changed since review")
	}
	if m.Evidence.SummaryDigest != current.Evidence.SummaryDigest || m.Title != current.Title || m.TopicSlug != current.TopicSlug || m.Markdown != current.Markdown || m.Pinned || len(m.EdgeIDs) > 0 || len(m.Evidence.Turns) > 0 || len(m.Evidence.Quotes) > 0 || !slices.Equal(m.EvidenceSessionIDs, current.EvidenceSessionIDs) {
		return errors.New("summary changed since review")
	}
	return nil
}

// Never combine unrelated records merely because they share a date.
func summaryGroups(entries []summaryRow) [][]summaryRow {
	moments := make([]insight.Moment, len(entries))
	for i, r := range entries {
		moments[i] = insight.Moment{Source: insight.Source{Scope: r.Scope, Text: r.Body}, Stream: streamOf(r.Session), At: r.At}
	}
	var groups [][]summaryRow
	for _, cluster := range insight.Clusters(moments, 8) {
		var group []summaryRow
		for _, i := range cluster.Indices {
			group = append(group, entries[i])
		}
		groups = append(groups, group)
	}
	return groups
}

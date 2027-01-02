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
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

type TaskClaim struct {
	ScopeDomain string     `json:"scope_domain,omitempty"`
	Status      string     `json:"status"`
	TaskID      string     `json:"task_id"`
	LeaseID     string     `json:"lease_id"`
	Until       time.Time  `json:"lease_until"`
	Items       []TaskItem `json:"items"`
}
type TaskItem struct {
	Ref  string `json:"ref"`
	Text string `json:"text"`
	Date string `json:"date"`
}
type TaskResult struct {
	TaskID  string   `json:"task_id"`
	LeaseID string   `json:"lease_id"`
	Title   string   `json:"title"`
	Points  []string `json:"points"`
	Quotes  []string `json:"quotes" jsonschema:"In order: item ref (whole text) or exact excerpt, 6-300 chars."`
}
type TaskReceipt struct {
	RunID  string `json:"dream_run_id"`
	Status string `json:"status"`
}

var errTask = errors.New("dream task unavailable, expired or already leased")
var errSource = errors.New("dream task sources changed or excluded")

// Use the same selection policy for daily discovery, claim and submission.
func taskTags(personal bool) []string {
	tags := core.ResolveEffectiveScopes(nil)
	if !personal {
		tags = slices.DeleteFunc(tags, func(tag string) bool { return tag == "personal_life" })
	}
	return tags
}

// The label comes from the original evidence, never the caller.
func taskSources(ctx context.Context, tx pgx.Tx, tenant string, ids []uuid.UUID, personal bool) (dailyScopeInput, []TaskItem, []byte, error) {
	sc := dailyScopeInput{byRef: map[string]dailyInputItem{}}
	var items []TaskItem
	if len(ids) < 1 || len(ids) > 5 {
		return sc, nil, nil, errSource
	}
	seen := map[uuid.UUID]bool{}
	for i, id := range ids {
		var x dailyInputItem
		var scope, channel string
		err := tx.QueryRow(ctx, `SELECT session_id,clean_content,created_at,scope_domain,channel FROM conversation_turns t
 WHERE tenant_id=$1 AND turn_id=$2 AND erased_at IS NULL AND scope_domain=ANY($3::text[])
 AND role='user' AND session_kind='interactive' AND source_trust_tier IN ('user_explicit','user_implicit','assistant_derived')
 AND NOT EXISTS(SELECT FROM forgotten_sessions f WHERE f.tenant_id=$1 AND f.session_id=t.session_id)
 AND NOT EXISTS(SELECT FROM conversation_turns n WHERE n.tenant_id=$1 AND n.session_id=t.session_id AND n.session_kind<>'interactive')
 FOR SHARE OF t`, tenant, id, taskTags(personal)).Scan(&x.SessionID, &x.Text, &x.at, &scope, &channel)
		stream, mask := memory.QQStream(x.SessionID)
		if err != nil || seen[id] || (i > 0 && (scope != sc.Scope || stream != sc.stream)) {
			return sc, nil, nil, errSource
		}
		if strings.HasPrefix(x.SessionID, "qq:") || strings.HasPrefix(channel, "qq_") {
			if stream == "" || scope != "personal_life" || channel != "qq_"+strings.Split(x.SessionID, ":")[2] {
				return sc, nil, nil, errSource
			}
			var enabled bool
			err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM mask_spaces s
 JOIN runtime_settings cfg ON cfg.tenant_id=s.tenant_id AND cfg.setting_key='masks.v1'
 WHERE s.tenant_id=$1 AND s.mask_id=$2 AND s.space=$3
 AND (cfg.setting_value::jsonb->'masks') @> jsonb_build_array(jsonb_build_object('id',s.mask_id,'enabled',true,'dream',true)))`, tenant, mask, strings.SplitN(stream, ":", 4)[3]).Scan(&enabled)
			if err != nil {
				return sc, nil, nil, err
			}
			if !enabled {
				return sc, nil, nil, errSource
			}
		}
		sc.Scope, sc.stream, sc.Mask = scope, stream, mask
		seen[id] = true
		x.Text = sanitizeDreamText(x.Text)
		if len(x.Text) == 0 || utf8.RuneCountInString(x.Text) > maxTurnRunes {
			return sc, nil, nil, errSource
		}
		if blocked, err := tombstonedTexts(ctx, tx, tenant, sc.Scope, []string{x.Text}); err != nil || blocked {
			return sc, nil, nil, errSource
		}
		x.ID = id
		x.TurnIDs = []uuid.UUID{id}
		x.Ref = fmt.Sprintf("T%d", i+1)
		x.Role = "user"
		x.Kind = "turn"
		x.OccurredAt = x.at.UTC().Format(time.RFC3339Nano)
		sc.Items = append(sc.Items, x)
		sc.byRef[x.Ref] = x
		items = append(items, TaskItem{x.Ref, x.Text, x.OccurredAt})
	}
	// Keep digests of existing work leases compatible.
	if sc.Scope != "work" {
		return sc, items, digest([]any{sc.Scope, sc.stream, ids, items}), nil
	}
	return sc, items, digest([]any{ids, items}), nil
}

func digest(v any) []byte {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return sum[:]
}

func (e *Engine) Delegate(ctx context.Context, tenant string, ids []uuid.UUID) (string, error) {
	if e.nightlyOnly {
		return "", errors.New("nightly review enabled; delegation disabled")
	}
	tenant = tenantOrDefault(tenant, e.tenantID)
	var id string
	err := store.WithTx(ctx, e.pool, func(tx pgx.Tx, _ *sqlcgen.Queries) error {
		_, _, hash, err := taskSources(ctx, tx, tenant, ids, e.personalTasks)
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO dream_tasks(tenant_id,turn_ids,source_digest) VALUES($1,$2,$3) RETURNING task_id::text`, tenant, ids, hash).Scan(&id)
	})
	return id, err
}

func (e *Engine) ClaimTask(ctx context.Context, tenant, id string) (TaskClaim, error) {
	if e.nightlyOnly {
		return TaskClaim{Status: "idle", Items: []TaskItem{}}, nil
	}
	personal := e.personalTasks
	var out TaskClaim
	err := store.WithTx(ctx, e.pool, func(tx pgx.Tx, _ *sqlcgen.Queries) error {
		if id == "daily" {
			if !e.dailyTasks {
				return errors.New("daily REM disabled")
			}
			var err error
			id, err = dailyTask(ctx, tx, tenant, personal)
			if err != nil {
				return err
			}
			if id == "" {
				out.Status = "idle"
				out.Items = []TaskItem{}
				return nil
			}
		}
		out.Status = "claimed"
		var ids []uuid.UUID
		var hash []byte
		err := tx.QueryRow(ctx, `UPDATE dream_tasks SET lease_id=gen_random_uuid(),lease_until=least(expires_at,now()+interval '15 minutes')
 WHERE tenant_id=$1 AND task_id=$2 AND submitted_at IS NULL AND expires_at>now() AND (lease_until IS NULL OR lease_until<=now())
 RETURNING task_id::text,lease_id::text,lease_until,turn_ids,source_digest`, tenant, id).Scan(&out.TaskID, &out.LeaseID, &out.Until, &ids, &hash)
		if err != nil {
			return errTask
		}
		sc, items, h, err := taskSources(ctx, tx, tenant, ids, personal)
		if err != nil || !bytes.Equal(hash, h) {
			return errSource
		}
		out.ScopeDomain = sc.Scope
		out.Items = items
		return nil
	})
	if err != nil {
		return TaskClaim{}, err
	}
	return out, nil
}

func taskDraft(sc dailyScopeInput, in TaskResult) (resolvedModelDraft, error) {
	var zero resolvedModelDraft
	if len(in.Quotes) != len(sc.Items) || len(in.Points) < 1 || len(in.Points) > 5 || utf8.RuneCountInString(in.Title) > 60 {
		return zero, errors.New("require title <=60 chars, 1-5 points and one quote per item")
	}
	for _, v := range append([]string{in.Title}, in.Points...) {
		if strings.TrimSpace(v) == "" || utf8.RuneCountInString(v) > 400 || strings.ContainsAny(v, "\r\n") {
			return zero, errors.New("use short plain text lines")
		}
	}
	d := synthesizedModelDraft{TopicSlug: "delegated-" + in.TaskID, Title: in.Title, Points: in.Points}
	for i, q := range in.Quotes {
		x := sc.Items[i]
		// Resolve only this position's ref, after reloading and verifying the
		// leased sources. Keep the original request intact for idempotent retries.
		if q == x.Ref {
			q = x.Text
		}
		n := utf8.RuneCountInString(q)
		if n < 6 || n > 300 || sanitizeDreamText(q) != q || !strings.Contains(x.Text, q) {
			return zero, fmt.Errorf("copy 6-300 exact characters from %s", x.Ref)
		}
		d.SourceRefs = append(d.SourceRefs, x.Ref)
		d.EvidenceQuotes = append(d.EvidenceQuotes, q)
	}
	raw, _ := json.Marshal(map[string]any{"models": []synthesizedModelDraft{d}})
	ds, _, err := resolveModels(sc, string(raw))
	if err != nil || len(ds) != 1 || len(ds[0].Quotes) != len(sc.Items) {
		return zero, errors.New("draft failed REM evidence checks")
	}
	for i, q := range ds[0].Quotes {
		if q.TurnID != sc.Items[i].ID {
			return zero, errors.New("choose distinct quotes for each source")
		}
	}
	return ds[0], nil
}

func (e *Engine) SubmitTask(ctx context.Context, tenant string, in TaskResult) (TaskReceipt, error) {
	if e.nightlyOnly {
		return TaskReceipt{}, errors.New("nightly review enabled; delegation disabled")
	}
	personal := e.personalTasks
	var out TaskReceipt
	err := store.WithTx(ctx, e.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		var ids []uuid.UUID
		var hash, previous []byte
		var active bool
		err := tx.QueryRow(ctx, `SELECT turn_ids,source_digest,result_digest,lease_until>now() AND expires_at>now(),coalesce(dream_run_id::text,'') FROM dream_tasks
 WHERE tenant_id=$1 AND task_id=$2 AND lease_id=$3 FOR UPDATE`, tenant, in.TaskID, in.LeaseID).Scan(&ids, &hash, &previous, &active, &out.RunID)
		if err != nil {
			return errTask
		}
		result := digest(in)
		if previous != nil {
			if !bytes.Equal(previous, result) || out.RunID == "" {
				return errTask
			}
			return tx.QueryRow(ctx, `SELECT status FROM dream_runs WHERE tenant_id=$1 AND dream_run_id=$2`, tenant, out.RunID).Scan(&out.Status)
		}
		if !active {
			return errTask
		}
		sc, _, h, err := taskSources(ctx, tx, tenant, ids, personal)
		if err != nil || !bytes.Equal(hash, h) {
			return errSource
		}
		from, to := sc.Items[0].at, sc.Items[0].at
		for _, x := range sc.Items {
			if x.at.Before(from) {
				from = x.at
			}
			if x.at.After(to) {
				to = x.at
			}
		}
		to = to.Add(time.Microsecond)
		sc.DateLabel = e.now().In(time.Local).Format("2006-01-02")
		draft, err := taskDraft(sc, in)
		if err != nil {
			return err
		}
		data := stageData{tenant: tenant, watermark: to}
		pre := preSynthesizedModels{Enabled: true, ByScope: map[string][]resolvedModelDraft{sc.Scope: {draft}}}
		ps, _, err := stageSynthesizedModels(ctx, tx, data, pre, nil)
		if err != nil {
			return err
		}
		if len(ps) != 1 {
			return errors.New("proposal excluded by REM checks")
		}
		run, err := q.CreateDreamRun(ctx, sqlcgen.CreateDreamRunParams{TenantID: tenant, WatermarkFrom: timestamp(from), WatermarkTo: timestamp(to)})
		if err != nil {
			return err
		}
		if err = persistProposals(ctx, q, run, data, ps, summarizeDiary(nil, ps, nil, 0)); err != nil {
			return err
		}
		out = TaskReceipt{run.DreamRunID.String(), "staged"}
		_, err = tx.Exec(ctx, `UPDATE dream_tasks SET submitted_at=now(),result_digest=$2,dream_run_id=$3 WHERE task_id=$1`, in.TaskID, result, run.DreamRunID)
		return err
	})
	if err != nil {
		return TaskReceipt{}, err
	}
	return out, nil
}

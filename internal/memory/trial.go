package memory

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// Compose new routines only from published, bounded cues and methods.
var occasions = map[string]string{"resume": "接续旧话题时", "decision": "准备给出建议时", "finish": "事情告一段落时", "correction": "收到纠正时"}
var approaches = map[string]string{"check_context": "核对上次的结论和这次的条件是否一致。", "verify_result": "分清已尝试的步骤与实际验证的结果。", "seek_exception": "找一条可能改变判断的反例。", "review_impression": "看一眼对对方的印象是否还贴切，以当下表达为准。", "find_thread": "找出上次未完成的事，确认现在是否还值得接着做。"}

type TrialInput struct {
	Operation string `json:"operation" jsonschema:"start, observe, adjust, keep or drop"`
	Scope     string `json:"scope_domain"`
	ID        string `json:"trial_id,omitempty"`
	Revision  int    `json:"expected_revision" jsonschema:"0 for start, otherwise revision from memory_briefing"`
	Occasion  string `json:"occasion,omitempty" jsonschema:"start/adjust: resume, decision, finish or correction"`
	Method    string `json:"method,omitempty" jsonschema:"start/adjust: check_context, verify_result, seek_exception, review_impression or find_thread"`
	Days      int    `json:"days,omitempty" jsonschema:"start/adjust: 1 to 30 days"`
	Result    string `json:"result,omitempty" jsonschema:"observe: helpful, mixed or unhelpful"`
	Evidence  string `json:"evidence_id,omitempty" jsonschema:"observe: ID of an explicit proactive memory recording the actual outcome during this round"`
}

func (in TrialInput) Validate() error {
	if !slices.Contains([]string{"general", "work", "project", "knowledge", "personal_life"}, in.Scope) {
		return errors.New("scope_domain required")
	}
	if in.Operation == "start" {
		if in.ID != "" || in.Revision != 0 {
			return errors.New("start requires revision zero and no trial_id")
		}
	} else if _, err := uuid.Parse(in.ID); err != nil || in.Revision < 1 {
		return errors.New("trial_id and current revision required")
	}
	if in.Operation != "observe" && (in.Result != "" || in.Evidence != "") {
		return errors.New("feedback only applies to observe")
	}
	if in.Operation == "start" || in.Operation == "adjust" {
		if occasions[in.Occasion] == "" || approaches[in.Method] == "" || in.Days < 1 || in.Days > 30 {
			return errors.New("choose a listed occasion and method with 1 to 30 days")
		}
		return nil
	}
	if in.Days != 0 || in.Occasion != "" || in.Method != "" {
		return errors.New("only start/adjust can choose a routine")
	}
	switch in.Operation {
	case "observe":
		if _, err := uuid.Parse(in.Evidence); err != nil || !slices.Contains([]string{"helpful", "mixed", "unhelpful"}, in.Result) {
			return errors.New("observe requires result and evidence_id")
		}
	case "keep", "drop":
	default:
		return errors.New("unknown trial operation")
	}
	return nil
}

func readTrials(ctx context.Context, q sqlcgen.DBTX, tenant string, scopes []string, id string) ([]core.Trial, error) {
	rows, err := q.Query(ctx, `SELECT t.trial_id::text,t.scope_domain,t.revision,t.round_no,
 CASE WHEN t.status='trying' AND t.ends_at<=now() THEN 'review' ELSE t.status END,
 t.occasion,t.method,t.ends_at,
 count(*) FILTER(WHERE f.result='helpful'), count(*) FILTER(WHERE f.result='mixed'),count(*) FILTER(WHERE f.result='unhelpful'),
 (array_agg(f.episode_id::text ORDER BY f.episode_id DESC) FILTER(WHERE f.episode_id IS NOT NULL))[1:4]
 FROM practice_trials t LEFT JOIN (practice_feedback f JOIN memory_episodes e ON e.episode_id=f.episode_id
 AND e.trust_state IN ('verified','corroborated') AND e.lifecycle_state='active' AND e.disclosure_channel='explicit' AND e.mention_policy='proactive_ok'
 AND sha256(convert_to(e.summary_text,'UTF8'))=f.content_hash
 AND NOT EXISTS(SELECT FROM memory_links l JOIN memory_episodes newer ON newer.episode_id=l.from_id AND newer.tenant_id=e.tenant_id AND newer.scope_domain=e.scope_domain
 WHERE l.tenant_id=e.tenant_id AND l.to_id=e.episode_id AND l.relation='corrects' AND newer.lifecycle_state='active' AND newer.trust_state IN ('verified','corroborated') AND newer.disclosure_channel='explicit' AND newer.mention_policy='proactive_ok'))
 ON t.trial_id=f.trial_id AND t.round_no=f.round_no AND t.scope_domain=e.scope_domain AND t.tenant_id=e.tenant_id
 WHERE t.tenant_id=$1 AND t.scope_domain=ANY($2::text[]) AND CASE WHEN $3='' THEN t.status<>'dropped' ELSE t.trial_id=nullif($3,'')::uuid END
 GROUP BY t.trial_id ORDER BY t.updated_at DESC,t.trial_id`, tenant, scopes, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.Trial
	for rows.Next() {
		var t core.Trial
		if err := rows.Scan(&t.ID, &t.Scope, &t.Revision, &t.Round, &t.Status, &t.Occasion, &t.Method, &t.Ends, &t.Helpful, &t.Mixed, &t.Unhelpful, &t.Evidence); err != nil {
			return nil, err
		}
		t.Ends = t.Ends.Local()
		if t.Status == "kept" && t.Helpful == 0 {
			t.Status = "review"
		}
		if t.Status == "trying" || t.Status == "kept" {
			t.Prompt = occasions[t.Occasion] + "，" + approaches[t.Method]
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Service) Trial(ctx context.Context, scopes []string, in TrialInput) (core.Trial, error) {
	var out core.Trial
	if err := in.Validate(); err != nil {
		return out, err
	}
	if !slices.Contains(scopes, in.Scope) || s.pool == nil {
		return out, errors.New("trial scope unavailable")
	}
	tenant := s.tenant("")
	scope := []string{in.Scope}
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, _ *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
			return err
		}
		if in.Operation == "start" {
			var count int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM practice_trials WHERE tenant_id=$1 AND scope_domain=$2 AND status<>'dropped'`, tenant, in.Scope).Scan(&count); err != nil {
				return err
			}
			if count >= 2 {
				return errors.New("review existing routines first, two per scope")
			}
			if err := tx.QueryRow(ctx, `INSERT INTO practice_trials(tenant_id,scope_domain,occasion,method,status,ends_at) VALUES($1,$2,$3,$4,'trying',now()+$5::int*interval '24 hours') RETURNING trial_id::text`, tenant, in.Scope, in.Occasion, in.Method, in.Days).Scan(&in.ID); err != nil {
				return err
			}
		} else {
			current, err := readTrials(ctx, tx, tenant, scope, in.ID)
			if err != nil {
				return err
			}
			if len(current) != 1 || current[0].Revision != in.Revision || current[0].Status == "dropped" {
				return errors.New("trial unavailable or changed, reread memory_briefing")
			}
			t := current[0]
			switch in.Operation {
			case "observe":
				if t.Status != "trying" {
					return errors.New("trial is not running")
				}
				tag, err := tx.Exec(ctx, `INSERT INTO practice_feedback(trial_id,round_no,episode_id,result,content_hash)
 SELECT t.trial_id,t.round_no,e.episode_id,$3,sha256(convert_to(e.summary_text,'UTF8')) FROM practice_trials t JOIN memory_episodes e USING(tenant_id,scope_domain)
 WHERE t.trial_id=$1 AND e.episode_id=$2 AND e.occurred_at BETWEEN t.started_at AND now() AND e.created_at>=t.started_at
 AND e.lifecycle_state='active' AND e.trust_state IN ('verified','corroborated') AND e.disclosure_channel='explicit' AND e.mention_policy='proactive_ok' AND e.thematic_scope IN ('memory','lesson') ON CONFLICT DO NOTHING`, in.ID, in.Evidence, in.Result)
				if err != nil {
					return err
				}
				if tag.RowsAffected() != 1 {
					return errors.New("need a new, visible same-scope outcome from this trial")
				}
			case "adjust":
				_, err = tx.Exec(ctx, `UPDATE practice_trials SET occasion=$2,method=$3,status='trying',round_no=round_no+1,started_at=now(),ends_at=now()+$4::int*interval '24 hours' WHERE trial_id=$1`, in.ID, in.Occasion, in.Method, in.Days)
			case "keep", "drop":
				if in.Operation == "keep" && (t.Status != "review" || t.Helpful == 0) {
					return errors.New("keep requires completed trial and visible helpful evidence")
				}
				status := "dropped"
				if in.Operation == "keep" {
					status = "kept"
				}
				_, err = tx.Exec(ctx, `UPDATE practice_trials SET status=$2 WHERE trial_id=$1`, in.ID, status)
			}
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE practice_trials SET revision=revision+1,updated_at=now() WHERE trial_id=$1`, in.ID); err != nil {
				return err
			}
		}
		list, err := readTrials(ctx, tx, tenant, scope, in.ID)
		if err != nil {
			return err
		}
		if len(list) != 1 {
			return errors.New("trial readback failed")
		}
		out = list[0]
		return nil
	})
	return out, err
}

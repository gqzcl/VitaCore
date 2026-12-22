package memory

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

type AdminModel struct {
	core.MentalModelPage
	Origin     string          `json:"origin"`
	DreamRunID string          `json:"dream_run_id,omitempty"`
	Masks      []string        `json:"masks"`
	History    json.RawMessage `json:"history"`
}

type ModelEdit struct {
	ID      uuid.UUID `json:"model_page_id"`
	Version int32     `json:"expected_version"`
	Pinned  *bool     `json:"is_pinned_briefing"`
	Title   *string   `json:"title"`
	Content *string   `json:"markdown_content"`
}

// Resolve provenance only through live, tenant- and scope-filtered pages. An
// optional run selects pages touched by that run, even after a later edit.
func (s *Service) AdminModels(ctx context.Context, tenant string, scopes []string, run *uuid.UUID) ([]AdminModel, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.model_page_id::text,m.scope_domain,m.topic_slug,m.title,m.markdown_content,
 m.evidence_count,m.version_no,m.is_pinned_briefing,m.updated_at,m.evidence_session_ids,
 coalesce(cur.origin,'prior'),coalesce(cur.dream_run_id::text,''),
 coalesce((SELECT jsonb_agg(jsonb_build_object('version_no',v.version_no,'title',v.title,
 'markdown_content',v.markdown_content,'is_pinned_briefing',v.is_pinned_briefing,
 'updated_at',v.updated_at,'origin',v.origin,'dream_run_id',v.dream_run_id) ORDER BY v.version_no DESC)
 FROM mental_model_versions v WHERE v.model_page_id=m.model_page_id AND v.version_no<m.version_no),'[]'::jsonb)
 FROM mental_models m LEFT JOIN mental_model_versions cur USING(model_page_id,version_no)
 WHERE m.tenant_id=$1 AND m.scope_domain=ANY($2::text[])
 AND ($3::uuid IS NULL OR EXISTS(SELECT 1 FROM mental_model_versions v
 WHERE v.model_page_id=m.model_page_id AND v.dream_run_id=$3))
 ORDER BY m.updated_at DESC,m.model_page_id DESC`, s.tenant(tenant), scopes, run)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (AdminModel, error) {
		var m AdminModel
		var sessions []string
		err := row.Scan(&m.ModelPageID, &m.ScopeDomain, &m.TopicSlug, &m.Title, &m.MarkdownContent, &m.EvidenceCount, &m.VersionNo, &m.Pinned, &m.UpdatedAt, &sessions, &m.Origin, &m.DreamRunID, &m.History)
		m.Masks = SourceMasks(sessions)
		return m, err
	})
}

func SourceMasks(sessions []string) []string {
	masks := []string{}
	for _, sid := range sessions {
		if parts := qqOrigin.FindStringSubmatch(sid); parts != nil && !slices.Contains(masks, parts[1]) {
			masks = append(masks, parts[1])
		}
	}
	slices.Sort(masks)
	return masks
}

func (s *Service) EditAdminModel(ctx context.Context, tenant string, scopes []string, edit ModelEdit) error {
	if edit.ID == uuid.Nil || edit.Version < 1 || (edit.Pinned == nil && edit.Title == nil && edit.Content == nil) {
		return errors.New("请指定页面、版本与修改内容")
	}
	tenant = s.tenant(tenant)
	return store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
			return err
		}
		var scope, title, body string
		var version int32
		var pinned bool
		err := tx.QueryRow(ctx, `SELECT scope_domain,title,markdown_content,is_pinned_briefing,version_no FROM mental_models
    WHERE tenant_id=$1 AND model_page_id=$2 AND scope_domain=ANY($3::text[]) FOR UPDATE`, tenant, edit.ID, scopes).Scan(&scope, &title, &body, &pinned, &version)
		if err != nil {
			return err
		}
		if version != edit.Version {
			return ErrMemoryChanged
		}
		oldTitle, oldBody, oldPin := title, body, pinned
		if edit.Pinned != nil {
			pinned = *edit.Pinned
		}
		if edit.Title != nil {
			title, _ = s.Defense.clean(strings.TrimSpace(*edit.Title))
			if strings.TrimSpace(title) == "" || strings.ContainsAny(title, "\r\n") || utf8.RuneCountInString(title) > 200 {
				return errors.New("标题需为 1 到 200 字的单行文本")
			}
		}
		if edit.Content != nil {
			body, _ = s.Defense.clean(*edit.Content)
			if strings.TrimSpace(body) == "" || utf8.RuneCountInString(body) > 64000 {
				return errors.New("正文需为 1 到 64000 字")
			}
		}
		if title != oldTitle && strings.HasPrefix(body, "# "+oldTitle+"\n") {
			body = "# " + title + strings.TrimPrefix(body, "# "+oldTitle)
		}
		if title == oldTitle && body == oldBody && pinned == oldPin {
			return nil
		}
		if title != oldTitle || body != oldBody || pinned {
			for _, text := range []string{title, body} {
				blocked, _, err := checkTombstone(ctx, tx, q, tenant, scope, text, "", nil)
				if err != nil {
					return err
				}
				if blocked {
					return ErrMemoryBlocked
				}
			}
		}
		if err := store.SaveModelVersion(ctx, tx, tenant, edit.ID, "prior", nil); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE mental_models SET title=$3,markdown_content=$4,is_pinned_briefing=$5,
   version_no=version_no+1,updated_at=now() WHERE tenant_id=$1 AND model_page_id=$2`, tenant, edit.ID, title, body, pinned); err != nil {
			return err
		}
		return store.SaveModelVersion(ctx, tx, tenant, edit.ID, "admin", nil)
	})
}

// QQStream drops the event digest. Only use the stream key internally.
func QQStream(session string) (stream, mask string) {
	if parts := qqOrigin.FindStringSubmatch(session); parts != nil {
		return session[:strings.LastIndexByte(session, ':')], parts[1]
	}
	return "", ""
}

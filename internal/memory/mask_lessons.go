package memory

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const MaskLessonSource = ` FROM mask_lessons l
 JOIN mask_spaces s ON s.space=l.space
 JOIN dream_runs d ON d.dream_run_id=l.dream_run_id AND d.tenant_id=s.tenant_id
 JOIN mask_autobiography_sources n ON n.source_space=l.space AND n.id=l.node_id AND n.source_hash=l.source_hash
 WHERE s.tenant_id=$1 AND d.status IN ('applied','partial_applied') `

type MaskLesson struct {
	ID      string `json:"id"`
	MaskID  string `json:"mask_id"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
	Status  string `json:"status"`
	Lesson  string `json:"lesson"`
}

var (
	ErrLessonChanged = errors.New("候选已变化或仍是原文")
	ErrLessonInvalid = errors.New("无效审核")
	ErrLessonUnsafe  = errors.New("请提炼 10–500 字不含隐私和凭证的经验")
)

func ListMaskLessons(ctx context.Context, pool *pgxpool.Pool, tenant string, pendingOnly bool) ([]MaskLesson, error) {
	if pool == nil {
		return nil, errors.New("mask lessons unavailable")
	}
	rows, err := pool.Query(ctx, `SELECT l.id::text,s.mask_id,n.kind,n.summary,l.status,l.lesson`+MaskLessonSource+
		" AND (l.status='pending' OR (NOT $2::boolean AND l.status='approved')) ORDER BY (l.status='pending') DESC,l.id DESC LIMIT 100", tenant, pendingOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []MaskLesson{}
	for rows.Next() {
		var item MaskLesson
		if err := rows.Scan(&item.ID, &item.MaskID, &item.Kind, &item.Summary, &item.Status, &item.Lesson); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (input MaskLesson) ValidateReview() error {
	if uuid.Validate(input.ID) != nil || (input.Status != "approved" && input.Status != "rejected") {
		return ErrLessonInvalid
	}
	if input.Status == "approved" {
		lesson := strings.TrimSpace(input.Lesson)
		clean, count := (Defense{}).CleanText(lesson)
		if count > 0 || clean != lesson || utf8.RuneCountInString(clean) < 10 || utf8.RuneCountInString(clean) > 500 {
			return ErrLessonUnsafe
		}
	}
	return nil
}

func ReviewMaskLesson(ctx context.Context, pool *pgxpool.Pool, tenant string, input MaskLesson, allowWithdrawal bool) error {
	if err := input.ValidateReview(); err != nil {
		return err
	}
	if pool == nil {
		return errors.New("mask lessons unavailable")
	}
	input.Lesson = strings.TrimSpace(input.Lesson)
	if input.Status == "rejected" {
		input.Lesson = ""
	}
	result, err := pool.Exec(ctx, `UPDATE mask_lessons SET status=$3,lesson=$4
        WHERE id=$2 AND (status='pending' OR ($5::boolean AND status='approved' AND $3='rejected'))
        AND id IN (SELECT l.id`+MaskLessonSource+` AND l.id=$2 AND ($3='rejected' OR btrim(n.summary)<>$4))`,
		tenant, input.ID, input.Status, input.Lesson, allowWithdrawal)

	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrLessonChanged
	}
	return nil
}

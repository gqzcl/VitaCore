package memory

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// An administrator selects a single mention in the rendered event. Remap
// that span to the stored template without touching other mentions or quotes.
type EventMention struct {
	EventID  string `json:"event_id"`
	Expected string `json:"expected"`
	Start    int    `json:"start"`
	End      int    `json:"end"`
	Person   string `json:"person"`
}

var ErrMention = errors.New("请选择同范围内的一处人物称呼，不可覆盖引语或其他内容")

func (p Participants) bindEvent(raw, scope string, m EventMention) (string, error) {
	token := ""
	switch m.Person {
	case "owner":
		token = "{{owner}}"
	case "agent":
		token = "{{agent}}"
	default:
		for _, v := range p.People {
			if v.ID == m.Person && v.Scope == scope {
				token = v.token()
				break
			}
		}
	}
	shown := []rune(p.render(raw, scope))
	if string(shown) != m.Expected {
		return "", ErrMemoryChanged
	}
	if token == "" || m.Start < 0 || m.End > len(shown) || m.Start >= m.End || m.End-m.Start > 66 {
		return "", ErrMention
	}
	selected := string(shown[m.Start:m.End])
	if strings.ContainsAny(selected, "，。！；：、？\n\r{}") {
		return "", ErrMention
	}
	// Existing templates may contain repeated people. Count rendered runes,
	// rejecting any selection that cuts through a variable or quote.
	template := p.encode(raw)
	var start, end = -1, -1
	var quote rune
	for i, n := 0, 0; i < len(template); {
		r, size := utf8.DecodeRuneInString(template[i:])
		length := 1
		if strings.HasPrefix(template[i:], "{{") {
			j := strings.Index(template[i:], "}}")
			if j < 0 {
				return "", ErrMention
			}
			size = j + 2
			length = utf8.RuneCountInString(p.render(template[i:i+size], scope))
		}
		if n == m.Start {
			start = i
		}
		if quote != 0 {
			if n >= m.Start && n < m.End {
				return "", ErrMention
			}
			if quote == r {
				quote = 0
			}
		} else if close := quoteEnd(r); close != 0 {
			if n >= m.Start && n < m.End {
				return "", ErrMention
			}
			quote = close
		}
		i += size
		n += length
		if n == m.End {
			end = i
			break
		}
	}
	if start < 0 || end <= start {
		return "", ErrMention
	}
	old := template[start:end]
	if strings.Contains(old, "{{") && !(old == "{{owner}}" || old == "{{agent}}" || personToken.FindString(old) == old) {
		return "", ErrMention
	}
	return template[:start] + token + template[end:], nil
}
func (s *Service) BindEvent(ctx context.Context, m EventMention) error {
	id, err := uuid.Parse(m.EventID)
	if err != nil {
		return ErrMention
	}
	tenant := s.tenant("")
	return store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
			return err
		}
		p, err := ReadParticipants(ctx, q, tenant)
		if err != nil {
			return err
		}
		var raw, scope string
		if err := tx.QueryRow(ctx, "SELECT process_text,scope_domain FROM experience_events WHERE tenant_id=$1 AND event_id=$2 FOR UPDATE", tenant, id).Scan(&raw, &scope); err != nil {
			return err
		}
		next, err := p.bindEvent(raw, scope, m)
		if err != nil {
			return err
		}
		if next == raw {
			return nil
		}
		if blocked, _, err := checkTombstone(ctx, tx, q, tenant, scope, next, "", nil); err != nil {
			return err
		} else if blocked {
			return ErrMemoryBlocked
		}
		_, err = tx.Exec(ctx, "UPDATE experience_events SET process_text=$3 WHERE tenant_id=$1 AND event_id=$2", tenant, id, next)
		return err
	})
}

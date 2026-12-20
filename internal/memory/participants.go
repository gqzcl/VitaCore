package memory

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

const participantKey = "memory.participants.v1"

type Participant struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Context string `json:"context"`
	Scope   string `json:"scope"`
}
type Participants struct {
	Owner    string        `json:"owner"`
	Agent    string        `json:"agent"`
	Revision int           `json:"revision"`
	People   []Participant `json:"people"`
	// Frozen original labels are used only for conservative legacy projection.
	OriginalOwner string `json:"original_owner,omitempty"`
	OriginalAgent string `json:"original_agent,omitempty"`
}

func ReadParticipants(ctx context.Context, q *sqlcgen.Queries, tenant string) (Participants, error) {
	var p Participants
	row, err := q.GetRuntimeSetting(ctx, sqlcgen.GetRuntimeSettingParams{TenantID: tenant, SettingKey: participantKey})
	if errors.Is(err, pgx.ErrNoRows) {
		return Participants{Owner: "用户", Agent: "助手", People: []Participant{}}, nil
	}
	if err != nil {
		return p, err
	}
	err = json.Unmarshal([]byte(row.SettingValue), &p)
	return p, err
}
func readNames(ctx context.Context, pool *pgxpool.Pool, tenant string) Participants {
	p, err := ReadParticipants(ctx, sqlcgen.New(pool), tenant)
	if err != nil {
		return Participants{Owner: "用户", Agent: "助手"}
	}
	return p
}

var safeLabel = regexp.MustCompile(`^[\p{L}\p{N}·_. -]{1,32}$`)
var ErrInvalidNames = errors.New("请使用不同的明确称呼，同名人物请补充区分说明。已绑定人物不可移至其他域")

func (p *Participants) validate(old Participants) error {
	p.OriginalOwner, p.OriginalAgent = old.OriginalOwner, old.OriginalAgent
	if old.Revision == 0 {
		p.OriginalOwner, p.OriginalAgent = p.Owner, p.Agent
	}
	valid := func(s string) bool { return strings.TrimSpace(s) == s && safeLabel.MatchString(s) }
	if !valid(p.Owner) || !valid(p.Agent) || strings.EqualFold(p.Owner, p.Agent) || len(p.People) > 512 || p.Owner == "助手" || p.Agent == "用户" || p.Owner == old.OriginalAgent || p.Agent == old.OriginalOwner {
		return ErrInvalidNames
	}
	known := map[string]string{}
	for _, v := range old.People {
		known[v.ID] = v.Scope
	}
	labels := map[string]bool{}
	for i := range p.People {
		v := &p.People[i]
		if !valid(v.Name) || (v.Context != "" && !valid(v.Context)) || !slices.Contains([]string{"general", "project", "work", "personal_life", "knowledge"}, v.Scope) {
			return ErrInvalidNames
		}
		if v.ID == "" {
			v.ID = uuid.NewString()
		} else if known[v.ID] != v.Scope {
			return ErrInvalidNames
		}
		delete(known, v.ID)
		key := strings.ToLower(v.Scope + "|" + v.label())
		if labels[key] || strings.EqualFold(v.label(), p.Owner) || strings.EqualFold(v.label(), p.Agent) {
			return ErrInvalidNames
		}
		labels[key] = true
	}
	if len(known) > 0 {
		return ErrInvalidNames
	}
	if p.People == nil {
		p.People = []Participant{}
	}
	p.Revision = old.Revision + 1
	return nil
}
func (v Participant) label() string {
	if v.Context != "" {
		return v.Name + "（" + v.Context + "）"
	}
	return v.Name
}

// A middle dot separates the UUID from the label so neither is classified as a credential.
func (v Participant) token() string { return "{{person·" + v.ID + "}}" }
func SaveParticipants(ctx context.Context, pool *pgxpool.Pool, tenant string, p Participants) (Participants, error) {
	err := store.WithTx(ctx, pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
			return err
		}
		old, err := ReadParticipants(ctx, q, tenant)
		if err != nil {
			return err
		}
		if p.Revision != old.Revision {
			return ErrMemoryChanged
		}
		if err = p.validate(old); err != nil {
			return err
		}
		b, err := json.Marshal(p)
		if err != nil {
			return err
		}
		_, err = q.UpsertRuntimeSetting(ctx, sqlcgen.UpsertRuntimeSettingParams{TenantID: tenant, SettingKey: participantKey, SettingValue: string(b)})
		return err
	})
	return p, err
}

var personToken = regexp.MustCompile(`\{\{person·[0-9a-f-]{36}\}\}`)
var roleVerb = regexp.MustCompile(`^(?:一起|共同|逐项|还提出|负责|做关键|原话|在|说|希望|确认|提出|要求|表示|反馈|决定|认为|发现|说明|建议|完成|询问|请求|明确|计划|使用|选择|更喜欢|喜欢|偏好|提供|提到|提醒|回复|回答|解释|记录|报告|尝试|协助|帮助|执行|检查|验证|核对|修复|配置|整理|删除|保留|担心|同意|讨论|强调|安排|指出|补充|已|将|曾|想要|需要|的偏好|的要求|的建议|的决定|与助手|和助手|与用户|和用户|[：:])`)

// Legacy role labels are only recognized as narrative subjects. Never expand
// plain third-party names. A literal quote or code fragment is not narration.
func (p Participants) encode(text string) string {
	if p.Revision == 0 || !strings.Contains(text, "用户") && !strings.Contains(text, "助手") && !strings.Contains(text, p.Owner) && !strings.Contains(text, p.Agent) && !strings.Contains(text, p.OriginalOwner) && !strings.Contains(text, p.OriginalAgent) {
		return text
	}
	pairs := [][2]string{{"用户", "{{owner}}"}, {"助手", "{{agent}}"}}
	for _, v := range [][2]string{{p.Owner, "{{owner}}"}, {p.Agent, "{{agent}}"}, {p.OriginalOwner, "{{owner}}"}, {p.OriginalAgent, "{{agent}}"}} {
		ambiguous := false
		for _, person := range p.People {
			if person.Name == v[0] {
				ambiguous = true
				break
			}
		}
		if !ambiguous && v[0] != "" && v[0] != "用户" && v[0] != "助手" {
			pairs = append(pairs, v)
		}
	}
	slices.SortStableFunc(pairs, func(a, b [2]string) int { return len(b[0]) - len(a[0]) })
	var out strings.Builder
	var closing rune
	boundary := true
	prev := rune(0)
	for len(text) > 0 {
		r, size := utf8.DecodeRuneInString(text)
		if closing != 0 {
			if r == closing {
				closing = 0
			}
		} else {
			closing = quoteEnd(r)
			if boundary && closing == 0 {
				for _, v := range pairs {
					rest, ok := strings.CutPrefix(text, v[0])
					if !ok {
						continue
					}
					if v[0] == "用户" || v[0] == "助手" {
						if !roleVerb.MatchString(rest) || strings.HasPrefix(rest, "使用说明") || strings.HasPrefix(rest, "反馈表") || strings.HasPrefix(rest, "使用手册") {
							continue
						}
					} else if strings.HasPrefix(rest, "同学") || strings.HasPrefix(rest, "同名") || strings.HasPrefix(rest, "（") || strings.HasPrefix(rest, "(") || strings.HasPrefix(rest, "二号") {
						continue
					}
					if prev == '和' || prev == '与' {
						if v[0] == "用户" || v[0] == "助手" {
							if !strings.HasPrefix(rest, "一起") && !strings.HasPrefix(rest, "共同") {
								continue
							}
						}
					}
					out.WriteString(v[1])
					text = rest
					size = 0
					r = '}'
					break
				}
			}
		}
		if size > 0 {
			out.WriteString(text[:size])
			text = text[size:]
		}
		boundary = strings.ContainsRune("。！？；，,;\n\r、和与由", r) || (prev == '随' && r == '后') || (prev == '要' && r == '求') || (prev == '保' && r == '留') || (boundary && (r == ' ' || r == '\t'))
		prev = r
	}
	return out.String()
}
func (p Participants) render(text, scope string) string {
	text = p.encode(text)
	if !strings.Contains(text, "{{") {
		return text
	}
	if strings.Contains(text, "{{person·") {
		text = personToken.ReplaceAllStringFunc(text, func(tok string) string {
			for _, v := range p.People {
				if v.Scope == scope && v.token() == tok {
					return v.label()
				}
			}
			return "未确认人物"
		})
	}
	return strings.NewReplacer("{{owner}}", p.Owner, "{{agent}}", p.Agent).Replace(text)
}
func (p Participants) canonicalQuery(q string, scopes []string) string {
	if q == "" || p.Revision == 0 {
		return q
	}
	for _, v := range p.People {
		if slices.Contains(scopes, v.Scope) && q == v.label() {
			return v.token()
		}
	}
	if q == p.Owner {
		return "{{owner}}"
	}
	if q == p.Agent {
		return "{{agent}}"
	}
	return p.encode(q)
}

// Render expands participant template tokens for display within scope.
func (p Participants) Render(text, scope string) string {
	return p.render(text, scope)
}

// CanonicalQuery maps participant display labels in q to their canonical stored tokens.
func (p Participants) CanonicalQuery(q string, scopes []string) string {
	return p.canonicalQuery(q, scopes)
}
func normalizeFactSubject(subject string) string {
	trimmed := strings.TrimSpace(subject)
	switch trimmed {
	case "{{owner}}":
		return "User"
	case "{{agent}}":
		return "Assistant"
	default:
		return trimmed
	}
}

func (p Participants) edge(e *core.GraphEdgeDetail) {
	if e.SrcName == "User" {
		e.SrcName = p.Owner
	}
	if e.SrcName == "Assistant" {
		e.SrcName = p.Agent
	}
	e.FactSentence = p.render(e.FactSentence, e.ScopeDomain)
}

func (p Participants) episode(e *core.MemoryEpisodeRecord) {
	e.SummaryTemplate = p.encode(e.SummaryText)
	e.SummaryText = p.render(e.SummaryText, e.ScopeDomain)
}

// Reject an extracted "I" inside another speaker's report or quoted block.
// The surrounding source turn matters even if the model returned an exact substring.
var limitedPreference = regexp.MustCompile(`(?i)仅限(?:于)?这|只(?:是|限|有|用在|针对)(?:这|那)一?(?:次|轮|回)|仅此一次|(?:并非|不是|不算|不作为)(?:我的)?(?:长期|固定|默认)(?:偏好|习惯|要求)|only (?:this|that) (?:time|once)|just this once`)

var ownerStatement = regexp.MustCompile(`(?i)^(?:(?:我(?:更|比较|很|目前|现在|已经|正在|一直|最近|通常|平时|还是|最|也|想|希望|计划|会|曾经|昨天|今天|去年|从|在|住|搬|偏好|喜欢|习惯|爱用|选择|用|使用|开发|决定|改用|打算|采用|就职|工作|主要|常用|推荐|所属|负责|的(?:住址|偏好|习惯|工作|家乡|主力|选择|决定|职业|常用)))|i |(?:请?记住[ ：:，,]*我|remember (?:that )?i ))`)

func directStatement(source, claim string, predicate ...string) bool {
	claim = strings.TrimSpace(claim)
	i := strings.Index(source, claim)
	if i < 0 || claim == "" {
		return false
	}
	// The extractor can truncate the qualifying clause from a verbatim quote.
	if len(predicate) > 0 && (predicate[0] == "prefers_style" || predicate[0] == "decided_on" || predicate[0] == "uses_tech") {
		statement := source[i:]
		if end := strings.IndexAny(statement, "。！？!?\n"); end >= 0 {
			statement = statement[:end]
		}
		if limitedPreference.MatchString(statement) {
			return false
		}
	}
	before := source[:i]
	if strings.ContainsAny(claim, "「『“”」』\"") || strings.ContainsAny(before, "「『“\"") {
		return false
	}
	if j := strings.LastIndexAny(before, "。！？!?\n"); j >= 0 {
		_, size := utf8.DecodeRuneInString(before[j:])
		before = before[j+size:]
	}
	if strings.TrimSpace(before) != "" {
		return false
	}
	for _, cue := range []string{"我朋友", "我同事", "我的朋友", "我的同事", "我听说", "我转述", "我室友", "我家人", "我妈妈", "我爸爸", "他说", "她说", "表示：", "告诉我"} {
		if strings.Contains(claim, cue) {
			return false
		}
	}
	if _, _, when := ExtractTemporalBounds(claim, time.Now()); when != "" {
		claim = strings.Trim(strings.Replace(claim, when, "", 1), " ,，")
	}
	if len(predicate) > 0 && predicate[0] == "decided_on" && (strings.HasPrefix(claim, "记住") || strings.HasPrefix(claim, "请记住") || strings.HasPrefix(strings.ToLower(claim), "remember that ")) {
		return true
	}
	return ownerStatement.MatchString(claim)
}

func quoteEnd(r rune) rune {
	switch r {
	case '“':
		return '”'
	case '「':
		return '」'
	case '『':
		return '』'
	case '‘':
		return '’'
	case '"', 39, 96:
		return r
	}
	return 0
}

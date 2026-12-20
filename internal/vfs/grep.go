package vfs

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

type grepCandidate struct {
	priority int
	anchor   string
	match    core.VFSGrepMatch
}

// Use the matched source line as a locator, scoped to its record. Markdown
// headings, synthetic frontmatter, and other turns change the absolute line.
// Copy only a bounded fragment, not the entire underlying document.
func sourceAnchor(text string, start int) string {
	start = min(start, len(text))
	lo := strings.LastIndexByte(text[:start], '\n') + 1
	hi := len(text)
	if n := strings.IndexByte(text[start:], '\n'); n >= 0 {
		hi = start + n
	}
	return strings.Clone(strings.TrimSpace(text[max(lo, start-96):min(hi, start+160)]))
}

func (s documentRenderer) locate(ref string, b *strings.Builder, start int) {
	hit := s.hits[ref]
	if hit == nil || hit.anchor == "" {
		return
	}
	doc := b.String()
	if offset := strings.Index(doc[start:], hit.anchor); offset >= 0 {
		hit.match.LineHint = 1 + strings.Count(doc[:start+offset], "\n")
	}
}

func (s *Service) Grep(ctx context.Context, req core.VFSGrepRequest) (core.VFSGrepResult, error) {
	p, err := NormalizePath(req.Path)
	if err != nil {
		return core.VFSGrepResult{}, err
	}
	pattern := strings.TrimSpace(req.Pattern)
	if pattern == "" {
		return core.VFSGrepResult{}, errors.New("pattern must not be blank")
	}
	if len(pattern) > 256 {
		return core.VFSGrepResult{}, errors.New("pattern exceeds 256 bytes")
	}
	var re *regexp.Regexp
	if req.Regex {
		re, err = regexp.Compile("(?i)" + pattern)
		if err != nil {
			return core.VFSGrepResult{}, fmt.Errorf("invalid regex: %w", err)
		}
	}
	scopes := core.ResolveEffectiveScopes(req.AllowedScopes, req.ActiveMode, req.HasWorkTools)
	res := core.VFSGrepResult{
		Path:         p,
		Pattern:      pattern,
		Regex:        req.Regex,
		ActiveScopes: scopes,
		Matches:      []core.VFSGrepMatch{},
		Offset:       max(0, req.Offset),
	}
	if len(scopes) == 0 {
		return res, nil
	}
	limit := clampLimit(req.Limit, defaultGrepCap, maxGrepCap)
	tenant := s.tenant(req.TenantID)
	parts := splitPath(p)

	includeKB := len(parts) == 0 || parts[0] == "kb"
	includeModels := len(parts) == 0 || parts[0] == "models"
	includeDaily := len(parts) == 0 || (parts[0] == "memories" && (len(parts) == 1 || parts[1] == "daily"))
	includeLessons := len(parts) == 0 || (parts[0] == "memories" && (len(parts) == 1 || parts[1] == "lessons"))
	includeImpressions := len(parts) == 0 || (parts[0] == "memories" && (len(parts) == 1 || parts[1] == "impressions"))
	includeFacts := len(parts) == 0 || (parts[0] == "memories" && (len(parts) == 1 || parts[1] == "facts"))
	includeGraveyard := len(parts) == 0 || (parts[0] == "memories" && (len(parts) == 1 || parts[1] == "graveyard"))
	includeSessions := len(parts) == 0 || parts[0] == "sessions"

	// Explicit daily targeting keeps lesson/impression episodes visible there.
	explicitDaily := len(parts) >= 2 && parts[0] == "memories" && parts[1] == "daily"
	var (
		kbCatFilter   string
		kbCodeFilter  string
		scopeFilter   []string = scopes
		modelSlugOnly string
		dayFilter     string
		sessOnly      string
	)
	if len(parts) >= 1 {
		switch parts[0] {
		case "kb":
			if len(parts) == 2 {
				if hasMDFileSuffix(parts[1]) {
					kbCodeFilter = strings.ToUpper(strings.TrimSuffix(parts[1], ".md"))
				} else {
					kbCatFilter = parts[1]
				}
			} else if len(parts) == 3 && hasMDFileSuffix(parts[2]) {
				kbCatFilter = parts[1]
				kbCodeFilter = strings.ToUpper(strings.TrimSuffix(parts[2], ".md"))
			}
		case "models":
			if len(parts) >= 2 {
				if !slices.Contains(scopes, parts[1]) {
					return res, nil
				}
				scopeFilter = []string{parts[1]}
			}
			if len(parts) == 3 && hasMDFileSuffix(parts[2]) {
				slug, decErr := DecodeSegment(strings.TrimSuffix(parts[2], ".md"))
				if decErr != nil {
					return core.VFSGrepResult{}, decErr
				}
				modelSlugOnly = slug
			}
		case "memories":
			if len(parts) == 3 && hasMDFileSuffix(parts[2]) {
				if parts[1] == "daily" {
					m := dailyFileRe.FindStringSubmatch(parts[2])
					if m == nil {
						return res, nil
					}
					dayFilter = m[1]
				} else {
					sc := strings.TrimSuffix(parts[2], ".md")
					if !slices.Contains(scopes, sc) {
						return res, nil
					}
					scopeFilter = []string{sc}
				}
			}
		case "sessions":
			if len(parts) == 2 && hasMDFileSuffix(parts[1]) {
				id, decErr := DecodeSegment(strings.TrimSuffix(parts[1], ".md"))
				if decErr != nil {
					return core.VFSGrepResult{}, decErr
				}
				sessOnly = id
			}
		default:
			return res, nil
		}
	}

	var candidates []grepCandidate
	err = s.withReadTx(ctx, func(txCtx context.Context, tx pgx.Tx, q *sqlcgen.Queries) error {
		names := readParticipants(txCtx, q, tenant)
		canonical := names.CanonicalQuery(pattern, scopeFilter)
		if canonical == "" {
			canonical = pattern
		}
		// Match against the original bytes. Case conversion can change byte
		// offsets in Unicode text and shift the snippet or source anchor.
		matcher := re
		if matcher == nil {
			matcher, err = regexp.Compile("(?i)" + regexp.QuoteMeta(pattern))
			if err != nil {
				return err
			}
		}
		matchText := func(text string) (bool, int, int) {
			idx := matcher.FindStringIndex(text)
			if idx == nil {
				return false, 0, 0
			}
			return true, idx[0], idx[1]
		}

		// 1. KB records (priority 0)
		if includeKB {
			var rows pgx.Rows
			if re != nil {
				rows, err = tx.Query(txCtx, `SELECT category_slug, record_code, title, summary, body_markdown, tags, scope_domain, updated_at
					FROM kb_records
					WHERE tenant_id=$1 AND deleted_at IS NULL AND scope_domain=ANY($2::text[])
					  AND ($3='' OR category_slug=$3) AND ($4='' OR record_code=$4)
					ORDER BY updated_at DESC, record_code ASC LIMIT $5`, tenant, scopeFilter, kbCatFilter, kbCodeFilter, maxRegexScan)
			} else {
				rows, err = tx.Query(txCtx, `SELECT category_slug, record_code, title, summary, body_markdown, tags, scope_domain, updated_at
					FROM kb_records
					WHERE tenant_id=$1 AND deleted_at IS NULL AND scope_domain=ANY($2::text[])
					  AND ($3='' OR category_slug=$3) AND ($4='' OR record_code=$4)
					  AND (strpos(lower(record_code), lower($5))>0 OR strpos(lower(title), lower($5))>0
					    OR strpos(lower(summary), lower($5))>0 OR strpos(lower(body_markdown), lower($5))>0
					    OR strpos(lower(array_to_string(tags, ' ')), lower($5))>0)
					ORDER BY updated_at DESC, record_code ASC LIMIT $6`, tenant, scopeFilter, kbCatFilter, kbCodeFilter, pattern, maxRegexScan)
			}
			if err != nil {
				return err
			}
			seen := 0
			for rows.Next() {
				seen++
				var cat, code, title, summary, body, sc string
				var tags []string
				var updated time.Time
				if err := rows.Scan(&cat, &code, &title, &summary, &body, &tags, &sc, &updated); err != nil {
					rows.Close()
					return err
				}
				haystack := title + "\n" + summary + "\n" + body
				ok, sIdx, eIdx := matchText(haystack)
				var anchor string
				if ok {
					anchor = sourceAnchor(haystack, sIdx)
				} else if cOK, _, _ := matchText(code); cOK {
					ok, sIdx, eIdx = true, 0, min(len(haystack), len(pattern))
					anchor = code
				}
				if !ok && len(tags) > 0 {
					tagStr := strings.Join(tags, " ")
					if tOk, _, _ := matchText(tagStr); tOk {
						anchor = sourceAnchor("tags: ["+strings.Join(tags, ", ")+"]", 0)
						ok, sIdx, eIdx = true, 0, min(len(haystack), 120)
					}
				}
				if ok {
					snip := extractSnippet(haystack, sIdx, eIdx, 180)
					candidates = append(candidates, grepCandidate{anchor: anchor, priority: 0, match: core.VFSGrepMatch{
						Path: "/kb/" + cat + "/" + code + ".md", Kind: "kb", ScopeDomain: sc,
						RecordRef: code, Snippet: snip, Timestamp: timePtr(updated),
					}})
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if seen >= maxRegexScan {
				res.Truncated = true
			}

			// 1b. KB timeline log entries (priority 0)
			var entryRows pgx.Rows
			if re != nil {
				entryRows, err = tx.Query(txCtx, `SELECT r.category_slug, r.record_code, r.scope_domain, e.entry_id, e.entry_kind, e.entry_text, e.created_at
					FROM kb_record_entries e
					JOIN kb_records r ON r.tenant_id=e.tenant_id AND r.record_id=e.record_id
					WHERE e.tenant_id=$1 AND r.deleted_at IS NULL AND r.scope_domain=ANY($2::text[])
					  AND ($3='' OR r.category_slug=$3) AND ($4='' OR r.record_code=$4)
					ORDER BY e.created_at DESC, e.entry_id DESC LIMIT $5`, tenant, scopeFilter, kbCatFilter, kbCodeFilter, maxRegexScan)
			} else {
				entryRows, err = tx.Query(txCtx, `SELECT r.category_slug, r.record_code, r.scope_domain, e.entry_id, e.entry_kind, e.entry_text, e.created_at
					FROM kb_record_entries e
					JOIN kb_records r ON r.tenant_id=e.tenant_id AND r.record_id=e.record_id
					WHERE e.tenant_id=$1 AND r.deleted_at IS NULL AND r.scope_domain=ANY($2::text[])
					  AND ($3='' OR r.category_slug=$3) AND ($4='' OR r.record_code=$4)
					  AND strpos(lower(e.entry_text), lower($5))>0
					ORDER BY e.created_at DESC, e.entry_id DESC LIMIT $6`, tenant, scopeFilter, kbCatFilter, kbCodeFilter, pattern, maxRegexScan)
			}
			if err != nil {
				return err
			}
			entrySeen := 0
			for entryRows.Next() {
				entrySeen++
				var cat, code, sc, eKind, eText string
				var eID uuid.UUID
				var eAt time.Time
				if err := entryRows.Scan(&cat, &code, &sc, &eID, &eKind, &eText, &eAt); err != nil {
					entryRows.Close()
					return err
				}
				if ok, sIdx, eIdx := matchText(eText); ok {
					snip := extractSnippet(eText, sIdx, eIdx, 180)
					candidates = append(candidates, grepCandidate{anchor: sourceAnchor(eText, sIdx), priority: 0, match: core.VFSGrepMatch{
						Path: "/kb/" + cat + "/" + code + ".md", Kind: "kb_entry", ScopeDomain: sc,
						RecordRef: eID.String(), Snippet: fmt.Sprintf("[%s] %s", eKind, snip), Timestamp: timePtr(eAt),
					}})
				}
			}
			entryRows.Close()
			if err := entryRows.Err(); err != nil {
				return err
			}
			if entrySeen >= maxRegexScan {
				res.Truncated = true
			}
		}

		// 2. Mental models (priority 1)
		if includeModels {
			var rows pgx.Rows
			if re != nil {
				rows, err = tx.Query(txCtx, `SELECT scope_domain, topic_slug, title, markdown_content, updated_at
					FROM mental_models
					WHERE tenant_id=$1 AND scope_domain=ANY($2::text[]) AND ($3='' OR topic_slug=$3)
					ORDER BY updated_at DESC LIMIT $4`, tenant, scopeFilter, modelSlugOnly, maxRegexScan)
			} else {
				rows, err = tx.Query(txCtx, `SELECT scope_domain, topic_slug, title, markdown_content, updated_at
					FROM mental_models
					WHERE tenant_id=$1 AND scope_domain=ANY($2::text[]) AND ($3='' OR topic_slug=$3)
					  AND (strpos(lower(title), lower($4))>0 OR strpos(lower(topic_slug), lower($4))>0
					    OR strpos(lower(markdown_content), lower($4))>0 OR strpos(lower(markdown_content), lower($5))>0)
					ORDER BY updated_at DESC LIMIT $6`, tenant, scopeFilter, modelSlugOnly, pattern, canonical, maxRegexScan)
			}
			if err != nil {
				return err
			}
			seen := 0
			for rows.Next() {
				seen++
				var sc, slug, title, body string
				var updated time.Time
				if err := rows.Scan(&sc, &slug, &title, &body, &updated); err != nil {
					rows.Close()
					return err
				}
				rendered := title + "\n" + names.Render(body, sc)
				ok, sIdx, eIdx := matchText(rendered)
				var anchor string
				if ok {
					anchor = sourceAnchor(rendered, sIdx)
				} else if sOk, _, _ := matchText(slug); sOk {
					anchor = slug
					ok, sIdx, eIdx = true, 0, min(len(rendered), 120)
				}
				if ok {
					snip := extractSnippet(rendered, sIdx, eIdx, 180)
					candidates = append(candidates, grepCandidate{anchor: anchor, priority: 1, match: core.VFSGrepMatch{
						Path: "/models/" + sc + "/" + EncodeSegment(slug) + ".md", Kind: "mental_model", ScopeDomain: sc,
						RecordRef: slug, Snippet: snip, Timestamp: timePtr(updated),
					}})
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if seen >= maxRegexScan {
				res.Truncated = true
			}
		}

		// 3. Experience rules & graveyard (priority 2)
		if includeLessons || includeGraveyard {
			var rows pgx.Rows
			if re != nil {
				rows, err = tx.Query(txCtx, `SELECT rule_id, rule_kind, scope_domain, title, trigger_condition, guidance_body,
						COALESCE(abandoned_approach,''), COALESCE(failure_reason,''), COALESCE(working_alternative,''), created_at
					FROM experience_rules
					WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
					  AND trust_state IN ('verified','corroborated') AND superseded_by_id IS NULL
					  AND ((rule_kind='graveyard' AND $3::bool) OR (rule_kind<>'graveyard' AND $4::bool))
					ORDER BY created_at DESC LIMIT $5`, tenant, scopeFilter, includeGraveyard, includeLessons, maxRegexScan)
			} else {
				rows, err = tx.Query(txCtx, `SELECT rule_id, rule_kind, scope_domain, title, trigger_condition, guidance_body,
						COALESCE(abandoned_approach,''), COALESCE(failure_reason,''), COALESCE(working_alternative,''), created_at
					FROM experience_rules
					WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
					  AND trust_state IN ('verified','corroborated') AND superseded_by_id IS NULL
					  AND ((rule_kind='graveyard' AND $3::bool) OR (rule_kind<>'graveyard' AND $4::bool))
					  AND (strpos(lower(title), lower($5))>0 OR strpos(lower(trigger_condition), lower($5))>0
					    OR strpos(lower(guidance_body), lower($5))>0 OR strpos(lower(COALESCE(abandoned_approach,'')), lower($5))>0
					    OR strpos(lower(COALESCE(failure_reason,'')), lower($5))>0 OR strpos(lower(COALESCE(working_alternative,'')), lower($5))>0)
					ORDER BY created_at DESC LIMIT $6`, tenant, scopeFilter, includeGraveyard, includeLessons, pattern, maxRegexScan)
			}
			if err != nil {
				return err
			}
			seen := 0
			for rows.Next() {
				seen++
				var id uuid.UUID
				var kind, sc, title, trigger, guidance, aban, reason, alt string
				var at time.Time
				if err := rows.Scan(&id, &kind, &sc, &title, &trigger, &guidance, &aban, &reason, &alt, &at); err != nil {
					rows.Close()
					return err
				}
				haystack := strings.TrimSpace(strings.Join([]string{title, trigger, guidance, aban, reason, alt}, "\n"))
				if ok, sIdx, eIdx := matchText(haystack); ok {
					snip := extractSnippet(haystack, sIdx, eIdx, 180)
					target := "/memories/lessons/" + sc + ".md"
					if kind == "graveyard" {
						target = "/memories/graveyard/" + sc + ".md"
					}
					candidates = append(candidates, grepCandidate{anchor: sourceAnchor(haystack, sIdx), priority: 2, match: core.VFSGrepMatch{
						Path: target, Kind: kind, ScopeDomain: sc,
						RecordRef: id.String(), Snippet: snip, Timestamp: timePtr(at),
					}})
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if seen >= maxRegexScan {
				res.Truncated = true
			}
		}

		// 4. Facts (priority 3)
		if includeFacts {
			var rows pgx.Rows
			if re != nil {
				rows, err = tx.Query(txCtx, `SELECT g.edge_id, g.scope_domain, g.fact_sentence, g.created_at
					FROM kg_edges g
					WHERE g.tenant_id=$1 AND g.scope_domain=ANY($2::text[])
					  AND upper_inf(g.system_period) AND g.valid_period @> now()
					  AND g.trust_state IN ('verified','corroborated') AND g.disclosure_channel='explicit'
					  AND g.mention_policy IN ('proactive_ok','explicit_ask_only')
					ORDER BY g.created_at DESC LIMIT $3`, tenant, scopeFilter, maxRegexScan)
			} else {
				rows, err = tx.Query(txCtx, `SELECT g.edge_id, g.scope_domain, g.fact_sentence, g.created_at
					FROM kg_edges g
					WHERE g.tenant_id=$1 AND g.scope_domain=ANY($2::text[])
					  AND upper_inf(g.system_period) AND g.valid_period @> now()
					  AND g.trust_state IN ('verified','corroborated') AND g.disclosure_channel='explicit'
					  AND g.mention_policy IN ('proactive_ok','explicit_ask_only')
					  AND (strpos(lower(g.fact_sentence), lower($3))>0 OR strpos(lower(g.fact_sentence), lower($4))>0)
					ORDER BY g.created_at DESC LIMIT $5`, tenant, scopeFilter, pattern, canonical, maxRegexScan)
			}
			if err != nil {
				return err
			}
			seen := 0
			for rows.Next() {
				seen++
				var id uuid.UUID
				var sc, sent string
				var at time.Time
				if err := rows.Scan(&id, &sc, &sent, &at); err != nil {
					rows.Close()
					return err
				}
				rendered := names.Render(sent, sc)
				if ok, sIdx, eIdx := matchText(rendered); ok {
					snip := extractSnippet(rendered, sIdx, eIdx, 180)
					candidates = append(candidates, grepCandidate{anchor: sourceAnchor(rendered, sIdx), priority: 3, match: core.VFSGrepMatch{
						Path: "/memories/facts/" + sc + ".md", Kind: "fact", ScopeDomain: sc,
						RecordRef: id.String(), Snippet: snip, Timestamp: timePtr(at),
					}})
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if seen >= maxRegexScan {
				res.Truncated = true
			}
		}

		// 5. Episodes (lessons, impressions, daily memories) & events (priority 4)
		if includeDaily || includeLessons || includeImpressions {
			if err := s.grepEpisodesAndEvents(txCtx, tx, tenant, scopeFilter, names, pattern, canonical, re, dayFilter,
				includeDaily, includeLessons, includeImpressions, explicitDaily, matchText, &candidates, &res.Truncated); err != nil {
				return err
			}
		}

		// 6. Sanitized interactive transcripts (priority 5, capped at 3 per session)
		if includeSessions {
			var rows pgx.Rows
			if re != nil {
				rows, err = tx.Query(txCtx, `SELECT t.turn_id, t.session_id, t.scope_domain, t.role, t.clean_content, t.created_at
					FROM conversation_turns t
					WHERE t.tenant_id=$1 AND t.scope_domain=ANY($2::text[]) AND ($3='' OR t.session_id=$3)
					  AND t.erased_at IS NULL AND t.session_kind='interactive' AND t.role IN ('user','assistant')
					  AND t.source_trust_tier NOT IN ('external_tool_untrusted','system_runtime')
					  AND NOT EXISTS (SELECT 1 FROM forgotten_sessions fs WHERE fs.tenant_id=t.tenant_id AND fs.session_id=t.session_id)
					ORDER BY t.created_at DESC, t.turn_id DESC LIMIT $4`, tenant, scopeFilter, sessOnly, maxRegexScan)
			} else {
				rows, err = tx.Query(txCtx, `SELECT t.turn_id, t.session_id, t.scope_domain, t.role, t.clean_content, t.created_at
					FROM conversation_turns t
					WHERE t.tenant_id=$1 AND t.scope_domain=ANY($2::text[]) AND ($3='' OR t.session_id=$3)
					  AND t.erased_at IS NULL AND t.session_kind='interactive' AND t.role IN ('user','assistant')
					  AND t.source_trust_tier NOT IN ('external_tool_untrusted','system_runtime')
					  AND NOT EXISTS (SELECT 1 FROM forgotten_sessions fs WHERE fs.tenant_id=t.tenant_id AND fs.session_id=t.session_id)
					  AND (strpos(lower(t.clean_content), lower($4))>0 OR strpos(lower(t.clean_content), lower($5))>0)
					ORDER BY t.created_at DESC, t.turn_id DESC LIMIT $6`, tenant, scopeFilter, sessOnly, pattern, canonical, maxRegexScan)
			}
			if err != nil {
				return err
			}
			seen := 0
			perSess := make(map[string]int)
			for rows.Next() {
				seen++
				var id uuid.UUID
				var sessID, sc, role, text string
				var at time.Time
				if err := rows.Scan(&id, &sessID, &sc, &role, &text, &at); err != nil {
					rows.Close()
					return err
				}
				stripped := s.defense.StripEphemeralBlocks(text)
				rendered := names.Render(stripped, sc)
				if ok, sIdx, eIdx := matchText(rendered); ok {
					if perSess[sessID] >= maxGrepPerSess {
						res.Truncated = true
						continue
					}
					perSess[sessID]++
					snip := extractSnippet(rendered, sIdx, eIdx, 180)
					candidates = append(candidates, grepCandidate{anchor: sourceAnchor(rendered, sIdx), priority: 5, match: core.VFSGrepMatch{
						Path: "/sessions/" + EncodeSegment(sessID) + ".md", Kind: "session_turn", ScopeDomain: sc,
						RecordRef: id.String(), Snippet: fmt.Sprintf("[%s] %s", role, snip), Timestamp: timePtr(at),
					}})
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if seen >= maxRegexScan {
				res.Truncated = true
			}
		}
		sort.SliceStable(candidates, func(i, j int) bool {
			if candidates[i].priority != candidates[j].priority {
				return candidates[i].priority < candidates[j].priority
			}
			var ti, tj time.Time
			if candidates[i].match.Timestamp != nil {
				ti = *candidates[i].match.Timestamp
			}
			if candidates[j].match.Timestamp != nil {
				tj = *candidates[j].match.Timestamp
			}
			if !ti.Equal(tj) {
				return ti.After(tj)
			}
			return candidates[i].match.Path < candidates[j].match.Path
		})

		// Resolve only the returned page and render each distinct path once. Never
		// use a second transaction or let a narrower grep path change read scopes.
		var page []grepCandidate
		page, res.TotalMatches, res.HasMore = paginate(candidates, res.Offset, limit)
		paths := make(map[string]map[string]*grepCandidate)
		for i := range page {
			m := page[i].match
			if paths[m.Path] == nil {
				paths[m.Path] = make(map[string]*grepCandidate)
			}
			paths[m.Path][m.RecordRef] = &page[i]
		}
		for path, hits := range paths {
			renderer := documentRenderer{Service: s, hits: hits}
			if err := renderer.render(txCtx, tx, tenant, scopes, names, &core.VFSReadResult{Path: path}); err != nil && !errors.Is(err, core.ErrVFSNotFound) {
				return err
			}
		}
		for _, hit := range page {
			res.Matches = append(res.Matches, hit.match)
		}
		return nil
	})
	if err != nil {
		return core.VFSGrepResult{}, err
	}
	return res, nil
}

func (s *Service) grepEpisodesAndEvents(
	ctx context.Context,
	tx pgx.Tx,
	tenant string,
	scopes []string,
	names memory.Participants,
	pattern, canonical string,
	re *regexp.Regexp,
	dayFilter string,
	includeDaily, includeLessons, includeImpressions, explicitDaily bool,
	matchText func(string) (bool, int, int),
	out *[]grepCandidate,
	truncated *bool,
) error {
	var dayStart, dayEnd *time.Time
	if dayFilter != "" {
		st, err := time.ParseInLocation("2006-01-02", dayFilter, time.Local)
		if err != nil {
			return nil
		}
		en := st.AddDate(0, 0, 1)
		dayStart, dayEnd = &st, &en
	}

	// Episodes
	var epRows pgx.Rows
	var err error
	if re != nil {
		epRows, err = tx.Query(ctx, `SELECT episode_id, scope_domain, thematic_scope, summary_text, source_session_id, occurred_at
			FROM memory_episodes
			WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
			  AND lifecycle_state IN ('active','deprioritised') AND trust_state IN ('verified','corroborated')
			  AND disclosure_channel='explicit' AND mention_policy IN ('proactive_ok','explicit_ask_only')
			  AND ($3::timestamptz IS NULL OR (occurred_at>=$3 AND occurred_at<$4))
			ORDER BY occurred_at DESC LIMIT $5`, tenant, scopes, dayStart, dayEnd, maxRegexScan)
	} else {
		epRows, err = tx.Query(ctx, `SELECT episode_id, scope_domain, thematic_scope, summary_text, source_session_id, occurred_at
			FROM memory_episodes
			WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
			  AND lifecycle_state IN ('active','deprioritised') AND trust_state IN ('verified','corroborated')
			  AND disclosure_channel='explicit' AND mention_policy IN ('proactive_ok','explicit_ask_only')
			  AND ($3::timestamptz IS NULL OR (occurred_at>=$3 AND occurred_at<$4))
			  AND (strpos(lower(summary_text), lower($5))>0 OR strpos(lower(summary_text), lower($6))>0)
			ORDER BY occurred_at DESC LIMIT $7`, tenant, scopes, dayStart, dayEnd, pattern, canonical, maxRegexScan)
	}
	if err != nil {
		return err
	}
	seen := 0
	for epRows.Next() {
		seen++
		var id uuid.UUID
		var sc, theme, text, sessID string
		var at time.Time
		if err := epRows.Scan(&id, &sc, &theme, &text, &sessID, &at); err != nil {
			epRows.Close()
			return err
		}
		var target, kind string
		prio := 4
		switch theme {
		case "lesson":
			if explicitDaily {
				target, kind = "/memories/daily/"+at.In(time.Local).Format("2006-01-02")+".md", "lesson"
			} else if includeLessons {
				target, kind, prio = "/memories/lessons/"+sc+".md", "lesson", 2
			} else {
				continue
			}
		case "impression":
			if explicitDaily {
				target, kind = "/memories/daily/"+at.In(time.Local).Format("2006-01-02")+".md", "impression"
			} else if includeImpressions {
				target, kind = "/memories/impressions/"+sc+".md", "impression"
			} else {
				continue
			}
		default:
			if !includeDaily {
				continue
			}
			target, kind = "/memories/daily/"+at.In(time.Local).Format("2006-01-02")+".md", "episode"
		}
		rendered := names.Render(text, sc)
		if prefix := formatQQPrefix(sessID); prefix != "" {
			rendered = prefix + rendered
		}
		if ok, sIdx, eIdx := matchText(rendered); ok {
			snip := extractSnippet(rendered, sIdx, eIdx, 180)
			*out = append(*out, grepCandidate{anchor: sourceAnchor(rendered, sIdx), priority: prio, match: core.VFSGrepMatch{
				Path: target, Kind: kind, ScopeDomain: sc,
				RecordRef: id.String(), Snippet: snip, Timestamp: timePtr(at),
			}})
		}
	}
	epRows.Close()
	if err := epRows.Err(); err != nil {
		return err
	}
	if seen >= maxRegexScan {
		*truncated = true
	}

	if !includeDaily {
		return nil
	}

	// Events
	var evRows pgx.Rows
	if re != nil {
		evRows, err = tx.Query(ctx, `SELECT event_id, scope_domain, process_text, source_session_id, occurred_at
			FROM experience_events
			WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
			  AND ($3::timestamptz IS NULL OR (occurred_at>=$3 AND occurred_at<$4))
			ORDER BY occurred_at DESC LIMIT $5`, tenant, scopes, dayStart, dayEnd, maxRegexScan)
	} else {
		evRows, err = tx.Query(ctx, `SELECT event_id, scope_domain, process_text, source_session_id, occurred_at
			FROM experience_events
			WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
			  AND ($3::timestamptz IS NULL OR (occurred_at>=$3 AND occurred_at<$4))
			  AND (strpos(lower(process_text), lower($5))>0 OR strpos(lower(process_text), lower($6))>0)
			ORDER BY occurred_at DESC LIMIT $7`, tenant, scopes, dayStart, dayEnd, pattern, canonical, maxRegexScan)
	}
	if err != nil {
		return err
	}
	seen = 0
	for evRows.Next() {
		seen++
		var id uuid.UUID
		var sc, text, sessID string
		var at time.Time
		if err := evRows.Scan(&id, &sc, &text, &sessID, &at); err != nil {
			evRows.Close()
			return err
		}
		rendered := names.Render(text, sc)
		if prefix := formatQQPrefix(sessID); prefix != "" {
			rendered = prefix + rendered
		}
		if ok, sIdx, eIdx := matchText(rendered); ok {
			snip := extractSnippet(rendered, sIdx, eIdx, 180)
			*out = append(*out, grepCandidate{anchor: sourceAnchor(rendered, sIdx), priority: 4, match: core.VFSGrepMatch{
				Path: "/memories/daily/" + at.In(time.Local).Format("2006-01-02") + ".md", Kind: "event", ScopeDomain: sc,
				RecordRef: id.String(), Snippet: snip, Timestamp: timePtr(at),
			}})
		}
	}
	evRows.Close()
	if err := evRows.Err(); err != nil {
		return err
	}
	if seen >= maxRegexScan {
		*truncated = true
	}
	return nil
}

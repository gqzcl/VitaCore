package kb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func (s *Service) Search(ctx context.Context, req core.KBSearchRequest) (core.KBSearchResult, error) {
	start := time.Now()
	if s.pool == nil {
		return core.KBSearchResult{}, errDBUnavailable
	}
	tenant := s.tenant(req.TenantID)
	query, _ := s.defense.CleanText(strings.TrimSpace(req.Query))

	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 100)
	offset := min(max(0, req.Offset), math.MaxInt32)

	sortBy := normalizeSortBy(req.SortBy, query != "")
	modeReq := normalizeSearchMode(req.SearchMode, query)

	category := strings.ToLower(strings.TrimSpace(req.CategorySlug))
	status := strings.ToLower(strings.TrimSpace(req.Status))
	scopeDomain := strings.ToLower(strings.TrimSpace(req.ScopeDomain))
	filterTags, _ := normalizeTags(s.defense, req.Tags)
	metadataFilter := []byte("{}")
	if len(req.MetadataFilters) > 0 {
		var err error
		metadataFilter, err = json.Marshal(req.MetadataFilters)
		if err != nil {
			return core.KBSearchResult{}, err
		}
	}
	deletedMode := strings.ToLower(strings.TrimSpace(req.DeletedMode))
	switch deletedMode {
	case "":
		deletedMode = core.KBDeletedModeActive
	case core.KBDeletedModeActive, core.KBDeletedModeOnlyDeleted, core.KBDeletedModeAll:
	default:
		return core.KBSearchResult{}, fmt.Errorf("invalid deleted_mode %q", req.DeletedMode)
	}

	excludeScopes := excludedKBScopes(req.ActiveMode, req.HasWorkTools)
	if req.ActiveMode == core.ModeIncognito || slices.Contains(excludeScopes, scopeDomain) {
		return core.KBSearchResult{
			TenantID:       tenant,
			Query:          query,
			SearchModeUsed: modeReq,
			LatencyMS:      time.Since(start).Milliseconds(),
			Items:          []core.KBSearchHit{},
		}, nil
	}

	var updatedAfter, updatedBefore pgtype.Timestamptz
	if req.UpdatedAfter != nil {
		updatedAfter = pgtype.Timestamptz{Time: req.UpdatedAfter.UTC(), Valid: true}
	}
	if req.UpdatedBefore != nil {
		updatedBefore = pgtype.Timestamptz{Time: req.UpdatedBefore.UTC(), Valid: true}
	}

	res := core.KBSearchResult{
		TenantID: tenant,
		Query:    query,
		Items:    []core.KBSearchHit{},
	}

	// Empty query -> structured browse with pagination and total count.
	if query == "" {
		res.SearchModeUsed = "browse"
		err := store.WithReadOnlyIterativeScanTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
			rows, err := q.BrowseKBRecords(ctx, sqlcgen.BrowseKBRecordsParams{
				TenantID:       tenant,
				DeletedMode:    deletedMode,
				CategorySlug:   category,
				Status:         status,
				ScopeDomain:    scopeDomain,
				ExcludeScopes:  excludeScopes,
				FilterTags:     filterTags,
				MetadataFilter: metadataFilter,
				UpdatedAfter:   updatedAfter,
				UpdatedBefore:  updatedBefore,
				SortBy:         sortBy,
				PageOffset:     int32(offset),
				PageLimit:      int32(limit),
			})
			if err != nil {
				return err
			}
			for _, r := range rows {
				res.TotalCount = int(r.TotalCount)
				res.Items = append(res.Items, makeSearchHit(toCoreRecordFromBrowse(r), 0, "browse", "", req.IncludeBody))
			}
			return nil
		})
		res.LatencyMS = time.Since(start).Milliseconds()
		return res, err
	}

	// Exact archive-code lookup mode.
	if modeReq == core.KBSearchExactCode {
		res.SearchModeUsed = core.KBSearchExactCode
		err := store.WithReadOnlyIterativeScanTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
			row, err := lookupRecordCode(ctx, q, tenant, query)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			rec := toCoreRecordFromRow(row.GetKBRecordByIDRow)
			if !matchesDeletedMode(rec, deletedMode) || !matchesMetadataFilters(rec.Metadata, req.MetadataFilters) ||
				!matchesRecordFilters(rec, category, status, scopeDomain, excludeScopes, filterTags, req.UpdatedAfter, req.UpdatedBefore) {
				return nil
			}
			res.TotalCount = 1
			if offset == 0 {
				res.Items = append(res.Items, makeSearchHit(rec, 1, "code_exact", query, req.IncludeBody))
			}
			return nil
		})
		res.LatencyMS = time.Since(start).Milliseconds()
		return res, err
	}

	// Hybrid / Lexical / Semantic search.
	var qVec *pgvector.HalfVector
	if modeReq == core.KBSearchHybrid || modeReq == core.KBSearchSemantic {
		qVec = s.searchVector(ctx, query)
		if qVec == nil {
			res.DegradedSemantic = true
		}
	}
	effectiveMode := modeReq
	if modeReq == core.KBSearchSemantic && qVec == nil {
		effectiveMode = core.KBSearchLexical
	} else if modeReq == core.KBSearchHybrid && qVec == nil {
		effectiveMode = core.KBSearchLexical
	}
	res.SearchModeUsed = effectiveMode

	embeddingModel := s.embeddingSpace()
	type candidate struct {
		record   core.KBRecord
		score    float64
		hasExact bool
		hasLex   bool
		hasSem   bool
		lexRank  int
		semRank  int
	}
	byID := make(map[uuid.UUID]*candidate, 64)

	err := store.WithReadOnlyIterativeScanTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
		if row, err := lookupRecordCode(ctx, q, tenant, query); err == nil {
			rec := toCoreRecordFromRow(row.GetKBRecordByIDRow)
			if rec.DeletedAt == nil && matchesMetadataFilters(rec.Metadata, req.MetadataFilters) &&
				matchesRecordFilters(rec, category, status, scopeDomain, excludeScopes, filterTags, req.UpdatedAfter, req.UpdatedBefore) {
				byID[row.RecordID] = &candidate{
					record:   rec,
					score:    1.0,
					hasExact: true,
				}
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		if effectiveMode == core.KBSearchHybrid || effectiveMode == core.KBSearchLexical {
			lexRows, err := q.SearchKBRecordsLexical(ctx, sqlcgen.SearchKBRecordsLexicalParams{
				QText:          query,
				TenantID:       tenant,
				CategorySlug:   category,
				Status:         status,
				ScopeDomain:    scopeDomain,
				ExcludeScopes:  excludeScopes,
				FilterTags:     filterTags,
				MetadataFilter: metadataFilter,
				UpdatedAfter:   updatedAfter,
				UpdatedBefore:  updatedBefore,
				MaxResults:     60,
			})
			if err != nil {
				return err
			}
			for i, r := range lexRows {
				rank := i + 1
				c, ok := byID[r.RecordID]
				if !ok {
					c = &candidate{record: toCoreRecordFromLexical(r)}
					byID[r.RecordID] = c
				}
				c.hasLex = true
				c.lexRank = rank
				c.score += 0.45 / (60.0 + float64(rank))
			}
		}

		if qVec != nil && (effectiveMode == core.KBSearchHybrid || effectiveMode == core.KBSearchSemantic) {
			semRows, err := q.SearchKBRecordsSemantic(ctx, sqlcgen.SearchKBRecordsSemanticParams{
				QVec:           *qVec,
				EmbeddingModel: embeddingModel,
				TenantID:       tenant,
				CategorySlug:   category,
				Status:         status,
				ScopeDomain:    scopeDomain,
				ExcludeScopes:  excludeScopes,
				FilterTags:     filterTags,
				MetadataFilter: metadataFilter,
				UpdatedAfter:   updatedAfter,
				UpdatedBefore:  updatedBefore,
				MaxResults:     60,
			})
			if err != nil {
				return err
			}
			for i, r := range semRows {
				rank := i + 1
				c, ok := byID[r.RecordID]
				if !ok {
					c = &candidate{record: toCoreRecordFromSemantic(r)}
					byID[r.RecordID] = c
				}
				c.hasSem = true
				c.semRank = rank
				c.score += 0.55 / (60.0 + float64(rank))
			}
		}
		return nil
	})
	if err != nil {
		res.LatencyMS = time.Since(start).Milliseconds()
		return res, err
	}

	hits := make([]core.KBSearchHit, 0, len(byID))
	for _, c := range byID {
		source := "lexical"
		switch {
		case c.hasExact:
			source = "code_exact"
		case c.hasLex && c.hasSem:
			source = "hybrid"
		case c.hasSem:
			source = "semantic"
		}
		hits = append(hits, makeSearchHit(c.record, c.score, source, query, req.IncludeBody))
	}

	sortHits(hits, sortBy)
	res.TotalCount = len(hits)
	if offset < len(hits) {
		end := min(len(hits), offset+limit)
		res.Items = hits[offset:end]
	}
	res.LatencyMS = time.Since(start).Milliseconds()
	return res, nil
}

func (s *Service) searchVector(ctx context.Context, query string) *pgvector.HalfVector {
	if s.embedder == nil || query == "" {
		return nil
	}
	embedCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	values, err := s.embedder.Embed(embedCtx, query)
	if err != nil || embedCtx.Err() != nil {
		return nil
	}
	return validateHalfVector(values)
}

func normalizeSearchMode(raw, query string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case core.KBSearchLexical:
		return core.KBSearchLexical
	case core.KBSearchSemantic:
		return core.KBSearchSemantic
	case core.KBSearchExactCode:
		return core.KBSearchExactCode
	case "", core.KBSearchHybrid:
		return core.KBSearchHybrid
	default:
		if query == "" {
			return "browse"
		}
		return core.KBSearchHybrid
	}
}

func normalizeSortBy(raw string, hasQuery bool) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "updated_desc":
		return "updated_desc"
	case "created_desc":
		return "created_desc"
	case "code_asc":
		return "code_asc"
	case "relevance", "":
		if hasQuery {
			return "relevance"
		}
		return "updated_desc"
	default:
		if hasQuery {
			return "relevance"
		}
		return "updated_desc"
	}
}

func sortHits(hits []core.KBSearchHit, sortBy string) {
	sort.SliceStable(hits, func(i, j int) bool {
		switch sortBy {
		case "updated_desc":
			if !hits[i].Record.UpdatedAt.Equal(hits[j].Record.UpdatedAt) {
				return hits[i].Record.UpdatedAt.After(hits[j].Record.UpdatedAt)
			}
		case "created_desc":
			if !hits[i].Record.CreatedAt.Equal(hits[j].Record.CreatedAt) {
				return hits[i].Record.CreatedAt.After(hits[j].Record.CreatedAt)
			}
		case "code_asc":
			if hits[i].Record.RecordCode != hits[j].Record.RecordCode {
				return hits[i].Record.RecordCode < hits[j].Record.RecordCode
			}
		default:
			if hits[i].Score != hits[j].Score {
				return hits[i].Score > hits[j].Score
			}
			if !hits[i].Record.UpdatedAt.Equal(hits[j].Record.UpdatedAt) {
				return hits[i].Record.UpdatedAt.After(hits[j].Record.UpdatedAt)
			}
		}
		return hits[i].Record.RecordCode < hits[j].Record.RecordCode
	})
}

func matchesRecordFilters(rec core.KBRecord, category, status, scope string, excludeScopes, filterTags []string, after, before *time.Time) bool {
	if category != "" && rec.CategorySlug != category {
		return false
	}
	if status != "" && rec.Status != status {
		return false
	}
	if scope != "" && rec.ScopeDomain != scope {
		return false
	}
	if slices.Contains(excludeScopes, rec.ScopeDomain) {
		return false
	}
	for _, t := range filterTags {
		if !slices.Contains(rec.Tags, t) {
			return false
		}
	}
	if after != nil && rec.UpdatedAt.Before(after.UTC()) {
		return false
	}
	if before != nil && rec.UpdatedAt.After(before.UTC()) {
		return false
	}
	return true
}

func excludedKBScopes(mode core.PersonaMode, hasWorkTools bool) []string {
	if hasWorkTools || strings.HasPrefix(string(mode), "work_") {
		return []string{"personal_life"}
	}
	return []string{}
}

func matchesDeletedMode(rec core.KBRecord, mode string) bool {
	switch mode {
	case core.KBDeletedModeAll:
		return true
	case core.KBDeletedModeOnlyDeleted:
		return rec.DeletedAt != nil
	default:
		return rec.DeletedAt == nil
	}
}

func matchesMetadataFilters(metadata json.RawMessage, filters map[string]string) bool {
	if len(filters) == 0 {
		return true
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(metadata, &fields); err != nil {
		return false
	}
	for key, want := range filters {
		var value *string
		if err := json.Unmarshal(fields[key], &value); err != nil || value == nil || *value != want {
			return false
		}
	}
	return true
}

func makeSearchHit(rec core.KBRecord, score float64, source, query string, includeBody bool) core.KBSearchHit {
	snippet := buildSnippet(rec, query)
	if !includeBody {
		rec.BodyMarkdown = ""
	}
	return core.KBSearchHit{Record: rec, Score: score, MatchSource: source, Snippet: snippet}
}

func buildSnippet(rec core.KBRecord, query string) string {
	text := strings.TrimSpace(rec.Summary)
	body := strings.Join(strings.Fields(rec.BodyMarkdown), " ")
	if query != "" && body != "" {
		lowerBody := strings.ToLower(body)
		for _, token := range extractQueryTerms(query) {
			if idx := strings.Index(lowerBody, token); idx >= 0 {
				return sliceAroundRuneIndex(body, utf8.RuneCountInString(lowerBody[:idx]), 180)
			}
		}
	}
	if text != "" {
		return truncateRunes(text, 180)
	}
	return truncateRunes(body, 180)
}

func extractQueryTerms(query string) []string {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}
	terms := []string{query}
	parts := strings.FieldsFunc(query, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '-' && r != '_'
	})
	for _, p := range parts {
		if utf8.RuneCountInString(p) >= 2 && !slices.Contains(terms, p) {
			terms = append(terms, p)
		}
	}
	return terms
}

func sliceAroundRuneIndex(s string, runePos, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	start := max(0, runePos-maxRunes/3)
	end := min(len(runes), start+maxRunes)
	if end-start < maxRunes && start > 0 {
		start = max(0, end-maxRunes)
	}
	prefix := ""
	suffix := ""
	if start > 0 {
		prefix = "…"
	}
	if end < len(runes) {
		suffix = "…"
	}
	return prefix + string(runes[start:end]) + suffix
}

func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}

func toCoreRecordFromBrowse(r sqlcgen.BrowseKBRecordsRow) core.KBRecord {
	return toCoreRecordFromRow(sqlcgen.GetKBRecordByIDRow{
		RecordID:        r.RecordID,
		TenantID:        r.TenantID,
		RecordCode:      r.RecordCode,
		CategorySlug:    r.CategorySlug,
		Title:           r.Title,
		Summary:         r.Summary,
		BodyMarkdown:    r.BodyMarkdown,
		Tags:            r.Tags,
		Status:          r.Status,
		ScopeDomain:     r.ScopeDomain,
		SourceActor:     r.SourceActor,
		SourceTrustTier: r.SourceTrustTier,
		CurrentVersion:  r.CurrentVersion,
		Metadata:        r.Metadata,
		EmbeddingModel:  r.EmbeddingModel,
		HasEmbedding:    r.HasEmbedding,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
		DeletedAt:       r.DeletedAt,
	})
}

func toCoreRecordFromLexical(r sqlcgen.SearchKBRecordsLexicalRow) core.KBRecord {
	return toCoreRecordFromRow(sqlcgen.GetKBRecordByIDRow{
		RecordID:        r.RecordID,
		TenantID:        r.TenantID,
		RecordCode:      r.RecordCode,
		CategorySlug:    r.CategorySlug,
		Title:           r.Title,
		Summary:         r.Summary,
		BodyMarkdown:    r.BodyMarkdown,
		Tags:            r.Tags,
		Status:          r.Status,
		ScopeDomain:     r.ScopeDomain,
		SourceActor:     r.SourceActor,
		SourceTrustTier: r.SourceTrustTier,
		CurrentVersion:  r.CurrentVersion,
		Metadata:        r.Metadata,
		EmbeddingModel:  r.EmbeddingModel,
		HasEmbedding:    r.HasEmbedding,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
		DeletedAt:       r.DeletedAt,
	})
}

func toCoreRecordFromSemantic(r sqlcgen.SearchKBRecordsSemanticRow) core.KBRecord {
	return toCoreRecordFromRow(sqlcgen.GetKBRecordByIDRow{
		RecordID:        r.RecordID,
		TenantID:        r.TenantID,
		RecordCode:      r.RecordCode,
		CategorySlug:    r.CategorySlug,
		Title:           r.Title,
		Summary:         r.Summary,
		BodyMarkdown:    r.BodyMarkdown,
		Tags:            r.Tags,
		Status:          r.Status,
		ScopeDomain:     r.ScopeDomain,
		SourceActor:     r.SourceActor,
		SourceTrustTier: r.SourceTrustTier,
		CurrentVersion:  r.CurrentVersion,
		Metadata:        r.Metadata,
		EmbeddingModel:  r.EmbeddingModel,
		HasEmbedding:    r.HasEmbedding,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
		DeletedAt:       r.DeletedAt,
	})
}

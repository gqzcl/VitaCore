package kb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

const (
	kbEmbeddingDim       = 1024
	defaultEmbeddingName = "bge-m3-int8"
)

var (
	errDBUnavailable    = errors.New("knowledge base database is unavailable")
	ErrAdminRequired    = errors.New("human admin privileges (TrustUserExplicit) are required for this operation")
	ErrIncognitoBlocked = errors.New("knowledge archive access is blocked in incognito mode")
	ErrScopeRestricted  = errors.New("knowledge archive record is restricted in the current work mode")
	slugPattern         = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	prefixPattern       = regexp.MustCompile(`^[A-Z0-9]{2,8}$`)
	codePattern         = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{1,31}$`)
)

func requireHumanAdmin(tier core.TrustTier) error {
	if tier != core.TrustUserExplicit {
		return ErrAdminRequired
	}
	return nil
}

type defaultCategorySeed struct {
	slug        string
	codePrefix  string
	name        string
	description string
}

var defaultCategorySeeds = []defaultCategorySeed{
	{"tech", "TECH", "技术资料", "架构设计、踩坑总结、技术笔记与工具手册"},
	{"projects", "PROJ", "项目档案", "项目背景、里程碑、关键决策与复盘记录"},
	{"sop", "SOP", "操作规程", "标准流程、指令清单、部署与排障手册"},
	{"events", "EVNT", "事件记录", "重要事件、会议纪要与时间线记录"},
	{"people", "PERS", "人物档案", "联系人、协作者、角色背景与沟通备忘"},
	{"notes", "NOTE", "通用笔记", "灵感想法、读书摘录与其他未归类档案"},
}

// Service implements KnowledgeBaseService backed by PostgreSQL 18.
type Service struct {
	pool     *pgxpool.Pool
	embedder core.VectorEmbedder
	defense  memory.Defense
	tenantID string
}

var _ core.KnowledgeBaseService = (*Service)(nil)

// NewService constructs a KnowledgeBase service.
func NewService(pool *pgxpool.Pool, embedder core.VectorEmbedder, tenantID string) *Service {
	if strings.TrimSpace(tenantID) == "" {
		tenantID = core.DefaultTenantID
	}
	return &Service{
		pool:     pool,
		embedder: embedder,
		defense:  memory.Defense{},
		tenantID: tenantID,
	}
}

func (s *Service) tenant(override string) string {
	if t := strings.TrimSpace(override); t != "" {
		return t
	}
	if s.tenantID != "" {
		return s.tenantID
	}
	return core.DefaultTenantID
}

func (s *Service) embeddingSpace() string {
	if s.embedder != nil {
		if space := strings.TrimSpace(s.embedder.EmbeddingSpace()); space != "" {
			return space
		}
	}
	return defaultEmbeddingName
}

func (s *Service) ensureDefaultCategories(ctx context.Context, tx pgx.Tx, tenant string) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM kb_categories WHERE tenant_id = $1)`, tenant).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	for _, seed := range defaultCategorySeeds {
		if _, err := tx.Exec(ctx, `
			INSERT INTO kb_categories (tenant_id, slug, code_prefix, name, description)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT DO NOTHING`, tenant, seed.slug, seed.codePrefix, seed.name, seed.description); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) ListTaxonomy(ctx context.Context, tenantID string, tagLimit int, workIsolated bool) (core.KBTaxonomyResult, error) {
	if s.pool == nil {
		return core.KBTaxonomyResult{}, errDBUnavailable
	}
	tenant := s.tenant(tenantID)
	if tagLimit <= 0 {
		tagLimit = 30
	}
	tagLimit = min(tagLimit, 100)

	var result core.KBTaxonomyResult
	result.TenantID = tenant
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := s.ensureDefaultCategories(ctx, tx, tenant); err != nil {
			return err
		}
		var err error
		excluded := excludedKBScopes("", workIsolated)
		result.Categories, err = listCoreCategories(ctx, q, tenant, excluded)
		if err != nil {
			return err
		}
		tagRows, err := q.ListKBTopTags(ctx, sqlcgen.ListKBTopTagsParams{
			TenantID: tenant,
			MaxTags:  int32(tagLimit), ExcludeScopes: excluded,
		})
		if err != nil {
			return err
		}
		result.TopTags = make([]core.KBTagCount, 0, len(tagRows))
		for _, t := range tagRows {
			result.TopTags = append(result.TopTags, core.KBTagCount{
				Tag:   t.Tag,
				Count: t.UsageCount,
			})
		}
		return nil
	})
	return result, err
}

func (s *Service) UpsertCategory(ctx context.Context, in core.KBCategoryUpsertInput) (core.KBCategory, error) {
	if err := requireHumanAdmin(in.TrustTier); err != nil {
		return core.KBCategory{}, err
	}
	if s.pool == nil {
		return core.KBCategory{}, errDBUnavailable
	}
	params, err := s.categoryParams(in)
	if err != nil {
		return core.KBCategory{}, err
	}
	var out core.KBCategory
	err = store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := s.ensureDefaultCategories(ctx, tx, params.TenantID); err != nil {
			return err
		}
		row, err := q.UpsertKBCategory(ctx, params)
		if err != nil {
			return err
		}
		out, err = toCoreCategory(row, 0)
		return err
	})
	return out, err
}

func (s *Service) categoryParams(in core.KBCategoryUpsertInput) (sqlcgen.UpsertKBCategoryParams, error) {
	slug := strings.ToLower(strings.TrimSpace(in.Slug))
	if !slugPattern.MatchString(slug) {
		return sqlcgen.UpsertKBCategoryParams{}, fmt.Errorf("invalid category slug %q (must match ^[a-z0-9][a-z0-9_-]{0,31}$)", in.Slug)
	}
	prefix := strings.ToUpper(strings.TrimSpace(in.CodePrefix))
	if prefix == "" {
		prefix = strings.ToUpper(strings.NewReplacer("-", "", "_", "").Replace(slug))
		if len(prefix) > 6 {
			prefix = prefix[:6]
		}
	}
	if !prefixPattern.MatchString(prefix) {
		return sqlcgen.UpsertKBCategoryParams{}, fmt.Errorf("invalid code_prefix %q (must match ^[A-Z0-9]{2,8}$)", prefix)
	}
	name, _ := s.defense.CleanText(strings.TrimSpace(in.Name))
	if name == "" {
		return sqlcgen.UpsertKBCategoryParams{}, errors.New("category name must not be blank")
	}
	desc, _ := s.defense.CleanText(strings.TrimSpace(in.Description))

	fields, err := marshalFieldSchema(in.FieldSchema)
	if err != nil {
		return sqlcgen.UpsertKBCategoryParams{}, err
	}
	policy := strings.ToLower(strings.TrimSpace(in.AgentWritePolicy))
	switch policy {
	case "":
		policy = core.KBPolicyDirect
	case core.KBPolicyDirect, core.KBPolicyPendingReview:
	default:
		return sqlcgen.UpsertKBCategoryParams{}, fmt.Errorf("invalid agent_write_policy %q", in.AgentWritePolicy)
	}
	return sqlcgen.UpsertKBCategoryParams{
		TenantID: s.tenant(in.TenantID), Slug: slug, CodePrefix: prefix, Name: name,
		Description: desc, FieldSchema: fields, AgentWritePolicy: policy,
	}, nil
}

func marshalFieldSchema(schema []core.KBFieldSchema) ([]byte, error) {
	fields := make([]core.KBFieldSchema, 0, len(schema))
	seen := make(map[string]bool, len(schema))
	for _, field := range schema {
		field.Key = strings.TrimSpace(field.Key)
		if field.Key == "" || !utf8.ValidString(field.Key) || strings.ContainsFunc(field.Key, unicode.IsControl) {
			return nil, fmt.Errorf("invalid field_schema key %q", field.Key)
		}
		if seen[field.Key] {
			return nil, fmt.Errorf("duplicate field_schema key %q", field.Key)
		}
		seen[field.Key] = true
		switch field.Type {
		case "text", "enum", "url", "date", "number":
		default:
			return nil, fmt.Errorf("invalid field_schema type %q for %q", field.Type, field.Key)
		}
		fields = append(fields, field)
	}
	return json.Marshal(fields)
}

func listCoreCategories(ctx context.Context, q *sqlcgen.Queries, tenant string, excluded []string) ([]core.KBCategory, error) {
	rows, err := q.ListKBCategories(ctx, sqlcgen.ListKBCategoriesParams{TenantID: tenant, ExcludeScopes: excluded})
	if err != nil {
		return nil, err
	}
	categories := make([]core.KBCategory, 0, len(rows))
	for _, row := range rows {
		category, err := toCoreCategory(sqlcgen.KbCategory{
			CategoryID: row.CategoryID, Slug: row.Slug, CodePrefix: row.CodePrefix,
			Name: row.Name, Description: row.Description, FieldSchema: row.FieldSchema,
			AgentWritePolicy: row.AgentWritePolicy, NextSeq: row.NextSeq,
			CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		}, row.RecordCount)
		if err != nil {
			return nil, err
		}
		categories = append(categories, category)
	}
	return categories, nil
}

func toCoreCategory(row sqlcgen.KbCategory, count int32) (core.KBCategory, error) {
	fields := []core.KBFieldSchema{}
	if len(row.FieldSchema) > 0 {
		if err := json.Unmarshal(row.FieldSchema, &fields); err != nil {
			return core.KBCategory{}, fmt.Errorf("decode field_schema for %q: %w", row.Slug, err)
		}
		if fields == nil {
			fields = []core.KBFieldSchema{}
		}
	}
	policy := row.AgentWritePolicy
	if policy == "" {
		policy = core.KBPolicyDirect
	}
	return core.KBCategory{
		CategoryID: row.CategoryID.String(), Slug: row.Slug, CodePrefix: row.CodePrefix,
		Name: row.Name, Description: row.Description, FieldSchema: fields, AgentWritePolicy: policy,
		NextSeq: row.NextSeq, RecordCount: count, CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time,
	}, nil
}

func (s *Service) prepareCreate(in core.KBCreateRecordInput) (core.KBCreateRecordInput, int, error) {
	title, red1 := s.defense.CleanText(strings.TrimSpace(in.Title))
	if strings.TrimSpace(title) == "" {
		return in, 0, errors.New("title must not be blank")
	}
	body, red2 := s.defense.CleanText(strings.TrimSpace(in.BodyMarkdown))
	if !memory.HasStandaloneContent(body) {
		return in, 0, errors.New("body_markdown must not be blank or just a link")
	}
	summary, red3 := s.defense.CleanText(strings.TrimSpace(in.Summary))
	changeNote, red4 := s.defense.CleanText(strings.TrimSpace(in.ChangeNote))
	if changeNote == "" {
		changeNote = "初始创建"
	}

	category := strings.ToLower(strings.TrimSpace(in.CategorySlug))
	if category == "" {
		category = "notes"
	}
	if !slugPattern.MatchString(category) {
		return in, 0, fmt.Errorf("invalid category_slug %q", category)
	}

	status, err := normalizeStatus(in.Status, core.KBStatusActive)
	if err != nil {
		return in, 0, err
	}
	scopeDomain := normalizeScope(in.ScopeDomain, "knowledge")
	tags, red5 := normalizeTags(s.defense, in.Tags)
	metaBytes, red6, err := cleanMetadataJSON(s.defense, in.Metadata)
	if err != nil {
		return in, 0, err
	}

	manualCode := strings.ToUpper(strings.TrimSpace(in.RecordCode))
	if manualCode != "" && !codePattern.MatchString(manualCode) {
		return in, 0, fmt.Errorf("invalid record_code %q (must match ^[A-Z0-9][A-Z0-9_-]{1,31}$)", manualCode)
	}

	actor, _ := s.defense.CleanText(strings.TrimSpace(in.EditorActor))
	if actor == "" {
		actor = defaultActorForTier(in.TrustTier)
	}

	in.Title, in.Summary, in.BodyMarkdown = title, summary, body
	in.CategorySlug, in.RecordCode = category, manualCode
	in.Status, in.ScopeDomain, in.Tags, in.Metadata = status, scopeDomain, tags, metaBytes
	in.ChangeNote, in.EditorActor = changeNote, actor
	in.RelatedCodes, err = normalizeRelatedCodes(in.RelatedCodes)
	return in, red1 + red2 + red3 + red4 + red5 + red6, err
}

func normalizeRelatedCodes(refs []string) ([]string, error) {
	cleaned := make([]string, 0, len(refs))
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		if !codePattern.MatchString(strings.ToUpper(ref)) {
			if _, err := uuid.Parse(ref); err != nil {
				return nil, fmt.Errorf("invalid related record reference %q", ref)
			}
		}
		cleaned = append(cleaned, ref)
	}
	return cleaned, nil
}

func (s *Service) CreateRecord(ctx context.Context, in core.KBCreateRecordInput) (core.KBRecordWriteResult, error) {
	return s.createRecord(ctx, in, false)
}

func (s *Service) createRecord(ctx context.Context, in core.KBCreateRecordInput, deferLinks bool) (core.KBRecordWriteResult, error) {
	if in.ActiveMode == core.ModeIncognito {
		return core.KBRecordWriteResult{}, ErrIncognitoBlocked
	}
	if s.pool == nil {
		return core.KBRecordWriteResult{}, errDBUnavailable
	}
	prepared, redactions, err := s.prepareCreate(in)
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	prepared.TenantID = s.tenant(in.TenantID)

	var result core.KBRecordWriteResult
	err = s.withWriteEmbedding(ctx, func(tx pgx.Tx, q *sqlcgen.Queries, embedding writeEmbedding) error {
		var err error
		result, err = s.createRecordTx(ctx, tx, q, prepared, embedding, deferLinks)
		return err
	})
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	result.RedactedSecrets = redactions
	return result, nil
}

func (s *Service) createRecordTx(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, in core.KBCreateRecordInput, embedding writeEmbedding, deferLinks bool) (core.KBRecordWriteResult, error) {
	if err := scopeAccessError(in.ActiveMode, in.HasWorkTools, in.ScopeDomain); err != nil {
		return core.KBRecordWriteResult{}, err
	}
	if err := s.ensureDefaultCategories(ctx, tx, in.TenantID); err != nil {
		return core.KBRecordWriteResult{}, err
	}

	categories := map[string]struct{}{in.CategorySlug: {}}
	var peerIDs []uuid.UUID
	// Imports resolve links in a second pass so forward references and code
	// remapping work. That path requires human admin privileges.
	if !deferLinks {
		var peerCodes []string
		seenRefs := make(map[string]bool)
		seenPeers := make(map[uuid.UUID]bool)
		for _, ref := range in.RelatedCodes {
			key := strings.ToUpper(strings.TrimSpace(ref))
			if key == "" || seenRefs[key] {
				continue
			}
			seenRefs[key] = true
			peer, err := lockLinkRecord(ctx, tx, q, in.TenantID, ref)
			if err != nil {
				return core.KBRecordWriteResult{}, fmt.Errorf("related record %q: %w", ref, err)
			}
			if seenPeers[peer.RecordID] {
				continue
			}
			if err := scopeAccessError(in.ActiveMode, in.HasWorkTools, peer.ScopeDomain); err != nil {
				return core.KBRecordWriteResult{}, err
			}
			seenPeers[peer.RecordID] = true
			peerIDs = append(peerIDs, peer.RecordID)
			peerCodes = append(peerCodes, peer.RecordCode)
			if in.TrustTier != core.TrustUserExplicit {
				categories[peer.CategorySlug] = struct{}{}
			}
		}
		in.RelatedCodes = peerCodes
	}
	pending := false
	// Auto-generated codes need a stronger lock on the source category.
	// Use the same lock order for creates that link across categories.
	for _, slug := range slices.Sorted(maps.Keys(categories)) {
		policy, err := categoryWritePolicy(ctx, tx, in.TenantID, slug, slug == in.CategorySlug && in.RecordCode == "")
		if err != nil {
			return core.KBRecordWriteResult{}, err
		}
		pending = pending || needsReview(policy, in.TrustTier)
	}
	if in.RecordCode != "" {
		if _, err := lookupRecordCode(ctx, q, in.TenantID, in.RecordCode); err == nil {
			return core.KBRecordWriteResult{}, fmt.Errorf("record code %q is already in use", in.RecordCode)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return core.KBRecordWriteResult{}, err
		}
	}
	if pending {
		id, err := stageProposal(ctx, q, sqlcgen.InsertKBWriteProposalParams{
			TenantID: in.TenantID, ActionType: "create", TargetRecordCode: in.RecordCode,
			CategorySlug: in.CategorySlug, ChangeNote: in.ChangeNote, ProposerActor: in.EditorActor,
			SourceTrustTier: normalizeTrustTier(in.TrustTier),
		}, in)
		return core.KBRecordWriteResult{PendingReview: true, StagedProposalID: id}, err
	}

	vec, err := embedding.forText(buildEmbedText(in.RecordCode, in.Title, in.Summary, in.BodyMarkdown))
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	code := in.RecordCode
	if code == "" {
		code, err = allocateRecordCode(ctx, q, in.TenantID, in.CategorySlug)
		if err != nil {
			return core.KBRecordWriteResult{}, err
		}
	}
	tier := normalizeTrustTier(in.TrustTier)
	inserted, err := q.InsertKBRecord(ctx, sqlcgen.InsertKBRecordParams{
		TenantID: in.TenantID, RecordCode: code, CategorySlug: in.CategorySlug,
		Title: in.Title, Summary: in.Summary, BodyMarkdown: in.BodyMarkdown, Tags: in.Tags,
		Status: in.Status, ScopeDomain: in.ScopeDomain, Metadata: in.Metadata,
		SourceActor: in.EditorActor, SourceTrustTier: tier, CurrentVersion: 1,
		EmbeddingModel: embedding.model, EmbeddingDim: kbEmbeddingDim, Embedding: vec,
	})
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	if _, err := q.InsertKBRecordVersion(ctx, sqlcgen.InsertKBRecordVersionParams{
		TenantID: in.TenantID, RecordID: inserted.RecordID, VersionNo: 1, CategorySlug: in.CategorySlug,
		Title: in.Title, Summary: in.Summary, BodyMarkdown: in.BodyMarkdown, Tags: in.Tags,
		Status: in.Status, ScopeDomain: in.ScopeDomain, Metadata: in.Metadata,
		ChangeNote: in.ChangeNote, EditorActor: in.EditorActor, SourceTrustTier: tier,
	}); err != nil {
		return core.KBRecordWriteResult{}, err
	}

	result := core.KBRecordWriteResult{
		Record: toCoreRecordFromRow(sqlcgen.GetKBRecordByIDRow(inserted)), Embedded: vec != nil,
	}
	for _, peerID := range peerIDs {
		if err := upsertRelatedLink(ctx, q, in.TenantID, inserted.RecordID, peerID); err != nil {
			return core.KBRecordWriteResult{}, err
		}
		result.LinksCreated++
	}
	return result, nil
}

func (s *Service) UpdateRecord(ctx context.Context, in core.KBUpdateRecordInput) (core.KBRecordWriteResult, error) {
	return s.updateRecord(ctx, in, nil)
}

func (s *Service) updateRecord(ctx context.Context, in core.KBUpdateRecordInput, relatedCodes []string) (core.KBRecordWriteResult, error) {
	if in.ActiveMode == core.ModeIncognito {
		return core.KBRecordWriteResult{}, ErrIncognitoBlocked
	}
	if s.pool == nil {
		return core.KBRecordWriteResult{}, errDBUnavailable
	}
	in.TenantID = s.tenant(in.TenantID)
	ref := recordRef(in.RecordID, in.RecordCode)
	if ref == "" {
		return core.KBRecordWriteResult{}, errors.New("record_id or record_code is required")
	}
	// Pin the identity across retries, including when the record code changes.
	row, err := resolveRecordReadOnly(ctx, sqlcgen.New(s.pool), in.TenantID, ref)
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	in.RecordID, in.RecordCode = row.RecordID.String(), row.RecordCode
	var result core.KBRecordWriteResult
	err = s.withWriteEmbedding(ctx, func(tx pgx.Tx, q *sqlcgen.Queries, embedding writeEmbedding) error {
		var err error
		result, err = s.updateRecordTx(ctx, tx, q, in, embedding, relatedCodes)
		return err
	})
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	return result, nil
}

func (s *Service) updateRecordTx(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, in core.KBUpdateRecordInput, embedding writeEmbedding, relatedCodes []string) (core.KBRecordWriteResult, error) {
	cur, err := lockRecord(ctx, q, in.TenantID, recordRef(in.RecordID, in.RecordCode))
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	if err := scopeAccessError(in.ActiveMode, in.HasWorkTools, cur.ScopeDomain); err != nil {
		return core.KBRecordWriteResult{}, err
	}
	if err := ensureActive(cur.DeletedAt); err != nil {
		return core.KBRecordWriteResult{}, err
	}
	if in.ExpectedVersion != nil && cur.CurrentVersion != *in.ExpectedVersion {
		return core.KBRecordWriteResult{}, fmt.Errorf("version conflict: expected v%d, current is v%d. Read the latest record and merge your changes before retrying", *in.ExpectedVersion, cur.CurrentVersion)
	}
	merged, redactions, err := s.mergeUpdateFields(cur, in)
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	if err := scopeAccessError(in.ActiveMode, in.HasWorkTools, merged.scopeDomain); err != nil {
		return core.KBRecordWriteResult{}, err
	}
	policy, err := categoryWritePolicy(ctx, tx, in.TenantID, merged.category, false)
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	pending := needsReview(policy, in.TrustTier)
	if cur.CategorySlug != merged.category && in.TrustTier != core.TrustUserExplicit {
		sourcePolicy, err := categoryWritePolicy(ctx, tx, in.TenantID, cur.CategorySlug, false)
		if err != nil {
			return core.KBRecordWriteResult{}, err
		}
		pending = pending || needsReview(sourcePolicy, in.TrustTier)
	}
	actor, _ := s.defense.CleanText(strings.TrimSpace(in.EditorActor))
	if actor == "" {
		actor = defaultActorForTier(in.TrustTier)
	}
	tier := normalizeTrustTier(in.TrustTier)
	if pending {
		payload := in
		payload.RecordID, payload.RecordCode = cur.RecordID.String(), cur.RecordCode
		payload.ChangeNote, payload.EditorActor = merged.changeNote, actor
		payload.ExpectedVersion = &cur.CurrentVersion
		sanitizeProposedUpdate(&payload, merged)
		id, err := stageProposal(ctx, q, sqlcgen.InsertKBWriteProposalParams{
			TenantID: in.TenantID, ActionType: "update",
			TargetRecordID: pgtype.UUID{Bytes: cur.RecordID, Valid: true}, TargetRecordCode: cur.RecordCode,
			CategorySlug: merged.category, ChangeNote: merged.changeNote, ProposerActor: actor, SourceTrustTier: tier,
		}, proposedUpdate{KBUpdateRecordInput: payload, RelatedCodes: relatedCodes})
		return core.KBRecordWriteResult{
			RedactedSecrets: redactions, PendingReview: true, StagedProposalID: id,
		}, err
	}

	vec, err := embedding.forText(buildEmbedText(cur.RecordCode, merged.title, merged.summary, merged.body))
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	version := cur.CurrentVersion + 1
	updated, err := q.UpdateKBRecord(ctx, sqlcgen.UpdateKBRecordParams{
		TenantID: in.TenantID, RecordID: cur.RecordID, CategorySlug: merged.category,
		Title: merged.title, Summary: merged.summary, BodyMarkdown: merged.body, Tags: merged.tags,
		Status: merged.status, ScopeDomain: merged.scopeDomain, Metadata: merged.metadata,
		SourceActor: actor, SourceTrustTier: tier, CurrentVersion: version,
		EmbeddingModel: embedding.model, EmbeddingDim: kbEmbeddingDim, Embedding: vec,
	})
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	if _, err := q.InsertKBRecordVersion(ctx, sqlcgen.InsertKBRecordVersionParams{
		TenantID: in.TenantID, RecordID: cur.RecordID, VersionNo: version, CategorySlug: merged.category,
		Title: merged.title, Summary: merged.summary, BodyMarkdown: merged.body, Tags: merged.tags,
		Status: merged.status, ScopeDomain: merged.scopeDomain, Metadata: merged.metadata,
		ChangeNote: merged.changeNote, EditorActor: actor, SourceTrustTier: tier,
	}); err != nil {
		return core.KBRecordWriteResult{}, err
	}
	return core.KBRecordWriteResult{
		Record: toCoreRecordFromUpdate(updated), RedactedSecrets: redactions, Embedded: vec != nil,
	}, nil
}

// Match against the actual text from the locked row. If a concurrent edit
// changed it, roll back before generating a fresh embedding.
type writeEmbedding struct {
	model string
	ready bool
	text  string
	vec   *pgvector.HalfVector
}

type embeddingRequired struct{ text string }

func (e *embeddingRequired) Error() string {
	return "record embedding must be prepared outside the transaction"
}

func (e writeEmbedding) forText(text string) (*pgvector.HalfVector, error) {
	if e.ready && (e.text == "" || e.text == text) {
		return e.vec, nil
	}
	return nil, &embeddingRequired{text: text}
}

func (s *Service) withWriteEmbedding(ctx context.Context, write func(pgx.Tx, *sqlcgen.Queries, writeEmbedding) error) error {
	embedding := writeEmbedding{model: s.embeddingSpace(), ready: s.embedder == nil}
	for attempt := 0; attempt < 4; attempt++ {
		err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
			return write(tx, q, embedding)
		})
		var required *embeddingRequired
		if !errors.As(err, &required) {
			return err
		}
		if attempt == 3 {
			break
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		embedding.text = required.text
		embedding.vec = s.computeVector(ctx, required.text)
		embedding.ready = true
	}
	return errors.New("record changed repeatedly during embedding preparation")
}

func categoryWritePolicy(ctx context.Context, tx pgx.Tx, tenant, slug string, forUpdate bool) (string, error) {
	query := `SELECT agent_write_policy FROM kb_categories WHERE tenant_id = $1 AND slug = $2 FOR SHARE`
	if forUpdate {
		// Take the write lock up front for callers that also update the
		// category row, so they never need to upgrade a shared lock.
		query = `SELECT agent_write_policy FROM kb_categories WHERE tenant_id = $1 AND slug = $2 FOR NO KEY UPDATE`
	}
	var policy string
	err := tx.QueryRow(ctx, query, tenant, slug).Scan(&policy)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("category %q does not exist: %w", slug, err)
	}
	return policy, err
}

func needsReview(policy string, tier core.TrustTier) bool {
	return policy == core.KBPolicyPendingReview && tier != core.TrustUserExplicit
}

func allocateRecordCode(ctx context.Context, q *sqlcgen.Queries, tenant, category string) (string, error) {
	for {
		seq, err := q.AllocateKBCategorySeq(ctx, sqlcgen.AllocateKBCategorySeqParams{TenantID: tenant, Slug: category})
		if err != nil {
			return "", fmt.Errorf("allocate code sequence: %w", err)
		}
		code := fmt.Sprintf("%s-%04d", seq.CodePrefix, seq.AllocatedSeq)
		if _, err := lookupRecordCode(ctx, q, tenant, code); errors.Is(err, pgx.ErrNoRows) {
			return code, nil
		} else if err != nil {
			return "", err
		}
	}
}

func addRecordLinks(ctx context.Context, q *sqlcgen.Queries, tenant string, srcID uuid.UUID, codes []string) (int, error) {
	count := 0
	for _, code := range codes {
		peer, err := resolveRecordReadOnly(ctx, q, tenant, code)
		if err != nil {
			return 0, fmt.Errorf("related record %q: %w", code, err)
		}
		if peer.RecordID == srcID {
			continue
		}
		if err := upsertRelatedLink(ctx, q, tenant, srcID, peer.RecordID); err != nil {
			return 0, err
		}
		count++
	}
	return count, nil
}

func upsertRelatedLink(ctx context.Context, q *sqlcgen.Queries, tenant string, srcID, dstID uuid.UUID) error {
	_, err := q.UpsertKBRecordLink(ctx, sqlcgen.UpsertKBRecordLinkParams{
		TenantID: tenant, SrcRecordID: srcID, DstRecordID: dstID, RelationType: core.KBRelRelated,
	})
	return err
}

func (s *Service) GetRecord(ctx context.Context, req core.KBGetRecordRequest) (core.KBRecordDetail, error) {
	if req.ActiveMode == core.ModeIncognito {
		return core.KBRecordDetail{}, ErrIncognitoBlocked
	}
	if s.pool == nil {
		return core.KBRecordDetail{}, errDBUnavailable
	}
	tenant := s.tenant(req.TenantID)
	ref := strings.TrimSpace(req.Ref)
	if ref == "" {
		return core.KBRecordDetail{}, errors.New("record_id or record_code is required")
	}
	var detail core.KBRecordDetail
	excludeScopes := excludedKBScopes(req.ActiveMode, req.HasWorkTools)
	err := s.withReadSnapshot(ctx, func(_ pgx.Tx, q *sqlcgen.Queries) error {
		row, err := lookupRecord(ctx, q, tenant, ref)
		if err != nil {
			return err
		}
		if err := scopeAccessError(req.ActiveMode, req.HasWorkTools, row.ScopeDomain); err != nil {
			return err
		}
		detail, err = getRecordDetail(ctx, q, tenant, ref, req.IncludeLinks, req.IncludeVersions, excludeScopes)
		return err
	})
	if err != nil {
		return core.KBRecordDetail{}, err
	}
	return detail, nil
}

func getRecordDetail(ctx context.Context, q *sqlcgen.Queries, tenant, ref string, includeLinks, includeVersions bool, excludeScopes []string) (core.KBRecordDetail, error) {
	row, err := lookupRecord(ctx, q, tenant, ref)
	if err != nil {
		return core.KBRecordDetail{}, err
	}
	if err := ensureActive(row.DeletedAt); err != nil {
		return core.KBRecordDetail{}, err
	}
	detail := core.KBRecordDetail{
		Record:         toCoreRecordFromRow(row.GetKBRecordByIDRow),
		RedirectedFrom: row.redirectedFrom,
		OutgoingLinks:  []core.KBRecordLink{},
		IncomingLinks:  []core.KBRecordLink{},
	}
	detail.Entries, err = listCoreEntries(ctx, q, tenant, row.RecordID)
	if err != nil {
		return core.KBRecordDetail{}, err
	}
	detail.CodeAliases, err = q.ListKBCodeAliasesForRecord(ctx, sqlcgen.ListKBCodeAliasesForRecordParams{
		TenantID: tenant, RecordID: row.RecordID,
	})
	if err != nil {
		return core.KBRecordDetail{}, err
	}
	if includeLinks {
		detail.OutgoingLinks, err = listOutgoingLinks(ctx, q, tenant, row.RecordID, excludeScopes)
		if err != nil {
			return core.KBRecordDetail{}, err
		}
		inRows, err := q.ListKBIncomingLinks(ctx, sqlcgen.ListKBIncomingLinksParams{
			TenantID: tenant, DstRecordID: row.RecordID, ExcludeScopes: excludeScopes,
		})
		if err != nil {
			return core.KBRecordDetail{}, err
		}
		for _, l := range inRows {
			detail.IncomingLinks = append(detail.IncomingLinks, core.KBRecordLink{
				LinkID:           l.LinkID.String(),
				Direction:        "incoming",
				RelationType:     l.RelationType,
				Note:             l.Note,
				PeerRecordID:     l.PeerRecordID.String(),
				PeerRecordCode:   l.PeerRecordCode,
				PeerTitle:        l.PeerTitle,
				PeerCategorySlug: l.PeerCategorySlug,
				PeerStatus:       l.PeerStatus,
				CreatedAt:        l.CreatedAt.Time,
			})
		}
	}
	if includeVersions {
		verRows, err := q.ListKBRecordVersions(ctx, sqlcgen.ListKBRecordVersionsParams{
			TenantID: tenant,
			RecordID: row.RecordID,
		})
		if err != nil {
			return core.KBRecordDetail{}, err
		}
		detail.Versions = make([]core.KBRecordVersion, 0, len(verRows))
		for _, v := range verRows {
			if slices.Contains(excludeScopes, v.ScopeDomain) {
				continue
			}
			detail.Versions = append(detail.Versions, toCoreVersion(v))
		}
	}
	return detail, nil
}

func (s *Service) RecordHistory(ctx context.Context, req core.KBRecordHistoryRequest) (core.KBRecordHistoryResult, error) {
	if req.ActiveMode == core.ModeIncognito {
		return core.KBRecordHistoryResult{}, ErrIncognitoBlocked
	}
	if s.pool == nil {
		return core.KBRecordHistoryResult{}, errDBUnavailable
	}
	tenant := s.tenant(req.TenantID)
	ref := strings.TrimSpace(req.RecordID)
	if ref == "" {
		ref = strings.TrimSpace(req.RecordCode)
	}
	if ref == "" {
		return core.KBRecordHistoryResult{}, errors.New("record_id or record_code is required")
	}

	var rec resolvedRecord
	var verRows []sqlcgen.KbRecordVersion
	err := s.withReadSnapshot(ctx, func(_ pgx.Tx, q *sqlcgen.Queries) error {
		var err error
		rec, err = lookupRecord(ctx, q, tenant, ref)
		if err != nil {
			return err
		}
		if err := scopeAccessError(req.ActiveMode, req.HasWorkTools, rec.ScopeDomain); err != nil {
			return err
		}
		if err := ensureActive(rec.DeletedAt); err != nil {
			return err
		}
		verRows, err = q.ListKBRecordVersions(ctx, sqlcgen.ListKBRecordVersionsParams{
			TenantID: tenant, RecordID: rec.RecordID,
		})
		return err
	})
	if err != nil {
		return core.KBRecordHistoryResult{}, err
	}

	excludeScopes := excludedKBScopes(req.ActiveMode, req.HasWorkTools)
	versions := make([]core.KBRecordVersion, 0, len(verRows))
	byNo := make(map[int32]core.KBRecordVersion, len(verRows))
	for _, v := range verRows {
		if slices.Contains(excludeScopes, v.ScopeDomain) {
			continue
		}
		cv := toCoreVersion(v)
		versions = append(versions, cv)
		byNo[cv.VersionNo] = cv
	}

	res := core.KBRecordHistoryResult{
		RecordID:       rec.RecordID.String(),
		RecordCode:     rec.RecordCode,
		CurrentVersion: rec.CurrentVersion,
		Versions:       versions,
	}

	fromVer, toVer := req.CompareFromVersion, req.CompareToVersion
	if fromVer == 0 && toVer == 0 && len(versions) >= 2 {
		toVer = versions[0].VersionNo
		fromVer = versions[1].VersionNo
	} else if fromVer > 0 && toVer == 0 && len(versions) > 0 {
		toVer = versions[0].VersionNo
	}

	for _, version := range []int32{fromVer, toVer} {
		if _, ok := byNo[version]; version != 0 && !ok {
			return core.KBRecordHistoryResult{}, fmt.Errorf("version v%d not found for %s", version, rec.RecordCode)
		}
	}
	if fromVer > 0 && toVer > 0 {
		res.CompareFrom = fromVer
		res.CompareTo = toVer
		res.UnifiedDiff = UnifiedDiff(
			fmt.Sprintf("%s@v%d", rec.RecordCode, fromVer),
			fmt.Sprintf("%s@v%d", rec.RecordCode, toVer),
			formatVersionSnapshot(byNo[fromVer]),
			formatVersionSnapshot(byNo[toVer]),
		)
	}
	return res, nil
}

func (s *Service) RollbackRecord(ctx context.Context, in core.KBRollbackInput) (core.KBRecordWriteResult, error) {
	if in.ActiveMode == core.ModeIncognito {
		return core.KBRecordWriteResult{}, ErrIncognitoBlocked
	}
	if s.pool == nil {
		return core.KBRecordWriteResult{}, errDBUnavailable
	}
	if in.TargetVersion < 1 {
		return core.KBRecordWriteResult{}, errors.New("target_version must be >= 1")
	}
	tenant := s.tenant(in.TenantID)
	ref := strings.TrimSpace(in.RecordID)
	if ref == "" {
		ref = strings.TrimSpace(in.RecordCode)
	}
	if ref == "" {
		return core.KBRecordWriteResult{}, errors.New("record_id or record_code is required")
	}

	qRead := sqlcgen.New(s.pool)
	rec, err := resolveRecordReadOnly(ctx, qRead, tenant, ref)
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	in.TenantID, in.RecordID, in.RecordCode = tenant, rec.RecordID.String(), rec.RecordCode
	reason, red := s.defense.CleanText(strings.TrimSpace(in.Reason))
	if reason == "" {
		reason = fmt.Sprintf("回滚至 v%d", in.TargetVersion)
	} else {
		reason = fmt.Sprintf("回滚至 v%d：%s", in.TargetVersion, reason)
	}
	actor := strings.TrimSpace(in.EditorActor)
	if actor == "" {
		actor = defaultActorForTier(in.TrustTier)
	}
	trustTier := normalizeTrustTier(in.TrustTier)
	var result core.KBRecordWriteResult
	err = s.withWriteEmbedding(ctx, func(tx pgx.Tx, q *sqlcgen.Queries, embedding writeEmbedding) error {
		var err error
		result, err = s.rollbackRecordTx(ctx, tx, q, in, reason, red, actor, trustTier, embedding)
		return err
	})
	return result, err
}

func (s *Service) rollbackRecordTx(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, in core.KBRollbackInput, reason string, red int, actor string, tier sqlcgen.SourceTrustTierEnum, embedding writeEmbedding) (core.KBRecordWriteResult, error) {
	cur, err := lockRecord(ctx, q, in.TenantID, in.RecordID)
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	if err := scopeAccessError(in.ActiveMode, in.HasWorkTools, cur.ScopeDomain); err != nil {
		return core.KBRecordWriteResult{}, err
	}
	if err := ensureActive(cur.DeletedAt); err != nil {
		return core.KBRecordWriteResult{}, err
	}
	target, err := q.GetKBRecordVersion(ctx, sqlcgen.GetKBRecordVersionParams{TenantID: in.TenantID, RecordID: cur.RecordID, VersionNo: in.TargetVersion})
	if errors.Is(err, pgx.ErrNoRows) {
		return core.KBRecordWriteResult{}, fmt.Errorf("version v%d not found for %s", in.TargetVersion, cur.RecordCode)
	}
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	if err := scopeAccessError(in.ActiveMode, in.HasWorkTools, target.ScopeDomain); err != nil {
		return core.KBRecordWriteResult{}, err
	}
	category := target.CategorySlug
	if category != cur.CategorySlug {
		_, err := q.GetKBCategoryBySlug(ctx, sqlcgen.GetKBCategoryBySlugParams{TenantID: in.TenantID, Slug: category})
		if errors.Is(err, pgx.ErrNoRows) {
			category = cur.CategorySlug
		} else if err != nil {
			return core.KBRecordWriteResult{}, err
		}
	}
	policyCur, err := categoryWritePolicy(ctx, tx, in.TenantID, cur.CategorySlug, false)
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	policyTarget := policyCur
	if category != cur.CategorySlug {
		policyTarget, err = categoryWritePolicy(ctx, tx, in.TenantID, category, false)
		if err != nil {
			return core.KBRecordWriteResult{}, err
		}
	}
	if needsReview(policyCur, in.TrustTier) || needsReview(policyTarget, in.TrustTier) {
		in.RecordID, in.RecordCode = cur.RecordID.String(), cur.RecordCode
		id, err := stageProposal(ctx, q, sqlcgen.InsertKBWriteProposalParams{
			TenantID: in.TenantID, ActionType: "rollback", TargetRecordID: pgtype.UUID{Bytes: cur.RecordID, Valid: true},
			TargetRecordCode: cur.RecordCode, CategorySlug: category, ChangeNote: reason, ProposerActor: actor, SourceTrustTier: tier,
		}, in)
		return core.KBRecordWriteResult{RedactedSecrets: red, PendingReview: true, StagedProposalID: id}, err
	}
	text := buildEmbedText(cur.RecordCode, target.Title, target.Summary, target.BodyMarkdown)
	vec, err := embedding.forText(text)
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	nextVer := cur.CurrentVersion + 1
	updated, err := q.UpdateKBRecord(ctx, sqlcgen.UpdateKBRecordParams{
		TenantID: in.TenantID, RecordID: cur.RecordID, CategorySlug: category, Title: target.Title, Summary: target.Summary,
		BodyMarkdown: target.BodyMarkdown, Tags: target.Tags, Status: target.Status, ScopeDomain: target.ScopeDomain,
		SourceActor: actor, SourceTrustTier: tier, CurrentVersion: nextVer, Metadata: target.Metadata,
		EmbeddingModel: embedding.model, EmbeddingDim: kbEmbeddingDim, Embedding: vec,
	})
	if err != nil {
		return core.KBRecordWriteResult{}, err
	}
	if _, err := q.InsertKBRecordVersion(ctx, sqlcgen.InsertKBRecordVersionParams{
		TenantID: in.TenantID, RecordID: cur.RecordID, VersionNo: nextVer, CategorySlug: category, Title: target.Title,
		Summary: target.Summary, BodyMarkdown: target.BodyMarkdown, Tags: target.Tags, Status: target.Status,
		ScopeDomain: target.ScopeDomain, Metadata: target.Metadata, ChangeNote: reason, EditorActor: actor, SourceTrustTier: tier,
		RolledBackFromVersion: pgtype.Int4{Int32: in.TargetVersion, Valid: true},
	}); err != nil {
		return core.KBRecordWriteResult{}, err
	}
	return core.KBRecordWriteResult{Record: toCoreRecordFromUpdate(updated), RedactedSecrets: red, Embedded: vec != nil}, nil
}

func (s *Service) ManageLink(ctx context.Context, in core.KBLinkInput) (core.KBLinkResult, error) {
	if in.ActiveMode == core.ModeIncognito {
		return core.KBLinkResult{}, ErrIncognitoBlocked
	}
	if s.pool == nil {
		return core.KBLinkResult{}, errDBUnavailable
	}
	tenant := s.tenant(in.TenantID)
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action != "add" && action != "remove" {
		return core.KBLinkResult{}, errors.New("action must be add or remove")
	}
	srcRef := strings.TrimSpace(in.SrcCode)
	dstRef := strings.TrimSpace(in.DstCode)
	if srcRef == "" || dstRef == "" {
		return core.KBLinkResult{}, errors.New("src_code and dst_code are required")
	}
	relType := strings.ToLower(strings.TrimSpace(in.RelationType))
	if action == "add" {
		if relType == "" {
			relType = core.KBRelRelated
		}
		if !slugPattern.MatchString(relType) {
			return core.KBLinkResult{}, fmt.Errorf("invalid relation_type %q", relType)
		}
	}
	note, _ := s.defense.CleanText(strings.TrimSpace(in.Note))

	var out core.KBLinkResult
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		src, err := lockLinkRecord(ctx, tx, q, tenant, srcRef)
		if err != nil {
			return fmt.Errorf("source record %q: %w", srcRef, err)
		}
		if err := scopeAccessError(in.ActiveMode, in.HasWorkTools, src.ScopeDomain); err != nil {
			return err
		}
		dst, err := lockLinkRecord(ctx, tx, q, tenant, dstRef)
		if err != nil {
			return fmt.Errorf("target record %q: %w", dstRef, err)
		}
		if err := scopeAccessError(in.ActiveMode, in.HasWorkTools, dst.ScopeDomain); err != nil {
			return err
		}
		if src.RecordID == dst.RecordID {
			return errors.New("cannot link a record to itself")
		}
		out = core.KBLinkResult{
			Action:       action,
			SrcCode:      src.RecordCode,
			DstCode:      dst.RecordCode,
			RelationType: relType,
		}
		if in.TrustTier != core.TrustUserExplicit {
			sourcePolicy, err := categoryWritePolicy(ctx, tx, tenant, src.CategorySlug, false)
			if err != nil {
				return err
			}
			destPolicy, err := categoryWritePolicy(ctx, tx, tenant, dst.CategorySlug, false)
			if err != nil {
				return err
			}
			if needsReview(sourcePolicy, in.TrustTier) || needsReview(destPolicy, in.TrustTier) {
				in.TenantID, in.Action, in.SrcCode, in.DstCode = tenant, action, src.RecordCode, dst.RecordCode
				in.RelationType, in.Note = relType, note
				id, err := stageProposal(ctx, q, sqlcgen.InsertKBWriteProposalParams{
					TenantID: tenant, ActionType: "link", TargetRecordID: pgtype.UUID{Bytes: src.RecordID, Valid: true},
					TargetRecordCode: src.RecordCode, CategorySlug: src.CategorySlug, ProposerActor: defaultActorForTier(in.TrustTier),
					SourceTrustTier: normalizeTrustTier(in.TrustTier),
				}, in)
				out.PendingReview, out.StagedProposalID = true, id
				return err
			}
		}
		if action == "add" {
			if _, err := q.UpsertKBRecordLink(ctx, sqlcgen.UpsertKBRecordLinkParams{
				TenantID:     tenant,
				SrcRecordID:  src.RecordID,
				DstRecordID:  dst.RecordID,
				RelationType: relType,
				Note:         note,
			}); err != nil {
				return err
			}
			out.Affected = 1
			return nil
		}
		n, err := q.DeleteKBRecordLink(ctx, sqlcgen.DeleteKBRecordLinkParams{
			TenantID:     tenant,
			SrcRecordID:  src.RecordID,
			DstRecordID:  dst.RecordID,
			RelationType: relType,
		})
		if err != nil {
			return err
		}
		out.Affected = n
		return nil
	})
	return out, err
}

type mergedFields struct {
	category    string
	title       string
	summary     string
	body        string
	tags        []string
	status      string
	scopeDomain string
	metadata    []byte
	changeNote  string
}

func (s *Service) mergeUpdateFields(cur sqlcgen.GetKBRecordByIDRow, in core.KBUpdateRecordInput) (mergedFields, int, error) {
	redactions := 0
	out := mergedFields{
		category:    cur.CategorySlug,
		title:       cur.Title,
		summary:     cur.Summary,
		body:        cur.BodyMarkdown,
		tags:        append([]string{}, cur.Tags...),
		status:      cur.Status,
		scopeDomain: cur.ScopeDomain,
		metadata:    cur.Metadata,
	}
	if len(out.metadata) == 0 {
		out.metadata = []byte("{}")
	}

	if in.CategorySlug != nil {
		cat := strings.ToLower(strings.TrimSpace(*in.CategorySlug))
		if !slugPattern.MatchString(cat) {
			return mergedFields{}, 0, fmt.Errorf("invalid category_slug %q", cat)
		}
		out.category = cat
	}
	if in.Title != nil {
		cleaned, red := s.defense.CleanText(strings.TrimSpace(*in.Title))
		if cleaned == "" {
			return mergedFields{}, 0, errors.New("title must not be blank")
		}
		out.title = cleaned
		redactions += red
	}
	if in.Summary != nil {
		cleaned, red := s.defense.CleanText(strings.TrimSpace(*in.Summary))
		out.summary = cleaned
		redactions += red
	}
	if in.BodyMarkdown != nil {
		cleaned, red := s.defense.CleanText(strings.TrimSpace(*in.BodyMarkdown))
		if !memory.HasStandaloneContent(cleaned) {
			return mergedFields{}, 0, errors.New("body_markdown must not be blank or just a link")
		}
		out.body = cleaned
		redactions += red
	}
	if in.Tags != nil {
		cleanedTags, red := normalizeTags(s.defense, *in.Tags)
		out.tags = cleanedTags
		redactions += red
	}
	if in.Status != nil {
		status, err := normalizeStatus(*in.Status, cur.Status)
		if err != nil {
			return mergedFields{}, 0, err
		}
		out.status = status
	}
	if in.ScopeDomain != nil {
		out.scopeDomain = normalizeScope(*in.ScopeDomain, cur.ScopeDomain)
	}
	if in.Metadata != nil {
		metaBytes, red, err := cleanMetadataJSON(s.defense, *in.Metadata)
		if err != nil {
			return mergedFields{}, 0, err
		}
		out.metadata = metaBytes
		redactions += red
	}
	note, red := s.defense.CleanText(strings.TrimSpace(in.ChangeNote))
	if note == "" {
		note = "更新档案"
	}
	out.changeNote = note
	redactions += red
	return out, redactions, nil
}

type resolvedRecord struct {
	sqlcgen.GetKBRecordByIDRow
	redirectedFrom string
}

func resolveRecordReadOnly(ctx context.Context, q *sqlcgen.Queries, tenant, ref string) (sqlcgen.GetKBRecordByIDRow, error) {
	resolved, err := lookupRecord(ctx, q, tenant, ref)
	if err != nil {
		return sqlcgen.GetKBRecordByIDRow{}, err
	}
	return resolved.GetKBRecordByIDRow, ensureActive(resolved.DeletedAt)
}

func lookupRecord(ctx context.Context, q *sqlcgen.Queries, tenant, ref string) (resolvedRecord, error) {
	if id, err := uuid.Parse(ref); err == nil {
		row, err := q.GetKBRecordByID(ctx, sqlcgen.GetKBRecordByIDParams{TenantID: tenant, RecordID: id})
		if !errors.Is(err, pgx.ErrNoRows) {
			return resolvedRecord{GetKBRecordByIDRow: row}, err
		}
	}
	return lookupRecordCode(ctx, q, tenant, ref)
}

func lookupRecordCode(ctx context.Context, q *sqlcgen.Queries, tenant, code string) (resolvedRecord, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	row, err := q.GetKBRecordByCode(ctx, sqlcgen.GetKBRecordByCodeParams{TenantID: tenant, RecordCode: code})
	if !errors.Is(err, pgx.ErrNoRows) {
		return resolvedRecord{GetKBRecordByIDRow: sqlcgen.GetKBRecordByIDRow(row)}, err
	}
	alias, err := q.GetKBRecordByAlias(ctx, sqlcgen.GetKBRecordByAliasParams{TenantID: tenant, OldCode: code})
	if err != nil {
		return resolvedRecord{}, err
	}
	return resolvedRecord{
		GetKBRecordByIDRow: sqlcgen.GetKBRecordByIDRow{
			RecordID: alias.RecordID, TenantID: alias.TenantID, RecordCode: alias.RecordCode,
			CategorySlug: alias.CategorySlug, Title: alias.Title, Summary: alias.Summary,
			BodyMarkdown: alias.BodyMarkdown, Tags: alias.Tags, Status: alias.Status, ScopeDomain: alias.ScopeDomain,
			SourceActor: alias.SourceActor, SourceTrustTier: alias.SourceTrustTier, CurrentVersion: alias.CurrentVersion,
			Metadata: alias.Metadata, EmbeddingModel: alias.EmbeddingModel, HasEmbedding: alias.HasEmbedding,
			CreatedAt: alias.CreatedAt, UpdatedAt: alias.UpdatedAt, DeletedAt: alias.DeletedAt,
		},
		redirectedFrom: alias.AliasCode,
	}, nil
}

func ensureActive(deletedAt pgtype.Timestamptz) error {
	if deletedAt.Valid {
		return pgx.ErrNoRows
	}
	return nil
}

func nullableTime(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	return &value.Time
}

func recordRef(id, code string) string {
	if ref := strings.TrimSpace(id); ref != "" {
		return ref
	}
	return strings.TrimSpace(code)
}

func lockRecord(ctx context.Context, q *sqlcgen.Queries, tenant, ref string) (sqlcgen.GetKBRecordByIDRow, error) {
	if id, err := uuid.Parse(ref); err == nil {
		row, err := q.GetKBRecordByIDForUpdate(ctx, sqlcgen.GetKBRecordByIDForUpdateParams{TenantID: tenant, RecordID: id})
		if !errors.Is(err, pgx.ErrNoRows) {
			return sqlcgen.GetKBRecordByIDRow(row), err
		}
	}
	current, err := lookupRecordCode(ctx, q, tenant, ref)
	if err != nil {
		return sqlcgen.GetKBRecordByIDRow{}, err
	}
	row, err := q.GetKBRecordByIDForUpdate(ctx, sqlcgen.GetKBRecordByIDForUpdateParams{TenantID: tenant, RecordID: current.RecordID})
	return sqlcgen.GetKBRecordByIDRow(row), err
}

// A link needs stable endpoint scope and category without taking an exclusive
// row lock. Re-read those fields when taking the lock in case the record moved.
func lockLinkRecord(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, tenant, ref string) (sqlcgen.GetKBRecordByIDRow, error) {
	row, err := resolveRecordReadOnly(ctx, q, tenant, ref)
	if err != nil {
		return sqlcgen.GetKBRecordByIDRow{}, err
	}
	err = tx.QueryRow(ctx, `
		SELECT record_code, category_slug, scope_domain, deleted_at
		FROM kb_records WHERE tenant_id = $1 AND record_id = $2 FOR SHARE`,
		tenant, row.RecordID).Scan(&row.RecordCode, &row.CategorySlug, &row.ScopeDomain, &row.DeletedAt)
	if err != nil {
		return sqlcgen.GetKBRecordByIDRow{}, err
	}
	return row, ensureActive(row.DeletedAt)
}

func normalizeStatus(raw, fallback string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return fallback, nil
	}
	switch s {
	case core.KBStatusDraft, core.KBStatusActive, core.KBStatusArchived, core.KBStatusDeprecated:
		return s, nil
	default:
		return "", fmt.Errorf("invalid status %q (expected draft, active, archived, or deprecated)", raw)
	}
}

func normalizeScope(raw, fallback string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return fallback
	}
	return s
}

func normalizeTags(defense memory.Defense, raw []string) ([]string, int) {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	redactions := 0
	for _, item := range raw {
		cleaned, red := defense.CleanText(strings.TrimSpace(item))
		redactions += red
		cleaned = strings.ToLower(strings.TrimSpace(cleaned))
		if cleaned == "" || seen[cleaned] {
			continue
		}
		seen[cleaned] = true
		out = append(out, cleaned)
	}
	return out, redactions
}

func cleanMetadataJSON(defense memory.Defense, raw json.RawMessage) ([]byte, int, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []byte("{}"), 0, nil
	}
	if !json.Valid(trimmed) {
		return nil, 0, errors.New("metadata must be valid JSON")
	}
	var obj map[string]any
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	if err := decoder.Decode(&obj); err != nil {
		return nil, 0, fmt.Errorf("metadata must be a JSON object: %w", err)
	}
	if obj == nil {
		return []byte("{}"), 0, nil
	}
	cleaned, redactions := sanitizeAnyValue(defense, obj)
	encoded, err := json.Marshal(cleaned)
	if err != nil {
		return nil, 0, err
	}
	return encoded, redactions, nil
}

func sanitizeAnyValue(defense memory.Defense, val any) (any, int) {
	switch v := val.(type) {
	case string:
		return defense.CleanText(v)
	case []any:
		out := make([]any, len(v))
		red := 0
		for i, elem := range v {
			c, r := sanitizeAnyValue(defense, elem)
			out[i] = c
			red += r
		}
		return out, red
	case map[string]any:
		out := make(map[string]any, len(v))
		red := 0
		for k, elem := range v {
			ck, rk := defense.CleanText(k)
			cv, rv := sanitizeAnyValue(defense, elem)
			out[ck] = cv
			red += rk + rv
		}
		return out, red
	default:
		return val, 0
	}
}

func normalizeTrustTier(tier core.TrustTier) sqlcgen.SourceTrustTierEnum {
	switch tier {
	case core.TrustUserExplicit:
		return sqlcgen.SourceTrustTierEnumUserExplicit
	case core.TrustUserImplicit:
		return sqlcgen.SourceTrustTierEnumUserImplicit
	case core.TrustAssistantDerived:
		return sqlcgen.SourceTrustTierEnumAssistantDerived
	case core.TrustExternalUntrusted:
		return sqlcgen.SourceTrustTierEnumExternalToolUntrusted
	case core.TrustSystemRuntime:
		return sqlcgen.SourceTrustTierEnumSystemRuntime
	default:
		return sqlcgen.SourceTrustTierEnumAssistantDerived
	}
}

func defaultActorForTier(tier core.TrustTier) string {
	switch tier {
	case core.TrustUserExplicit, core.TrustUserImplicit:
		return "user"
	case core.TrustExternalUntrusted:
		return "external"
	case core.TrustSystemRuntime:
		return "system"
	default:
		return "agent"
	}
}

func buildEmbedText(code, title, summary, body string) string {
	parts := make([]string, 0, 4)
	for _, p := range []string{code, title, summary, body} {
		p = strings.TrimSpace(p)
		if p != "" {
			parts = append(parts, p)
		}
	}
	text := strings.Join(parts, "\n")
	if utf8.RuneCountInString(text) > 6000 {
		runes := []rune(text)
		text = string(runes[:6000])
	}
	return text
}

func (s *Service) computeVector(ctx context.Context, text string) *pgvector.HalfVector {
	if s.embedder == nil || strings.TrimSpace(text) == "" {
		return nil
	}
	embedCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	values, err := s.embedder.Embed(embedCtx, text)
	if err != nil || embedCtx.Err() != nil || len(values) != kbEmbeddingDim {
		return nil
	}
	return validateHalfVector(values)
}

func validateHalfVector(values []float32) *pgvector.HalfVector {
	if len(values) != kbEmbeddingDim {
		return nil
	}
	nonzero := false
	for _, v := range values {
		if math.IsNaN(float64(v)) || math.Abs(float64(v)) > 65504 {
			return nil
		}
		if math.Abs(float64(v)) > 0x1p-25 {
			nonzero = true
		}
	}
	if !nonzero {
		return nil
	}
	hv := pgvector.NewHalfVector(values)
	return &hv
}

func toCoreRecordFromRow(r sqlcgen.GetKBRecordByIDRow) core.KBRecord {
	meta := json.RawMessage(r.Metadata)
	if len(meta) == 0 {
		meta = json.RawMessage(`{}`)
	}
	tags := r.Tags
	if tags == nil {
		tags = []string{}
	}
	return core.KBRecord{
		RecordID:        r.RecordID.String(),
		TenantID:        r.TenantID,
		RecordCode:      r.RecordCode,
		CategorySlug:    r.CategorySlug,
		Title:           r.Title,
		Summary:         r.Summary,
		BodyMarkdown:    r.BodyMarkdown,
		Tags:            tags,
		Status:          r.Status,
		ScopeDomain:     r.ScopeDomain,
		SourceActor:     r.SourceActor,
		SourceTrustTier: string(r.SourceTrustTier),
		CurrentVersion:  r.CurrentVersion,
		Metadata:        meta,
		EmbeddingModel:  r.EmbeddingModel,
		HasEmbedding:    r.HasEmbedding,
		CreatedAt:       r.CreatedAt.Time,
		UpdatedAt:       r.UpdatedAt.Time,
		DeletedAt:       nullableTime(r.DeletedAt),
	}
}

func toCoreRecordFromInsert(r sqlcgen.InsertKBRecordRow) core.KBRecord {
	return toCoreRecordFromRow(sqlcgen.GetKBRecordByIDRow(r))
}

func toCoreRecordFromUpdate(r sqlcgen.UpdateKBRecordRow) core.KBRecord {
	return toCoreRecordFromRow(sqlcgen.GetKBRecordByIDRow(r))
}

func toCoreVersion(v sqlcgen.KbRecordVersion) core.KBRecordVersion {
	meta := json.RawMessage(v.Metadata)
	if len(meta) == 0 {
		meta = json.RawMessage(`{}`)
	}
	tags := v.Tags
	if tags == nil {
		tags = []string{}
	}
	var rolled *int32
	if v.RolledBackFromVersion.Valid {
		val := v.RolledBackFromVersion.Int32
		rolled = &val
	}
	return core.KBRecordVersion{
		VersionID:             v.VersionID.String(),
		RecordID:              v.RecordID.String(),
		VersionNo:             v.VersionNo,
		CategorySlug:          v.CategorySlug,
		Title:                 v.Title,
		Summary:               v.Summary,
		BodyMarkdown:          v.BodyMarkdown,
		Tags:                  tags,
		Status:                v.Status,
		ScopeDomain:           v.ScopeDomain,
		Metadata:              meta,
		ChangeNote:            v.ChangeNote,
		EditorActor:           v.EditorActor,
		SourceTrustTier:       string(v.SourceTrustTier),
		RolledBackFromVersion: rolled,
		CreatedAt:             v.CreatedAt.Time,
	}
}

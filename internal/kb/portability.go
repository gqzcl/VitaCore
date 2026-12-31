package kb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
	"gopkg.in/yaml.v3"
)

func (s *Service) ExportBundle(ctx context.Context, req core.KBExportRequest) (core.KBExportBundle, error) {
	if s.pool == nil {
		return core.KBExportBundle{}, errDBUnavailable
	}
	tenant := s.tenant(req.TenantID)
	format := strings.ToLower(strings.TrimSpace(req.Format))
	switch format {
	case "":
		format = "json"
	case "json", "markdown":
	default:
		return core.KBExportBundle{}, fmt.Errorf("invalid export format %q", req.Format)
	}
	status := strings.ToLower(strings.TrimSpace(req.Status))
	if status != "" {
		for _, v := range strings.Split(status, ",") {
			if _, err := normalizeStatus(v, ""); err != nil || v == "" {
				return core.KBExportBundle{}, fmt.Errorf("invalid status %q", v)
			}
		}
	}
	category := strings.ToLower(strings.TrimSpace(req.CategorySlug))
	categoriesWanted := strings.Split(category, ",")
	excludeScopes := excludedKBScopes()
	result := core.KBExportBundle{
		SchemaVersion: "2", TenantID: tenant, Format: format, ExportedAt: time.Now().UTC(),
	}
	err := s.withReadSnapshot(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		categories, err := listCoreCategories(ctx, q, tenant, excludeScopes)
		if err != nil {
			return err
		}
		result.Categories = make([]core.KBCategory, 0, len(categories))
		for _, cat := range categories {
			if category == "" || slices.Contains(categoriesWanted, cat.Slug) {
				result.Categories = append(result.Categories, cat)
			}
		}
		rows, err := q.ListAllKBRecordsForExport(ctx, sqlcgen.ListAllKBRecordsForExportParams{
			TenantID: tenant, CategorySlug: category, Status: status, IncludeDeleted: req.IncludeDeleted, ExcludeScopes: excludeScopes,
		})
		if err != nil {
			return err
		}
		result.Records = make([]core.KBExportRecord, 0, len(rows))
		for _, row := range rows {
			entries, err := listCoreEntries(ctx, q, tenant, row.RecordID)
			if err != nil {
				return err
			}
			var links []core.KBRecordLink
			if req.IncludeDeleted {
				links, err = listExportLinks(ctx, tx, tenant, row.RecordID, excludeScopes)
			} else {
				links, err = listOutgoingLinks(ctx, q, tenant, row.RecordID, excludeScopes)
			}
			if err != nil {
				return err
			}
			record := core.KBExportRecord{
				Record: toCoreRecordFromRow(sqlcgen.GetKBRecordByIDRow(row)), Entries: entries, OutgoingLinks: links,
			}
			if format == "markdown" {
				record.MarkdownFile, err = renderMarkdownFile(record.Record, links)
				if err != nil {
					return fmt.Errorf("render %s: %w", row.RecordCode, err)
				}
			}
			result.Records = append(result.Records, record)
		}
		return nil
	})
	if err != nil {
		return core.KBExportBundle{}, err
	}
	return result, nil
}

func listOutgoingLinks(ctx context.Context, q *sqlcgen.Queries, tenant string, recordID uuid.UUID, excludeScopes []string) ([]core.KBRecordLink, error) {
	rows, err := q.ListKBOutgoingLinks(ctx, sqlcgen.ListKBOutgoingLinksParams{TenantID: tenant, SrcRecordID: recordID, ExcludeScopes: excludeScopes})
	if err != nil {
		return nil, err
	}
	return toCoreOutgoingLinks(rows), nil
}

func listExportLinks(ctx context.Context, tx pgx.Tx, tenant string, recordID uuid.UUID, excludeScopes []string) ([]core.KBRecordLink, error) {
	// Include links to trashed peers when exporting the trash as well.
	rows, err := tx.Query(ctx, `
		SELECT l.link_id, l.relation_type, l.note, l.created_at,
		       r.record_id AS peer_record_id, r.record_code AS peer_record_code, r.title AS peer_title,
		       r.category_slug AS peer_category_slug, r.status AS peer_status
		FROM kb_record_links l
		JOIN kb_records r ON r.record_id = l.dst_record_id AND r.tenant_id = l.tenant_id
		WHERE l.tenant_id = $1 AND l.src_record_id = $2
		  AND (cardinality($3::TEXT[]) = 0 OR NOT (r.scope_domain = ANY($3::TEXT[])))
		ORDER BY l.created_at DESC, l.link_id DESC`, tenant, recordID, excludeScopes)
	if err != nil {
		return nil, err
	}
	links, err := pgx.CollectRows(rows, pgx.RowToStructByName[sqlcgen.ListKBOutgoingLinksRow])
	if err != nil {
		return nil, err
	}
	return toCoreOutgoingLinks(links), nil
}

func toCoreOutgoingLinks(rows []sqlcgen.ListKBOutgoingLinksRow) []core.KBRecordLink {
	links := make([]core.KBRecordLink, 0, len(rows))
	for _, row := range rows {
		links = append(links, core.KBRecordLink{
			LinkID: row.LinkID.String(), Direction: "outgoing", RelationType: row.RelationType, Note: row.Note,
			PeerRecordID: row.PeerRecordID.String(), PeerRecordCode: row.PeerRecordCode,
			PeerTitle: row.PeerTitle, PeerCategorySlug: row.PeerCategorySlug, PeerStatus: row.PeerStatus,
			CreatedAt: row.CreatedAt.Time,
		})
	}
	return links
}

type markdownFrontmatter struct {
	RecordCode   string    `yaml:"record_code"`
	CategorySlug string    `yaml:"category_slug"`
	Title        string    `yaml:"title"`
	Summary      string    `yaml:"summary"`
	Status       string    `yaml:"status"`
	ScopeDomain  string    `yaml:"scope_domain"`
	Tags         []string  `yaml:"tags"`
	RelatedCodes []string  `yaml:"related_codes"`
	Metadata     yaml.Node `yaml:"metadata,omitempty"`
}

func renderMarkdownFile(record core.KBRecord, links []core.KBRecordLink) (string, error) {
	related := make([]string, 0, len(links))
	seen := make(map[string]bool, len(links))
	for _, link := range links {
		if link.PeerRecordCode != "" && !seen[link.PeerRecordCode] {
			seen[link.PeerRecordCode] = true
			related = append(related, link.PeerRecordCode)
		}
	}
	header, err := yaml.Marshal(markdownFrontmatter{
		RecordCode: record.RecordCode, CategorySlug: record.CategorySlug, Title: record.Title,
		Summary: record.Summary, Status: record.Status, ScopeDomain: record.ScopeDomain, Tags: record.Tags,
		RelatedCodes: related,
	})
	if err != nil {
		return "", err
	}
	metadata := bytes.TrimSpace(record.Metadata)
	if len(metadata) == 0 || bytes.Equal(metadata, []byte("null")) {
		metadata = []byte("{}")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, metadata); err != nil {
		return "", err
	}
	return "---\n" + string(header) + "metadata: " + compact.String() + "\n---\n" + record.BodyMarkdown, nil
}

func parseMarkdownItem(item core.KBImportItemInput) (core.KBImportItemInput, error) {
	if item.MarkdownContent == "" || strings.TrimSpace(item.Title) != "" && strings.TrimSpace(item.BodyMarkdown) != "" {
		return item, nil
	}
	body := strings.TrimPrefix(item.MarkdownContent, "\ufeff")
	first, remaining, _ := strings.Cut(body, "\n")
	if strings.TrimSuffix(first, "\r") == "---" {
		var header strings.Builder
		closed := false
		for {
			line, next, more := strings.Cut(remaining, "\n")
			delimiter := strings.TrimSuffix(line, "\r")
			if delimiter == "---" || delimiter == "..." {
				body, closed = next, true
				break
			}
			if !more {
				break
			}
			header.WriteString(line)
			header.WriteByte('\n')
			remaining = next
		}
		if !closed {
			return item, errors.New("Markdown frontmatter has no closing delimiter")
		}
		var meta markdownFrontmatter
		if err := yaml.Unmarshal([]byte(header.String()), &meta); err != nil {
			return item, fmt.Errorf("invalid Markdown frontmatter: %w", err)
		}
		fillMarkdownFields(&item, meta)
		if len(item.Metadata) == 0 {
			metadata, err := frontmatterMetadata(header.String(), meta.Metadata)
			if err != nil {
				return item, fmt.Errorf("invalid Markdown metadata: %w", err)
			}
			item.Metadata = metadata
		}
	}
	if strings.TrimSpace(item.BodyMarkdown) == "" {
		item.BodyMarkdown = body
	}
	return item, nil
}

func fillMarkdownFields(item *core.KBImportItemInput, header markdownFrontmatter) {
	for _, field := range []struct {
		value    *string
		fallback string
	}{
		{&item.RecordCode, header.RecordCode}, {&item.CategorySlug, header.CategorySlug},
		{&item.Title, header.Title}, {&item.Summary, header.Summary},
		{&item.Status, header.Status}, {&item.ScopeDomain, header.ScopeDomain},
	} {
		if strings.TrimSpace(*field.value) == "" {
			*field.value = field.fallback
		}
	}
	if item.Tags == nil {
		item.Tags = header.Tags
	}
	if item.RelatedCodes == nil {
		item.RelatedCodes = header.RelatedCodes
	}
}

func frontmatterMetadata(header string, node yaml.Node) (json.RawMessage, error) {
	switch node.Tag {
	case "", "!!null":
		return nil, nil
	case "!!str":
		var object map[string]json.RawMessage
		if err := json.Unmarshal([]byte(node.Value), &object); err != nil {
			return nil, fmt.Errorf("metadata must be a JSON object: %w", err)
		}
		return json.RawMessage(node.Value), nil
	case "!!map":
		if node.Style&yaml.FlowStyle != 0 {
			// The exporter places JSON on one line. Keep its numeric precision
			// when it can be read directly, without YAML's float conversion.
			lines := strings.Split(header, "\n")
			if node.Line > 0 && node.Line <= len(lines) {
				line := []rune(lines[node.Line-1])
				if node.Column > 0 && node.Column <= len(line) {
					raw := strings.TrimSpace(string(line[node.Column-1:]))
					if json.Valid([]byte(raw)) {
						return json.RawMessage(raw), nil
					}
				}
			}
		}
		var value map[string]any
		if err := node.Decode(&value); err != nil {
			return nil, err
		}
		return json.Marshal(value)
	default:
		return nil, errors.New("metadata must be an object")
	}
}

func (s *Service) ImportBundle(ctx context.Context, req core.KBImportRequest) (core.KBImportResult, error) {
	if err := requireHumanAdmin(req.TrustTier); err != nil {
		return core.KBImportResult{}, err
	}
	if s.pool == nil {
		return core.KBImportResult{}, errDBUnavailable
	}
	req.TenantID = s.tenant(req.TenantID)
	req.OnConflict = strings.ToLower(strings.TrimSpace(req.OnConflict))
	switch req.OnConflict {
	case "":
		req.OnConflict = "skip"
	case "skip", "update", "new_code":
	default:
		return core.KBImportResult{}, fmt.Errorf("invalid on_conflict %q", req.OnConflict)
	}

	q := sqlcgen.New(s.pool)
	categories, err := s.prepareImportCategories(ctx, q, req)
	if err != nil {
		return core.KBImportResult{}, err
	}
	result := core.KBImportResult{
		TenantID: req.TenantID, DryRun: req.DryRun, CategoriesUpserted: len(req.Categories),
		Items: make([]core.KBImportItemResult, len(req.Items)),
	}
	planned := make(map[string]sqlcgen.GetKBRecordByIDRow)
	lookup := func(ctx context.Context, code string) (sqlcgen.GetKBRecordByIDRow, error) {
		if row, ok := planned[strings.ToUpper(code)]; ok {
			return row, nil
		}
		record, err := lookupRecordCode(ctx, q, req.TenantID, code)
		return record.GetKBRecordByIDRow, err
	}

	remappedCodes := make(map[string]string)
	related := make([][]string, len(req.Items))
	for i, item := range req.Items {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		out := &result.Items[i]
		out.Index, out.RecordCode = i, item.RecordCode
		item, err := parseMarkdownItem(item)
		if err != nil {
			out.Action, out.Error = "error", err.Error()
			continue
		}
		sourceCode := strings.ToUpper(strings.TrimSpace(item.RecordCode))
		out.RecordCode = sourceCode
		if sourceCode != "" && !codePattern.MatchString(sourceCode) {
			out.Action, out.Error = "error", fmt.Sprintf("invalid record_code %q", item.RecordCode)
			continue
		}

		var existing sqlcgen.GetKBRecordByIDRow
		var found bool
		if sourceCode != "" {
			existing, err = lookup(ctx, sourceCode)
			found = err == nil
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				out.Action, out.Error = "error", err.Error()
				continue
			}
		}
		if found && req.OnConflict == "skip" {
			out.Action, out.RecordCode = "skipped", existing.RecordCode
			continue
		}
		item.RelatedCodes, err = normalizeRelatedCodes(item.RelatedCodes)
		if err != nil {
			out.Action, out.Error = "error", err.Error()
			continue
		}

		if found && req.OnConflict == "update" {
			out.Action, out.RecordCode = "updated", existing.RecordCode
			err = s.importUpdate(ctx, req, item, existing, categories, planned, out)
		} else {
			out.Action = "created"
			code := sourceCode
			if found {
				code = ""
			}
			err = s.importCreate(ctx, req, item, code, categories, planned, lookup, out)
		}
		if err != nil {
			out.Action, out.Error = "error", err.Error()
			continue
		}
		if out.Action == "created" || out.Action == "updated" {
			if sourceCode != "" {
				remappedCodes[sourceCode] = out.RecordCode
			}
			related[i] = item.RelatedCodes
		}
	}

	for i, codes := range related {
		out := &result.Items[i]
		if len(codes) > 0 {
			err := s.importRelatedLinks(ctx, req, out.RecordCode, codes, remappedCodes, lookup)
			if err != nil {
				out.Error = fmt.Sprintf("record %s; link import failed: %v", out.Action, err)
				out.Action = "error"
			}
		}
		switch out.Action {
		case "created":
			result.Created++
		case "updated":
			result.Updated++
		case "skipped":
			result.Skipped++
		case "error":
			result.Failed++
		}
	}
	return result, ctx.Err()
}

func (s *Service) prepareImportCategories(ctx context.Context, q *sqlcgen.Queries, req core.KBImportRequest) (map[string]core.KBCategory, error) {
	current, err := listCoreCategories(ctx, q, req.TenantID, nil)
	if err != nil {
		return nil, err
	}
	categories := make(map[string]core.KBCategory, len(current))
	for _, cat := range current {
		categories[cat.Slug] = cat
	}
	if len(current) == 0 {
		for _, seed := range defaultCategorySeeds {
			categories[seed.slug] = core.KBCategory{
				Slug: seed.slug, CodePrefix: seed.codePrefix, NextSeq: 1, AgentWritePolicy: core.KBPolicyDirect,
			}
		}
	}

	params := make([]sqlcgen.UpsertKBCategoryParams, 0, len(req.Categories))
	for _, input := range req.Categories {
		input.TenantID = req.TenantID
		param, err := s.categoryParams(input)
		if err != nil {
			return nil, err
		}
		params = append(params, param)
		if req.DryRun {
			cat := categories[param.Slug]
			prefix := param.CodePrefix
			if cat.NextSeq > 1 {
				prefix = cat.CodePrefix
			}
			for slug, other := range categories {
				if slug != param.Slug && other.CodePrefix == prefix {
					return nil, fmt.Errorf("code_prefix %q is already used by category %q", prefix, slug)
				}
			}
			policy := param.AgentWritePolicy
			if needsReview(cat.AgentWritePolicy, req.TrustTier) {
				policy = core.KBPolicyPendingReview
			}
			categories[param.Slug] = core.KBCategory{
				Slug: param.Slug, CodePrefix: prefix, AgentWritePolicy: policy, NextSeq: max(1, cat.NextSeq),
			}
		}
	}
	if req.DryRun || len(params) == 0 {
		return categories, nil
	}

	err = store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := s.ensureDefaultCategories(ctx, tx, req.TenantID); err != nil {
			return err
		}
		for _, param := range params {
			if req.TrustTier != core.TrustUserExplicit {
				policy, err := categoryWritePolicy(ctx, tx, req.TenantID, param.Slug, true)
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				if needsReview(policy, req.TrustTier) {
					param.AgentWritePolicy = core.KBPolicyPendingReview
				}
			}
			if _, err := q.UpsertKBCategory(ctx, param); err != nil {
				return fmt.Errorf("upsert category %q: %w", param.Slug, err)
			}
		}
		return nil
	})
	return categories, err
}

type importLookup func(context.Context, string) (sqlcgen.GetKBRecordByIDRow, error)

func (s *Service) importCreate(ctx context.Context, req core.KBImportRequest, item core.KBImportItemInput, code string, categories map[string]core.KBCategory, planned map[string]sqlcgen.GetKBRecordByIDRow, lookup importLookup, out *core.KBImportItemResult) error {
	in := core.KBCreateRecordInput{
		TenantID: req.TenantID, RecordCode: code, CategorySlug: item.CategorySlug, Title: item.Title,
		Summary: item.Summary, BodyMarkdown: item.BodyMarkdown, Tags: item.Tags, Status: item.Status,
		ScopeDomain: item.ScopeDomain, Metadata: item.Metadata, RelatedCodes: item.RelatedCodes,
		EditorActor: req.Actor, TrustTier: req.TrustTier,
	}
	if !req.DryRun {
		result, err := s.createRecord(ctx, in, true)
		return importWriteOutcome(out, result, err)
	}

	in, _, err := s.prepareCreate(in)
	if err != nil {
		return err
	}
	cat, ok := categories[in.CategorySlug]
	if !ok {
		return fmt.Errorf("category %q does not exist", in.CategorySlug)
	}
	if needsReview(cat.AgentWritePolicy, req.TrustTier) {
		out.Action, out.Error = "skipped", "would stage for review"
		return nil
	}
	if code == "" {
		for {
			code = cat.CodePrefix + "-" + fmt.Sprintf("%04d", cat.NextSeq)
			cat.NextSeq++
			_, err := lookup(ctx, code)
			if errors.Is(err, pgx.ErrNoRows) {
				break
			}
			if err != nil {
				return err
			}
		}
		categories[in.CategorySlug] = cat
	}
	planned[code] = sqlcgen.GetKBRecordByIDRow{
		RecordCode: code, CategorySlug: in.CategorySlug, CurrentVersion: 1,
		Title: in.Title, Summary: in.Summary, BodyMarkdown: in.BodyMarkdown, Tags: in.Tags,
		Status: in.Status, ScopeDomain: in.ScopeDomain, Metadata: in.Metadata,
	}
	out.RecordCode = code
	return nil
}

func (s *Service) importUpdate(ctx context.Context, req core.KBImportRequest, item core.KBImportItemInput, existing sqlcgen.GetKBRecordByIDRow, categories map[string]core.KBCategory, planned map[string]sqlcgen.GetKBRecordByIDRow, out *core.KBImportItemResult) error {
	if existing.DeletedAt.Valid {
		return fmt.Errorf("record %q is in the trash and must be restored before updating", existing.RecordCode)
	}
	in := core.KBUpdateRecordInput{
		TenantID: req.TenantID, RecordID: existing.RecordID.String(), RecordCode: existing.RecordCode,
		CategorySlug: nonBlank(item.CategorySlug), Title: nonBlank(item.Title), Summary: nonBlank(item.Summary),
		BodyMarkdown: nonBlank(item.BodyMarkdown), Status: nonBlank(item.Status), ScopeDomain: nonBlank(item.ScopeDomain),
		EditorActor: req.Actor, TrustTier: req.TrustTier, ExpectedVersion: &existing.CurrentVersion,
	}
	// A full imported snapshot can clear an existing summary.
	if nonBlank(item.Title) != nil && nonBlank(item.BodyMarkdown) != nil {
		in.Summary = &item.Summary
	}
	if item.Tags != nil {
		in.Tags = &item.Tags
	}
	if len(item.Metadata) > 0 {
		in.Metadata = &item.Metadata
	}
	if !req.DryRun {
		result, err := s.updateRecord(ctx, in, item.RelatedCodes)
		return importWriteOutcome(out, result, err)
	}
	merged, _, err := s.mergeUpdateFields(existing, in)
	if err != nil {
		return err
	}
	target, ok := categories[merged.category]
	if !ok {
		return fmt.Errorf("category %q does not exist", merged.category)
	}
	if needsReview(target.AgentWritePolicy, req.TrustTier) || needsReview(categories[existing.CategorySlug].AgentWritePolicy, req.TrustTier) {
		out.Action, out.Error = "skipped", "would stage for review"
		return nil
	}
	existing.CategorySlug, existing.Title, existing.Summary, existing.BodyMarkdown = merged.category, merged.title, merged.summary, merged.body
	existing.Status, existing.ScopeDomain, existing.Tags, existing.Metadata = merged.status, merged.scopeDomain, merged.tags, merged.metadata
	existing.CurrentVersion++
	planned[existing.RecordCode] = existing
	return nil
}

func nonBlank(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return &value
}

func importWriteOutcome(out *core.KBImportItemResult, result core.KBRecordWriteResult, err error) error {
	if err != nil {
		return err
	}
	if result.PendingReview {
		out.Action, out.Error = "skipped", "pending review: "+result.StagedProposalID
		return nil
	}
	out.RecordCode = result.Record.RecordCode
	return nil
}

func (s *Service) importRelatedLinks(ctx context.Context, req core.KBImportRequest, src string, codes []string, remapped map[string]string, lookup importLookup) error {
	resolveTarget := func(ref string) string {
		code := strings.ToUpper(strings.TrimSpace(ref))
		if mapped := remapped[code]; mapped != "" {
			return mapped
		}
		return code
	}
	if req.DryRun {
		for _, ref := range codes {
			code := resolveTarget(ref)
			var row sqlcgen.GetKBRecordByIDRow
			var err error
			if id, parseErr := uuid.Parse(code); parseErr == nil {
				row, err = sqlcgen.New(s.pool).GetKBRecordByID(ctx, sqlcgen.GetKBRecordByIDParams{
					TenantID: req.TenantID, RecordID: id,
				})
			} else {
				row, err = lookup(ctx, code)
			}
			if err == nil {
				err = ensureActive(row.DeletedAt)
			}
			if err != nil {
				return fmt.Errorf("related record %q: %w", ref, err)
			}
		}
		return nil
	}
	return store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		record, err := lockRecord(ctx, q, req.TenantID, src)
		if err != nil {
			return err
		}
		if err := ensureActive(record.DeletedAt); err != nil {
			return err
		}
		policy, err := categoryWritePolicy(ctx, tx, req.TenantID, record.CategorySlug, false)
		if err != nil {
			return err
		}
		if needsReview(policy, req.TrustTier) {
			return fmt.Errorf("links for category %q require explicit approval", record.CategorySlug)
		}
		targets := make([]string, 0, len(codes))
		for _, ref := range codes {
			targets = append(targets, resolveTarget(ref))
		}
		_, err = addRecordLinks(ctx, q, req.TenantID, record.RecordID, targets)
		return err
	})
}

package mcp

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

const (
	personaResourcePrefix      = "persona://l0/"
	mentalModelResourcePrefix  = "memory://mental-models/"
	latestDiaryResourceURI     = "memory://dreams/latest-diary"
	activeGraveyardResourceURI = "memory://graveyard/active"
	kbCategoriesResourceURI    = "kb://categories"
	kbRecordResourcePrefix     = "kb://records/"
)

func (s *Server) registerResources() {
	s.mcpServer.AddResourceTemplate(&mcp.ResourceTemplate{
		Name:        "L0 persona context",
		Description: "Read-only compiled L0 persona context for the specified mode.",
		URITemplate: personaResourcePrefix + "{mode}",
		MIMEType:    "application/json",
	}, s.personaResource)
	s.mcpServer.AddResourceTemplate(&mcp.ResourceTemplate{
		Name:        "Mental model",
		Description: "Synthesized L1 mental model Markdown page in the active scope.",
		URITemplate: mentalModelResourcePrefix + "{slug}",
		MIMEType:    "text/markdown",
	}, s.mentalModelResource)
	s.mcpServer.AddResourceTemplate(&mcp.ResourceTemplate{
		Name:        "Knowledge archive record",
		Description: "Full Markdown dossier with metadata, timeline log and links (supports old-code aliases).",
		URITemplate: kbRecordResourcePrefix + "{code}",
		MIMEType:    "text/markdown",
	}, s.kbRecordResource)
	s.mcpServer.AddResourceTemplate(&mcp.ResourceTemplate{
		Name:        "Agent skill file",
		Description: "Files belonging to Agent Skills served via io.modelcontextprotocol/skills.",
		URITemplate: skillURIScheme + "{+path}",
	}, s.skillResource)
	s.mcpServer.AddResourceTemplate(&mcp.ResourceTemplate{
		Name:        "Virtual memory filesystem",
		Description: "Read-only Markdown view over VitaCore memories, dossiers, mental models and transcripts.",
		URITemplate: vfsResourcePrefix + "{+path}",
		MIMEType:    "text/markdown",
	}, s.vfsResource)
	s.mcpServer.AddResource(&mcp.Resource{
		Name:        "Latest dream diary",
		Description: "Latest offline dream narrative diary (administrator/human review only; disabled in incognito).",
		URI:         latestDiaryResourceURI,
		MIMEType:    "text/markdown",
		Annotations: &mcp.Annotations{Audience: []mcp.Role{"user"}},
	}, s.latestDiaryResource)
	s.mcpServer.AddResource(&mcp.Resource{
		Name:        "Active graveyard",
		Description: "Active dead-end / failed-approach warnings in the current scope (JSON).",
		URI:         activeGraveyardResourceURI,
		MIMEType:    "application/json",
	}, s.activeGraveyardResource)
	s.mcpServer.AddResource(&mcp.Resource{
		Name:        "Knowledge archive categories",
		Description: "Live knowledge archive categories, field schemas, write policies and top tags (JSON).",
		URI:         kbCategoriesResourceURI,
		MIMEType:    "application/json",
	}, s.kbCategoriesResource)
}

func (s *Server) readPersonaContext(ctx context.Context, mode core.PersonaMode) (core.PersonaContext, error) {
	return s.readModelPersona(ctx, mode, "")
}

type modelPersonaInspector interface {
	GetPersonaContextForModel(context.Context, core.PersonaMode, string) (core.PersonaContext, error)
}

func (s *Server) readModelPersona(ctx context.Context, mode core.PersonaMode, modelID string) (core.PersonaContext, error) {
	if s.deps.Persona == nil {
		return core.PersonaContext{}, errors.New("persona service is unavailable")
	}
	var result core.PersonaContext
	var err error
	if inspector, ok := s.deps.Persona.(modelPersonaInspector); ok && modelID != "" {
		result, err = inspector.GetPersonaContextForModel(ctx, mode, modelID)
	} else {
		result, err = s.deps.Persona.GetPersonaContext(ctx, mode)
	}
	if err != nil {
		return result, err
	}
	result.ReadOnlyL0 = true
	return result, nil
}

func (s *Server) personaResource(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	uri := req.Params.URI
	mode, err := url.PathUnescape(strings.TrimPrefix(uri, personaResourcePrefix))
	if err != nil || mode == "" {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	result, err := s.readPersonaContext(ctx, core.PersonaMode(mode))
	if err != nil {
		return nil, err
	}
	return jsonResource(result)
}

func (s *Server) mentalModelResource(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	if s.deps.Governance == nil {
		return nil, errGovernanceUnavailable
	}
	uri := req.Params.URI
	slug, err := url.PathUnescape(strings.TrimPrefix(uri, mentalModelResourcePrefix))
	if err != nil || slug == "" {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	mode := s.resolveMode(ctx, "")
	scopes := core.ResolveEffectiveScopes(nil, s.effectivePolicyMode(mode), s.effectiveWorkForMode(ctx, false, mode))
	if len(scopes) == 0 {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	model, err := s.deps.Governance.GetMentalModel(ctx, s.tenant(ctx, ""), scopes, slug)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, fs.ErrNotExist) {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	if err != nil {
		return nil, err
	}
	if model == (core.MentalModelPage{}) {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	return textResource(model.MarkdownContent), nil
}

func (s *Server) latestDiaryResource(ctx context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	if s.incognito(ctx) {
		return nil, errors.New("dream diary is disabled in incognito")
	}
	if s.deps.Dream == nil {
		return nil, errDreamUnavailable
	}
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	diary, err := s.deps.Dream.LatestDiary(ctx, s.tenant(ctx, ""))
	if err != nil {
		return nil, err
	}
	return textResource(diary.NarrativeDiary), nil
}

func (s *Server) activeGraveyardResource(ctx context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	if s.deps.Governance == nil {
		return nil, errGovernanceUnavailable
	}
	mode := s.resolveMode(ctx, "")
	scopes := core.ResolveEffectiveScopes(nil, s.effectivePolicyMode(mode), s.effectiveWorkForMode(ctx, false, mode))
	if len(scopes) == 0 {
		return jsonResource([]core.GraveyardEntry{})
	}
	entries, err := s.deps.Governance.ListActiveGraveyard(ctx, s.tenant(ctx, ""), scopes, 0)
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []core.GraveyardEntry{}
	}
	return jsonResource(entries)
}

func (s *Server) kbCategoriesResource(ctx context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, errKBUnavailable
	}
	if s.incognito(ctx) {
		return nil, errors.New("archive categories disabled in incognito")
	}
	res, err := s.deps.KnowledgeBase.ListTaxonomy(ctx, s.tenant(ctx, ""), 50, s.effectiveHasWorkTools(ctx, false))
	if err != nil {
		return nil, err
	}
	return jsonResource(res)
}

func (s *Server) kbRecordResource(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, errKBUnavailable
	}
	uri := req.Params.URI
	code, err := url.PathUnescape(strings.TrimPrefix(uri, kbRecordResourcePrefix))
	if err != nil || strings.TrimSpace(code) == "" {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	mode := s.resolveMode(ctx, "")
	detail, err := s.deps.KnowledgeBase.GetRecord(ctx, core.KBGetRecordRequest{
		TenantID: s.tenant(ctx, ""), Ref: code, IncludeLinks: true,
		ActiveMode: s.effectivePolicyMode(mode), HasWorkTools: s.effectiveWorkForMode(ctx, false, mode),
	})
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, pgx.ErrNoRows) || errors.Is(err, fs.ErrNotExist) {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	if err != nil {
		return nil, err
	}
	if detail.Record.RecordCode == "" {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	return textResource(formatKBRecordMarkdown(detail)), nil
}

func formatKBRecordMarkdown(detail core.KBRecordDetail) string {
	r := detail.Record
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "record_code: %s\n", r.RecordCode)
	fmt.Fprintf(&b, "category: %s\n", r.CategorySlug)
	fmt.Fprintf(&b, "status: %s\n", r.Status)
	fmt.Fprintf(&b, "scope_domain: %s\n", r.ScopeDomain)
	fmt.Fprintf(&b, "version: v%d\n", r.CurrentVersion)
	if len(r.Tags) > 0 {
		fmt.Fprintf(&b, "tags: [%s]\n", strings.Join(r.Tags, ", "))
	}
	if !r.UpdatedAt.IsZero() {
		fmt.Fprintf(&b, "updated_at: %s\n", r.UpdatedAt.UTC().Format(time.RFC3339))
	}
	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "# %s (%s)\n\n", r.Title, r.RecordCode)
	if detail.RedirectedFrom != "" {
		fmt.Fprintf(&b, "> Redirected from `%s`.\n\n", detail.RedirectedFrom)
	}
	if strings.TrimSpace(r.Summary) != "" {
		fmt.Fprintf(&b, "> %s\n\n", r.Summary)
	}
	b.WriteString(r.BodyMarkdown)
	if !strings.HasSuffix(r.BodyMarkdown, "\n") {
		b.WriteByte('\n')
	}
	var metadata bytes.Buffer
	if raw := bytes.TrimSpace(r.Metadata); len(raw) > 0 && json.Indent(&metadata, raw, "", "  ") == nil {
		if value := metadata.String(); value != "{}" && value != "null" {
			fmt.Fprintf(&b, "\n## Metadata\n\n```json\n%s\n```\n", value)
		}
	}
	if len(detail.Entries) > 0 {
		b.WriteString("\n## Timeline Log\n\n")
		for _, entry := range detail.Entries {
			fmt.Fprintf(&b, "- %s (%s) %s\n", entry.CreatedAt.UTC().Format(time.RFC3339), entry.EntryKind,
				strings.ReplaceAll(entry.EntryText, "\n", "\n  "))
		}
	}
	if len(detail.OutgoingLinks) > 0 || len(detail.IncomingLinks) > 0 {
		b.WriteString("\n## Related Archives\n")
		for _, l := range detail.OutgoingLinks {
			fmt.Fprintf(&b, "- -> [%s] %s (%s)\n", l.PeerRecordCode, l.PeerTitle, l.RelationType)
		}
		for _, l := range detail.IncomingLinks {
			fmt.Fprintf(&b, "- <- [%s] %s (%s)\n", l.PeerRecordCode, l.PeerTitle, l.RelationType)
		}
	}
	return b.String()
}

// The SDK fills in each content item's URI and MIME type from its registration.
func textResource(text string) *mcp.ReadResourceResult {
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{Text: text}}}
}

func jsonResource(value any) (*mcp.ReadResourceResult, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return textResource(string(body)), nil
}

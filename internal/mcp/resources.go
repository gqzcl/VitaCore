package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

const (
	personaResourcePrefix      = "persona://l0/"
	mentalModelResourcePrefix  = "memory://mental-models/"
	latestDiaryResourceURI     = "memory://dreams/latest-diary"
	activeGraveyardResourceURI = "memory://graveyard/active"
)

func (s *Server) registerResources() {
	s.mcpServer.AddResourceTemplate(&mcp.ResourceTemplate{
		Name: "L0 persona context", URITemplate: personaResourcePrefix + "{mode}", MIMEType: "application/json",
	}, s.personaResource)
	s.mcpServer.AddResourceTemplate(&mcp.ResourceTemplate{
		Name: "Mental model", URITemplate: mentalModelResourcePrefix + "{slug}", MIMEType: "text/markdown",
	}, s.mentalModelResource)
	s.mcpServer.AddResource(&mcp.Resource{
		Name: "Latest dream diary", URI: latestDiaryResourceURI, MIMEType: "text/markdown",
		Annotations: &mcp.Annotations{Audience: []mcp.Role{"user"}},
	}, s.latestDiaryResource)
	s.mcpServer.AddResource(&mcp.Resource{
		Name: "Active graveyard", URI: activeGraveyardResourceURI, MIMEType: "application/json",
	}, s.activeGraveyardResource)
}

func (s *Server) readPersonaContext(ctx context.Context, mode core.PersonaMode) (core.PersonaContext, error) {
	if s.deps.Persona == nil {
		return core.PersonaContext{}, errors.New("persona service is unavailable")
	}
	result, err := s.deps.Persona.GetPersonaContext(ctx, mode)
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
	model, err := s.deps.Governance.GetMentalModel(ctx, s.tenant(""), nil, slug)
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
	if s.deps.Dream == nil {
		return nil, errDreamUnavailable
	}
	diary, err := s.deps.Dream.LatestDiary(ctx, s.tenant(""))
	if err != nil {
		return nil, err
	}
	return textResource(diary.NarrativeDiary), nil
}

func (s *Server) activeGraveyardResource(ctx context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	if s.deps.Governance == nil {
		return nil, errGovernanceUnavailable
	}
	entries, err := s.deps.Governance.ListActiveGraveyard(ctx, s.tenant(""), nil, 0)
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []core.GraveyardEntry{}
	}
	return jsonResource(entries)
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

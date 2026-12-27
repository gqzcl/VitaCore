package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

func testValidityWindow() (time.Time, time.Time) {
	from := time.Date(2026, 10, 1, 9, 30, 0, 0, time.UTC)
	return from, from.Add(time.Hour)
}

func checkExtendedTools(t *testing.T, ctx context.Context, session *mcp.ClientSession, deps Dependencies, memory *testMemory, governance *testGovernance, dream *testDream, spoofed core.TrustTier) {
	t.Helper()
	tenant := deps.Config.TenantID
	scopes := []string{"work", "project"}
	mode := core.ModeWorkEngineering
	brief := callTool[core.MemoryBriefing](t, ctx, session, "memory_briefing", map[string]any{
		"topic": "project", "scopes": scopes, "mode": mode, "has_work_tools": true, "tenant_id": "alternate",
	})
	checkForwarded(t, governance.briefings, core.MemoryBriefingRequest{
		TenantID: "alternate", Topic: "project", AllowedScopes: scopes, ActiveMode: mode, HasWorkTools: true,
	})
	if brief.TenantID != "alternate" || len(brief.KeyFacts) != 1 {
		t.Errorf("memory_briefing returned %+v", brief)
	}

	from, to := testValidityWindow()
	graph := callTool[core.GraphQueryResult](t, ctx, session, "query_graph", map[string]any{
		"query_text": "VitaCore", "scopes": scopes, "mode": mode, "has_work_tools": true,
		"as_of": from.Format(time.RFC3339), "max_depth": 2, "max_results": 15,
	})
	checkForwarded(t, governance.graphs, core.GraphQueryRequest{
		TenantID: tenant, QueryText: "VitaCore", AllowedScopes: scopes, ActiveMode: mode, HasWorkTools: true,
		AsOfTime: &from, MaxDepth: 2, MaxResults: 15,
	})
	if len(graph.Edges) != 1 || graph.Edges[0].EdgeID != "edge-1" {
		t.Errorf("query_graph returned %+v", graph)
	}
	expectToolError(t, ctx, session, "query_graph", map[string]any{"query_text": "test", "as_of": "yesterday"}, "")
	expectToolError(t, ctx, session, "query_graph", map[string]any{"query_text": " "}, "query_text")
	if len(governance.graphs) != 0 {
		t.Error("an invalid graph query reached the governance service")
	}

	found := callTool[deadEndsResult](t, ctx, session, "check_dead_ends", map[string]any{
		"query": "database", "scopes": scopes, "max_results": 7, "tenant_id": "alternate",
	})
	checkForwarded(t, memory.graveyardSearches, graveyardRequest{Tenant: "alternate", Query: "database", Scopes: scopes, Limit: 7})
	if len(found.Entries) != 1 || found.Entries[0].RuleID != "search-1" {
		t.Errorf("graveyard search returned %+v", found)
	}
	listed := callTool[deadEndsResult](t, ctx, session, "check_dead_ends", map[string]any{"scopes": scopes, "max_results": 4})
	checkForwarded(t, governance.graveyards, graveyardRequest{Tenant: tenant, Scopes: scopes, Limit: 4})
	if len(listed.Entries) != 1 || listed.Entries[0].RuleID != "active-1" {
		t.Errorf("graveyard listing returned %+v", listed)
	}

	for _, diary := range []any{nil, false, true} {
		args := map[string]any{"dream_run_id": "run-2", "tenant_id": "alternate"}
		if diary != nil {
			args["include_human_diary"] = diary
		}
		inspected := callTool[core.DreamInspectResult](t, ctx, session, "dream_inspect", args)
		include := diary == true
		checkForwarded(t, dream.inspections, dreamInspection{Tenant: "alternate", RunID: "run-2", IncludeHumanDiary: include})
		wantDiary := ""
		if include {
			wantDiary = "# Dream diary"
		}
		if inspected.NarrativeDiary != wantDiary || len(inspected.Proposals) != 1 ||
			string(inspected.Proposals[0].AfterState) != `{"confidence":0.9}` {
			t.Errorf("dream_inspect returned %+v", inspected)
		}
	}
	rawDream, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "dream_inspect", Arguments: map[string]any{"dream_run_id": "run-2", "include_human_diary": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if text := modelText(t, "dream_inspect", rawDream); strings.Contains(text, "Dream diary") ||
		!strings.Contains(text, "```diff\n--- a/memory_episodes") {
		t.Error("dream model text must show the formatted diff without the human diary")
	}

	for _, change := range []json.RawMessage{json.RawMessage(`{"count":9007199254740993}`), json.RawMessage(`"rewrite the summary"`)} {
		proposal := callTool[core.MemoryEditProposalResult](t, ctx, session, "propose_memory_edit", map[string]any{
			"target_table": "memory_episodes", "target_id": "episode-1", "scope_domain": "work", "tenant_id": "alternate",
			"proposed_change": change, "reason": "correct a project detail", "trust_tier": spoofed, "source_trust_tier": spoofed,
		})
		checkForwarded(t, governance.proposals, core.MemoryEditProposalInput{
			TenantID: "alternate", TargetTable: "memory_episodes", TargetID: "episode-1", ScopeDomain: "work",
			ProposedChange: change, Reason: "correct a project detail", TrustTier: deps.DefaultTrustTier,
		})
		if proposal.Status != "pending" || proposal.ProposalID != "proposal-1" {
			t.Errorf("propose_memory_edit returned %+v", proposal)
		}
	}
	for _, target := range []string{"L0", "l0_persona", `public."PERSONA_REVISIONS"`, "style_anchors", "persona-repo/persona.yaml", "immutable_rules.yaml"} {
		expectToolError(t, ctx, session, "propose_memory_edit", map[string]any{
			"target_table": target, "proposed_change": "replace", "reason": "test",
		}, "read-only")
	}
	for _, field := range []string{"target_id", "scope_domain"} {
		expectToolError(t, ctx, session, "propose_memory_edit", map[string]any{
			"target_table": "memory_episodes", field: "persona://l0/casual_chat", "proposed_change": "replace", "reason": "test",
		}, "read-only")
	}
	expectToolError(t, ctx, session, "propose_memory_edit", map[string]any{
		"target_table": "memory_episodes", "proposed_change": []string{"invalid"}, "reason": "test",
	}, "proposed_change")
	if len(governance.proposals) != 0 {
		t.Error("an invalid edit reached the governance service")
	}

	queued := callTool[core.DreamTriggerResult](t, ctx, session, "dream_trigger", map[string]any{
		"from": from.Format(time.RFC3339), "to": to.Format(time.RFC3339), "tenant_id": "alternate",
	})
	checkForwarded(t, dream.triggers, core.DreamTriggerRequest{TenantID: "alternate", From: &from, To: &to})
	if queued.JobID != "job-1" {
		t.Errorf("dream_trigger returned %+v", queued)
	}
	callTool[core.DreamTriggerResult](t, ctx, session, "dream_trigger", nil)
	checkForwarded(t, dream.triggers, core.DreamTriggerRequest{TenantID: tenant})

	for _, action := range []string{"accept", "partial_accept", "reject"} {
		args := map[string]any{"dream_run_id": "run-2", "action": action}
		var exclude []string
		wantTenant := tenant
		if action == "partial_accept" {
			exclude = []string{"proposal-2"}
			args["exclude_proposal_ids"] = exclude
			args["tenant_id"] = "alternate"
			wantTenant = "alternate"
		}
		decision := callTool[dreamDecisionResult](t, ctx, session, "dream_decide", args)
		checkForwarded(t, dream.decisions, dreamDecisionInput{
			DreamRunID: "run-2", Action: action, ExcludeProposalIDs: exclude, TenantID: wantTenant,
		})
		if decision != (dreamDecisionResult{DreamRunID: "run-2", Action: action}) {
			t.Errorf("dream_decide returned %+v", decision)
		}
	}
	expectToolError(t, ctx, session, "dream_decide", map[string]any{"dream_run_id": "run-2", "action": "delete"}, "action")
	if len(dream.decisions) != 0 {
		t.Error("an invalid decision reached the dream service")
	}

	synthesis := callTool[core.ReflectSynthesisResult](t, ctx, session, "reflect_synthesis", map[string]any{
		"topic": "postgres", "scopes": scopes, "mode": mode, "has_work_tools": true, "tenant_id": "alternate",
	})
	checkForwarded(t, governance.syntheses, core.ReflectSynthesisRequest{
		TenantID: "alternate", Topic: "postgres", AllowedScopes: scopes, ActiveMode: mode, HasWorkTools: true,
	})
	if synthesis.Topic != "postgres" || synthesis.StagedProposal != "proposal-1" {
		t.Errorf("reflect_synthesis returned %+v", synthesis)
	}
}

func checkResources(t *testing.T, ctx context.Context, session *mcp.ClientSession, admin bool, tenant string, persona *testPersona, governance *testGovernance, dream *testDream, kb *testKB) {
	t.Helper()
	list, err := session.ListResources(ctx, nil)
	if err != nil || len(list.Resources) != 3 {
		t.Fatalf("resources/list = %+v (%v)", list, err)
	}
	diaryIndex := slices.IndexFunc(list.Resources, func(resource *mcp.Resource) bool {
		return resource.URI == latestDiaryResourceURI
	})
	if diaryIndex < 0 {
		t.Fatal("latest dream diary resource missing")
	}
	annotations := list.Resources[diaryIndex].Annotations
	if annotations == nil || !slices.Equal(annotations.Audience, []mcp.Role{"user"}) {
		t.Errorf("latest dream diary annotations = %+v", annotations)
	}
	for _, resource := range list.Resources {
		if strings.TrimSpace(resource.Description) == "" {
			t.Errorf("resource %s missing description", resource.URI)
		}
	}
	templates, err := session.ListResourceTemplates(ctx, nil)
	if err != nil || len(templates.ResourceTemplates) != 5 {
		t.Fatalf("resources/templates/list = %+v (%v)", templates, err)
	}
	for _, template := range templates.ResourceTemplates {
		if strings.TrimSpace(template.Description) == "" {
			t.Errorf("template %s missing description", template.URITemplate)
		}
		if template.URITemplate != "persona://l0/{mode}" &&
			template.URITemplate != "memory://mental-models/{slug}" &&
			template.URITemplate != "kb://records/{code}" &&
			template.URITemplate != "skill://{+path}" &&
			template.URITemplate != "vitacore://fs/{+path}" {
			t.Errorf("unexpected template %s", template.URITemplate)
		}
	}

	body := readResource(t, ctx, session, "persona://l0/work_engineering", "application/json")
	checkForwarded(t, persona.modes, core.ModeWorkEngineering)
	var personaContext core.PersonaContext
	if err := json.Unmarshal([]byte(body), &personaContext); err != nil || !personaContext.ReadOnlyL0 ||
		personaContext.DisplayName != "Test persona" || personaContext.ActiveMode != core.ModeWorkEngineering {
		t.Errorf("persona resource = %s (%v)", body, err)
	}
	body = readResource(t, ctx, session, "memory://mental-models/%E6%A3%80%E7%B4%A2", "text/markdown")
	scopes := core.ResolveEffectiveScopes(nil, "", false)
	checkForwarded(t, governance.models, mentalModelRequest{Tenant: tenant, Scopes: scopes, Slug: "检索"})
	if body != "# Mental model" {
		t.Errorf("mental model resource = %q", body)
	}
	if admin {
		body = readResource(t, ctx, session, "memory://dreams/latest-diary", "text/markdown")
		checkForwarded(t, dream.diaries, tenant)
		if body != "# Dream diary" {
			t.Errorf("dream diary resource = %q", body)
		}
	} else {
		if _, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: latestDiaryResourceURI}); err == nil || !strings.Contains(err.Error(), "administrator authorization required") {
			t.Errorf("agent diary resource: %v", err)
		}
		expectToolError(t, ctx, session, "dream_inspect", map[string]any{"include_human_diary": true}, "administrator authorization required")
		if len(dream.diaries)+len(dream.inspections) != 0 {
			t.Fatal("agent read human diary")
		}
	}
	body = readResource(t, ctx, session, "memory://graveyard/active", "application/json")
	checkForwarded(t, governance.graveyards, graveyardRequest{Tenant: tenant, Scopes: scopes})
	var entries []core.GraveyardEntry
	if err := json.Unmarshal([]byte(body), &entries); err != nil || len(entries) != 1 || entries[0].RuleID != "active-1" {
		t.Errorf("graveyard resource = %s (%v)", body, err)
	}
	for _, slug := range []string{"missing", "empty"} {
		uri := "memory://mental-models/" + slug
		_, err = session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		var rpcErr *jsonrpc.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != mcp.CodeResourceNotFound || rpcErr.Message != "Resource not found" {
			t.Errorf("%s: expected SDK resource-not-found error, got %v", uri, err)
		}
		checkForwarded(t, governance.models, mentalModelRequest{Tenant: tenant, Scopes: scopes, Slug: slug})
	}
	body = readResource(t, ctx, session, "kb://categories", "application/json")
	checkForwarded(t, kb.taxonomies, tenant)
	var tax core.KBTaxonomyResult
	if err := json.Unmarshal([]byte(body), &tax); err != nil || len(tax.Categories) != 1 || tax.Categories[0].CodePrefix != "TECH" {
		t.Errorf("kb categories resource = %s (%v)", body, err)
	}
	body = readResource(t, ctx, session, "vitacore://fs/INDEX.md", "text/markdown")
	if !strings.Contains(body, "# VitaCore Index") {
		t.Errorf("vfs INDEX resource = %q", body)
	}
	if _, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "vitacore://fs/missing.md"}); err == nil {
		t.Error("expected missing vfs resource error")
	}
	body = readResource(t, ctx, session, "kb://records/TECH-0001", "text/markdown")
	checkForwarded(t, kb.gets, tenant+":TECH-0001")
	for _, want := range []string{"# Test Archive (TECH-0001)", "## Metadata\n\n```json", `"owner": "me"`, "## Timeline Log", "2026-12-02T12:00:00Z (milestone) Archive opened"} {
		if !strings.Contains(body, want) {
			t.Errorf("kb record resource missing %q in %q", want, body)
		}
	}
	body = readResource(t, ctx, session, "kb://records/OLD-0001", "text/markdown")
	checkForwarded(t, kb.gets, tenant+":OLD-0001")
	if !strings.Contains(body, "# Test Archive (TECH-0001)") || !strings.Contains(body, "> Redirected from `OLD-0001`.") {
		t.Errorf("kb record alias resource = %q", body)
	}
	_, err = session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "kb://records/MISSING-9999"})
	var kbNotFound *jsonrpc.Error
	if !errors.As(err, &kbNotFound) || kbNotFound.Code != mcp.CodeResourceNotFound {
		t.Errorf("expected resource-not-found for missing KB record, got %v", err)
	}
	checkForwarded(t, kb.gets, tenant+":MISSING-9999")
}

func connectStatelessMCP(t *testing.T, deps Dependencies) (context.Context, *mcp.ClientSession) {
	t.Helper()
	handler := NewServer(deps).HTTPHandler()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: "http://127.0.0.1/mcp", HTTPClient: &http.Client{Transport: handlerTransport{t: t, handler: handler}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return ctx, session
}

func TestBootstrapSession(t *testing.T) {
	deps, _, persona := testDependencies(core.TrustAssistantDerived)
	governance, _ := addPhase23Services(&deps)
	ctx, session := connectStatelessMCP(t, deps)
	scopes := []string{"work", "personal_life"}

	// Omitting include_shell defaults to true and returns the full compiled shell.
	full := callTool[core.BootstrapSessionResult](t, ctx, session, "bootstrap_session", map[string]any{
		"mode": core.ModeWorkEngineering, "tenant_id": "alternate", "topic": "project", "scopes": scopes,
	})
	checkForwarded(t, persona.modes, core.ModeWorkEngineering)
	checkForwarded(t, governance.briefings, core.MemoryBriefingRequest{
		TenantID: deps.Config.TenantID, Topic: "project", AllowedScopes: scopes, ActiveMode: core.ModeWorkEngineering, HasWorkTools: true,
	})
	if !full.StatelessMode || !full.Persona.ReadOnlyL0 || full.Persona.ActiveMode != core.ModeWorkEngineering ||
		full.CompiledShell != "人格正文 work_engineering" || full.Persona.StaticShell != "" || full.TokenEstimate != core.EstimateTokens(full.CompiledShell) || full.RecommendedNext == "" ||
		!slices.Equal(full.ActiveScopes, scopes) || len(full.MentalModels) != 1 || full.MentalModels[0].TopicSlug != "project" ||
		len(full.KeyFacts) != 1 || full.KeyFacts[0].Content != "Project fact" || len(full.DeadEnds) != 1 || full.DeadEnds[0].RuleID != "briefing-1" {
		t.Errorf("full bootstrap returned %+v", full)
	}

	// Compact bootstrap retains the effective mode and uses the shorter persona text.
	compact := callTool[core.BootstrapSessionResult](t, ctx, session, "bootstrap_session", map[string]any{"compact": true})
	checkForwarded(t, persona.modes, core.ModeCasualChat)
	checkForwarded(t, governance.briefings, core.MemoryBriefingRequest{TenantID: deps.Config.TenantID, ActiveMode: core.ModeCasualChat})
	if !compact.StatelessMode || compact.Persona.ActiveMode != core.ModeCasualChat || compact.CompiledShell != "简要人格 casual_chat" || compact.Persona.StaticShell != "" {
		t.Errorf("compact bootstrap returned %+v", compact)
	}

	// Explicit include_shell=false skips the shell and keeps TokenEstimate=0.
	noShell := callTool[core.BootstrapSessionResult](t, ctx, session, "bootstrap_session", map[string]any{"include_shell": false})
	checkForwarded(t, persona.modes, core.ModeCasualChat)
	checkForwarded(t, governance.briefings, core.MemoryBriefingRequest{TenantID: deps.Config.TenantID, ActiveMode: core.ModeCasualChat})
	if noShell.CompiledShell != "" || noShell.TokenEstimate != 0 || noShell.Persona.StaticShell != "" {
		t.Errorf("include_shell=false returned %+v", noShell)
	}
}

func TestCommitMemory(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	memory := &testTurnIngestor{calls: make(chan turnIngestCall, 8), insertCounts: make(chan int, 3)}
	deps.Memory = memory
	ctx, session := connectStatelessMCP(t, deps)
	args := map[string]any{
		"session_id": "session-1", "scope_domain": "work", "channel": "test-channel",
		"summary": "Summary fallback",
		"turns": []map[string]any{
			{"content": " CPU L0 cache notes are in persona-repo "},
			{"role": "assistant", "content": "Project answer"},
			{"role": "tool", "content": "Project tool output"},
			{"role": "user", "content": "Project confirmation"},
			{"role": "user", "content": " \n\t"},
		},
	}
	wantTurns := []core.TurnIngestRecord{
		{Role: "user", RawContent: " CPU L0 cache notes are in persona-repo ", TrustTier: core.TrustAssistantDerived},
		{Role: "assistant", RawContent: "Project answer", TrustTier: core.TrustAssistantDerived},
		{Role: "tool", RawContent: "Project tool output", TrustTier: core.TrustExternalUntrusted},
		{Role: "user", RawContent: "Project confirmation", TrustTier: core.TrustAssistantDerived},
	}
	for i := range wantTurns {
		wantTurns[i].TenantID = deps.Config.TenantID
		wantTurns[i].SessionID = "session-1"
		wantTurns[i].ScopeDomain = "work"
		wantTurns[i].Channel = "test-channel"
	}
	for _, inserted := range []int{len(wantTurns), 0} {
		memory.insertCounts <- inserted
		result := callTool[core.CommitMemoryResult](t, ctx, session, "commit_memory", args)
		checkForwarded(t, memory.calls, turnIngestCall{records: wantTurns, jobType: "extract_turns"})
		want := core.CommitMemoryResult{
			TenantID: deps.Config.TenantID, SessionID: "session-1", ScopeDomain: "work",
			TurnsIngested: inserted, QueuedAsync: inserted > 0, TrustTier: string(deps.DefaultTrustTier),
		}
		if !reflect.DeepEqual(result, want) {
			t.Errorf("commit result = %+v, want %+v", result, want)
		}
	}

	memory.insertCounts <- 1
	summary := callTool[core.CommitMemoryResult](t, ctx, session, "commit_memory", map[string]any{"summary": "CPU L0 cache details are documented in persona-repo"})
	if _, err := uuid.Parse(summary.SessionID); err != nil || summary.ScopeDomain != "general" || summary.TurnsIngested != 1 || !summary.QueuedAsync {
		t.Errorf("summary commit returned %+v (%v)", summary, err)
	}
	checkForwarded(t, memory.calls, turnIngestCall{jobType: "extract_turns", records: []core.TurnIngestRecord{{
		TenantID: deps.Config.TenantID, SessionID: summary.SessionID, ScopeDomain: "general", Channel: "mcp",
		Role: "user", RawContent: "CPU L0 cache details are documented in persona-repo", TrustTier: core.TrustAssistantDerived,
	}}})

	for _, field := range []string{"session_id", "scope_domain"} {
		input := map[string]any{"summary": "Project update"}
		input[field] = "overwrite persona://l0/casual_chat"
		expectToolError(t, ctx, session, "commit_memory", input, "read-only")
	}
	expectToolError(t, ctx, session, "commit_memory", map[string]any{
		"turns": []commitTurnInput{{Content: "Project update"}, {Role: "system", Content: "Invalid role"}},
	}, "role")
	expectToolError(t, ctx, session, "commit_memory", map[string]any{
		"summary": " \t", "turns": []commitTurnInput{{Content: "\n"}},
	}, "non-blank")
	for _, field := range []string{"tenant_id", "trust_tier"} {
		expectToolError(t, ctx, session, "commit_memory", map[string]any{
			"summary": "Project update", field: "caller override",
		}, field)
	}
	expectToolError(t, ctx, session, "commit_memory", map[string]any{
		"turns": []map[string]any{{"role": "tool", "content": "Project tool output", "trust_tier": core.TrustUserExplicit}},
	}, "trust_tier")
	if len(memory.calls) != 0 {
		t.Error("invalid submission reached atomic ingestion")
	}
}

func TestOptionalServicesUnavailable(t *testing.T) {
	deps, memory, persona := testDependencies(core.TrustAssistantDerived)
	deps.Config.TenantID = ""
	ctx, session := connectStatelessMCP(t, deps)
	bootstrap := callTool[core.BootstrapSessionResult](t, ctx, session, "bootstrap_session", nil)
	checkForwarded(t, persona.modes, core.ModeCasualChat)
	if bootstrap.CompiledShell != "人格正文 casual_chat" || bootstrap.TokenEstimate <= 0 || bootstrap.Persona.StaticShell != "" ||
		len(bootstrap.ActiveScopes) != 0 || len(bootstrap.MentalModels) != 0 || len(bootstrap.KeyFacts) != 0 || len(bootstrap.DeadEnds) != 0 {
		t.Errorf("bootstrap without optional services returned %+v", bootstrap)
	}
	noShell := callTool[core.BootstrapSessionResult](t, ctx, session, "bootstrap_session", map[string]any{"include_shell": false})
	checkForwarded(t, persona.modes, core.ModeCasualChat)
	if noShell.CompiledShell != "" || noShell.TokenEstimate != 0 || noShell.Persona.StaticShell != "" {
		t.Errorf("bootstrap(include_shell=false) without optional services returned %+v", noShell)
	}

	callTool[deadEndsResult](t, ctx, session, "check_dead_ends", map[string]any{"query": "database"})
	checkForwarded(t, memory.graveyardSearches, graveyardRequest{
		Tenant: core.DefaultTenantID, Query: "database", Scopes: core.ResolveEffectiveScopes(nil, "", false),
	})
	for _, test := range []struct {
		name string
		args map[string]any
		want error
	}{
		{"memory_briefing", nil, errGovernanceUnavailable},
		{"query_graph", map[string]any{"query_text": "test"}, errGovernanceUnavailable},
		{"check_dead_ends", nil, errGovernanceUnavailable},
		{"propose_memory_edit", map[string]any{"target_table": "memory_episodes", "proposed_change": "edit", "reason": "test"}, errGovernanceUnavailable},
		{"reflect_synthesis", map[string]any{"topic": "test"}, errGovernanceUnavailable},
		{"dream_inspect", nil, errDreamUnavailable},
		{"dream_trigger", nil, errDreamUnavailable},
		{"dream_decide", map[string]any{"dream_run_id": "run-2", "action": "reject"}, errDreamUnavailable},
		{"kb_list_categories", nil, errKBUnavailable},
		{"kb_search", map[string]any{"query": "test"}, errKBUnavailable},
		{"kb_get_record", map[string]any{"record_code": "TECH-0001"}, errKBUnavailable},
		{"kb_append_entry", map[string]any{"record_code": "TECH-0001", "entry_text": "Test note"}, errKBUnavailable},
		{"kb_delete_record", map[string]any{"record_code": "TECH-0001"}, errKBUnavailable},
		{"kb_restore_record", map[string]any{"record_code": "TECH-0001"}, errKBUnavailable},
		{"kb_list_proposals", nil, errKBUnavailable},
		{"kb_review_proposal", map[string]any{"proposal_id": "proposal-1", "action": "approve"}, errKBUnavailable},
		{"kb_delete_category", map[string]any{"slug": "tech"}, errKBUnavailable},
		{"kb_link_graph", nil, errKBUnavailable},
		{"kb_export_bundle", nil, errKBUnavailable},
		{"kb_import_bundle", map[string]any{"items": []core.KBImportItemInput{{Title: "Imported"}}}, errKBUnavailable},
	} {
		expectToolError(t, ctx, session, test.name, test.args, test.want.Error())
	}
	for uri, want := range map[string]error{
		"memory://mental-models/retrieval": errGovernanceUnavailable,
		"memory://graveyard/active":        errGovernanceUnavailable,
		"memory://dreams/latest-diary":     errDreamUnavailable,
		"kb://categories":                  errKBUnavailable,
		"kb://records/TECH-0001":           errKBUnavailable,
	} {
		if _, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri}); err == nil || !strings.Contains(err.Error(), want.Error()) {
			t.Errorf("%s: wanted %q, got %v", uri, want, err)
		}
	}
}

func expectToolError(t *testing.T, ctx context.Context, session *mcp.ClientSession, name string, args map[string]any, message string) {
	t.Helper()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || !result.IsError || len(result.Content) != 1 {
		t.Fatalf("%s: expected tool error, got %+v (%v)", name, result, err)
	}
	if text, ok := result.Content[0].(*mcp.TextContent); !ok || !strings.Contains(text.Text, message) {
		t.Errorf("%s: expected error containing %q, got %+v", name, message, result.Content[0])
	}
}

func readResource(t *testing.T, ctx context.Context, session *mcp.ClientSession, uri, mime string) string {
	t.Helper()
	result, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("ReadResource(%q): %v", uri, err)
	}
	if len(result.Contents) != 1 || result.Contents[0].URI != uri || result.Contents[0].MIMEType != mime {
		t.Fatalf("ReadResource(%q): incorrect content metadata: %+v", uri, result)
	}
	return result.Contents[0].Text
}

func checkForwarded[T any](t *testing.T, calls <-chan T, want T) {
	t.Helper()
	if got := received(t, calls); !reflect.DeepEqual(got, want) {
		t.Errorf("forwarded input = %#v, want %#v", got, want)
	}
}

type graveyardRequest struct {
	Tenant string
	Query  string
	Scopes []string
	Limit  int
}

type turnIngestCall struct {
	records []core.TurnIngestRecord
	jobType string
}

type testTurnIngestor struct {
	core.MemoryService
	calls        chan turnIngestCall
	insertCounts chan int
}

func (m *testTurnIngestor) IngestTurnsAtomic(_ context.Context, records []core.TurnIngestRecord, jobType string) (int, error) {
	m.calls <- turnIngestCall{records: records, jobType: jobType}
	select {
	case inserted := <-m.insertCounts:
		return inserted, nil
	default:
		return 0, errors.New("unexpected ingestion call")
	}
}

func (m *testMemory) SearchGraveyard(_ context.Context, tenant string, scopes []string, query string, limit int) ([]core.GraveyardEntry, error) {
	m.graveyardSearches <- graveyardRequest{Tenant: tenant, Query: query, Scopes: scopes, Limit: limit}
	return []core.GraveyardEntry{{RuleID: "search-1"}}, nil
}

type mentalModelRequest struct {
	Tenant string
	Scopes []string
	Slug   string
}

type testGovernance struct {
	core.GovernanceService
	briefings  chan core.MemoryBriefingRequest
	graphs     chan core.GraphQueryRequest
	graveyards chan graveyardRequest
	models     chan mentalModelRequest
	proposals  chan core.MemoryEditProposalInput
	syntheses  chan core.ReflectSynthesisRequest
}

func (g *testGovernance) Briefing(_ context.Context, in core.MemoryBriefingRequest) (core.MemoryBriefing, error) {
	g.briefings <- in
	return core.MemoryBriefing{
		TenantID: in.TenantID, ActiveScopes: core.ResolveEffectiveScopes(in.AllowedScopes, in.ActiveMode, in.HasWorkTools),
		MentalModels: []core.MentalModelPage{{TopicSlug: "project"}}, KeyFacts: []core.MemoryItem{{Content: "Project fact"}},
		DeadEnds: []core.GraveyardEntry{{RuleID: "briefing-1"}},
	}, nil
}

func (g *testGovernance) QueryGraph(_ context.Context, in core.GraphQueryRequest) (core.GraphQueryResult, error) {
	g.graphs <- in
	return core.GraphQueryResult{Edges: []core.GraphEdgeDetail{{EdgeID: "edge-1"}}}, nil
}

func (g *testGovernance) ListActiveGraveyard(_ context.Context, tenant string, scopes []string, limit int) ([]core.GraveyardEntry, error) {
	g.graveyards <- graveyardRequest{Tenant: tenant, Scopes: scopes, Limit: limit}
	return []core.GraveyardEntry{{RuleID: "active-1"}}, nil
}

func (g *testGovernance) GetMentalModel(_ context.Context, tenant string, scopes []string, slug string) (core.MentalModelPage, error) {
	g.models <- mentalModelRequest{Tenant: tenant, Scopes: scopes, Slug: slug}
	switch slug {
	case "missing":
		return core.MentalModelPage{}, fmt.Errorf("lookup: %w", sql.ErrNoRows)
	case "empty":
		return core.MentalModelPage{}, nil
	default:
		return core.MentalModelPage{TopicSlug: slug, MarkdownContent: "# Mental model"}, nil
	}
}

func (g *testGovernance) ProposeMemoryEdit(_ context.Context, in core.MemoryEditProposalInput) (core.MemoryEditProposalResult, error) {
	g.proposals <- in
	return core.MemoryEditProposalResult{ProposalID: "proposal-1", Status: "pending"}, nil
}

func (g *testGovernance) ReflectSynthesis(_ context.Context, in core.ReflectSynthesisRequest) (core.ReflectSynthesisResult, error) {
	g.syntheses <- in
	return core.ReflectSynthesisResult{Topic: in.Topic, StagedProposal: "proposal-1"}, nil
}

type dreamInspection struct {
	Tenant            string
	RunID             string
	IncludeHumanDiary bool
}

type testDream struct {
	core.DreamService
	inspections chan dreamInspection
	diaries     chan string
	triggers    chan core.DreamTriggerRequest
	decisions   chan dreamDecisionInput
}

func (d *testDream) InspectWithOptions(_ context.Context, tenant, runID string, includeHumanDiary bool) (core.DreamInspectResult, error) {
	d.inspections <- dreamInspection{Tenant: tenant, RunID: runID, IncludeHumanDiary: includeHumanDiary}
	return core.DreamInspectResult{
		// Return the diary even when omitted to check the MCP boundary itself.
		NarrativeDiary: "# Dream diary",
		UnifiedDiffMD:  "--- a/memory_episodes\n+++ b/memory_episodes\n",
		Proposals: []core.DreamProposalView{{
			ProposalID: "proposal-1", AfterState: json.RawMessage(`{"confidence":0.9}`),
		}},
	}, nil
}

func (d *testDream) LatestDiary(_ context.Context, tenant string) (core.DreamInspectResult, error) {
	d.diaries <- tenant
	return core.DreamInspectResult{NarrativeDiary: "# Dream diary"}, nil
}

func (d *testDream) TriggerAsync(_ context.Context, in core.DreamTriggerRequest) (core.DreamTriggerResult, error) {
	d.triggers <- in
	return core.DreamTriggerResult{JobID: "job-1"}, nil
}

func (d *testDream) ApplyDecisionForTenant(_ context.Context, tenant, runID, action string, exclude []string) error {
	d.decisions <- dreamDecisionInput{TenantID: tenant, DreamRunID: runID, Action: action, ExcludeProposalIDs: exclude}
	return nil
}

func (d *testDream) RollbackForTenant(context.Context, string, string) error {
	return errors.New("unexpected dream rollback")
}

func addPhase23Services(deps *Dependencies) (*testGovernance, *testDream) {
	governance := &testGovernance{
		briefings: make(chan core.MemoryBriefingRequest, 8), graphs: make(chan core.GraphQueryRequest, 8),
		graveyards: make(chan graveyardRequest, 8), models: make(chan mentalModelRequest, 8),
		proposals: make(chan core.MemoryEditProposalInput, 8), syntheses: make(chan core.ReflectSynthesisRequest, 8),
	}
	dream := &testDream{
		inspections: make(chan dreamInspection, 8), diaries: make(chan string, 8),
		triggers: make(chan core.DreamTriggerRequest, 8), decisions: make(chan dreamDecisionInput, 8),
	}
	deps.Governance, deps.Dream = governance, dream
	return governance, dream
}

func (d *testDream) ListPending(_ context.Context, tenant, after string, limit int) (core.PendingDreams, error) {
	return core.PendingDreams{Runs: []core.PendingDream{{DreamRunID: "run-2", PendingCount: 2}}}, nil
}

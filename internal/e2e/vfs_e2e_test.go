package e2e_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
	vmcp "github.com/vitacore/vitacore/internal/mcp"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/vfs"
)

func connectVFSMCP(t *testing.T, ctx context.Context, endpoint string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "vfs-e2e", Version: "1.0.0"}, nil)
	if err := mcp.AddSendingCustomMethod[*vmcp.ReadResourceDirectoryParams, *vmcp.ReadResourceDirectoryResult](client, "resources/directory/read"); err != nil {
		t.Fatalf("register resources/directory/read: %v", err)
	}
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect VFS MCP (%s): %v", endpoint, err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

type vfsToolOut struct {
	Op   string              `json:"op"`
	List *core.VFSListResult `json:"list,omitempty"`
	Read *core.VFSReadResult `json:"read,omitempty"`
	Grep *core.VFSGrepResult `json:"grep,omitempty"`
}

func TestVirtualMarkdownFilesystemE2E(t *testing.T) {
	application, tenant := setupIsolatedApp(t)
	ctx := t.Context()
	pool := application.Pool

	// 1. Configure participant names so canonical search & rendering are tested.
	if _, err := memory.SaveParticipants(ctx, pool, tenant, memory.Participants{
		Owner: "猫师傅",
		Agent: "小薇",
	}); err != nil {
		t.Fatalf("SaveParticipants: %v", err)
	}

	// 2. Seed KB categories, work + personal_life records, and an alias redirect.
	if _, err := application.KB.ListTaxonomy(ctx, tenant, 10, false); err != nil {
		t.Fatalf("ListTaxonomy: %v", err)
	}
	workDoc, err := application.KB.CreateRecord(ctx, core.KBCreateRecordInput{
		TenantID:     tenant,
		CategorySlug: "tech",
		RecordCode:   "TECH-1001",
		Title:        "PG18 索引策略",
		Summary:      "VFSMarkerWorkDoc 总结",
		BodyMarkdown: "## 结论\n\n全文列必须显式 STORED。\n\n第4行\n第5行\n第6行\n",
		Tags:         []string{"pg18", "vfstagonly"},
		ScopeDomain:  "work",
		TrustTier:    core.TrustUserExplicit,
	})
	if err != nil {
		t.Fatalf("create work KB doc: %v", err)
	}
	if _, err := application.KB.CreateRecord(ctx, core.KBCreateRecordInput{
		TenantID:     tenant,
		CategorySlug: "notes",
		RecordCode:   "NOTE-9001",
		Title:        "周末私人日记",
		Summary:      "私密生活",
		BodyMarkdown: "SecretPersonalKBMarker 不要在工作模式泄漏",
		ScopeDomain:  "personal_life",
		TrustTier:    core.TrustUserExplicit,
	}); err != nil {
		t.Fatalf("create personal KB doc: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO kb_code_aliases (tenant_id, old_code, record_id) VALUES ($1, 'OLD-1001', $2)`, tenant, workDoc.Record.RecordID); err != nil {
		t.Fatalf("insert kb alias: %v", err)
	}
	if _, err := application.KB.AppendEntry(ctx, core.KBAppendEntryInput{
		TenantID:   tenant,
		RecordCode: "TECH-1001",
		EntryKind:  "milestone",
		EntryText:  "VFSMilestoneEntryMarker 已完成验证",
		TrustTier:  core.TrustUserExplicit,
	}); err != nil {
		t.Fatalf("append kb entry: %v", err)
	}

	// 3. Seed mental models (project + personal_life).
	if _, err := pool.Exec(ctx, `INSERT INTO mental_models (tenant_id, scope_domain, topic_slug, title, markdown_content, evidence_count, is_pinned_briefing)
		VALUES
		($1, 'project', 'vfs-arch', 'VFS 架构模型', '{{owner}}与{{agent}}共同设计的 VFSModelWorkMarker 文档。', 3, true),
		($1, 'personal_life', 'private-life', '私人心智模型', 'SecretPersonalModelMarker 绝不能在工作模式出现。', 1, false)`, tenant); err != nil {
		t.Fatalf("seed mental_models: %v", err)
	}

	// 4. Seed interactive turns, untrusted tool turn, cron turn, personal turn, and forgotten session.
	now := time.Now().In(time.Local)
	today := now.Format("2006-01-02")
	workSess := "codex:vfs-work:01"
	personalSess := "personal:diary:01"
	forgottenSess := "forgotten:sess:01"

	var workTurnID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO conversation_turns (tenant_id, session_id, session_kind, scope_domain, channel, role, clean_content, source_trust_tier, turn_chain_hash, created_at)
		VALUES ($1, $2, 'interactive', 'work', 'codex', 'user', $3, 'user_explicit', $4, $5) RETURNING turn_id`,
		tenant, workSess, "请问 VFSWorkTurnMarker 的验收怎么跑？\n<vitacore_ephemeral>SecretEphemeralInjectedMarker</vitacore_ephemeral>",
		"hash-w1", now.Add(-10*time.Minute)).Scan(&workTurnID); err != nil {
		t.Fatalf("seed work user turn: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO conversation_turns (tenant_id, session_id, session_kind, scope_domain, channel, role, clean_content, source_trust_tier, turn_chain_hash, created_at) VALUES
		($1, $2, 'interactive', 'work', 'codex', 'assistant', '可以执行 go test 验证 VFSWorkTurnReply。', 'assistant_derived', 'hash-w2', $3),
		($1, $2, 'interactive', 'work', 'codex', 'tool', 'SecretUntrustedToolTurnMarker', 'external_tool_untrusted', 'hash-w3', $4),
		($1, 'cron:job:01', 'cron', 'work', 'cron', 'assistant', 'SecretCronTurnMarker', 'system_runtime', 'hash-c1', $4),
		($1, $5, 'interactive', 'personal_life', 'chat', 'user', 'SecretPersonalTurnMarker', 'user_explicit', 'hash-p1', $4),
		($1, $6, 'interactive', 'work', 'chat', 'user', 'SecretForgottenTurnMarker', 'user_explicit', 'hash-f1', $4)`,
		tenant, workSess, now.Add(-9*time.Minute), now.Add(-8*time.Minute), personalSess, forgottenSess); err != nil {
		t.Fatalf("seed extra turns: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO forgotten_sessions (tenant_id, session_id, reason) VALUES ($1, $2, 'test')`, tenant, forgottenSess); err != nil {
		t.Fatalf("seed forgotten_sessions: %v", err)
	}

	// 5. Seed episodes covering every visibility tier and policy.
	if _, err := pool.Exec(ctx, `INSERT INTO memory_episodes (tenant_id, scope_domain, thematic_scope, summary_text, source_session_id, source_turn_ids, occurred_at, source_trust_tier, trust_state, lifecycle_state, disclosure_channel, mention_policy) VALUES
		($1, 'work', 'memory', '{{owner}}与{{agent}}确认 VFSProactiveEpisodeMarker。', $2, ARRAY[$3::uuid], $4, 'user_explicit', 'verified', 'active', 'explicit', 'proactive_ok'),
		($1, 'work', 'memory', 'VFSExplicitAskOnlyMarker 只在明确查询时出现。', $2, ARRAY[$3::uuid], $4, 'user_explicit', 'verified', 'active', 'explicit', 'explicit_ask_only'),
		($1, 'work', 'lesson', 'VFSProactiveLessonMarker 经验正文', $2, ARRAY[$3::uuid], $4, 'user_explicit', 'verified', 'active', 'explicit', 'proactive_ok'),
		($1, 'work', 'lesson', 'VFSHiddenAskLessonMarker 不该出现在 INDEX.md', $2, ARRAY[$3::uuid], $4, 'user_explicit', 'verified', 'active', 'explicit', 'explicit_ask_only'),
		($1, 'general', 'impression', 'VFSProactiveImpressionMarker 暂时印象', $2, ARRAY[$3::uuid], $4, 'user_explicit', 'verified', 'active', 'explicit', 'proactive_ok'),
		($1, 'work', 'memory', 'SecretSubconsciousMarker', $2, ARRAY[$3::uuid], $4, 'user_explicit', 'verified', 'active', 'subconscious', 'proactive_ok'),
		($1, 'work', 'memory', 'SecretImplicitOnlyMarker', $2, ARRAY[$3::uuid], $4, 'user_explicit', 'verified', 'active', 'explicit', 'implicit_only'),
		($1, 'work', 'memory', 'SecretQuarantinedMarker', $2, ARRAY[$3::uuid], $4, 'external_tool_untrusted', 'quarantined', 'active', 'explicit', 'proactive_ok'),
		($1, 'work', 'memory', 'SecretCandidateMarker', $2, ARRAY[$3::uuid], $4, 'assistant_derived', 'candidate', 'active', 'explicit', 'proactive_ok'),
		($1, 'work', 'memory', 'SecretForgottenEpisodeMarker', $2, ARRAY[$3::uuid], $4, 'user_explicit', 'verified', 'forgotten', 'explicit', 'proactive_ok'),
		($1, 'personal_life', 'memory', 'SecretPersonalEpisodeMarker', $5, '{}'::uuid[], $4, 'user_explicit', 'verified', 'active', 'explicit', 'proactive_ok')`,
		tenant, workSess, workTurnID, now.Add(-5*time.Minute), personalSess); err != nil {
		t.Fatalf("seed episodes: %v", err)
	}

	// 6. Seed experience_events, kg_edges, and experience_rules (rule + graveyard).
	if _, err := pool.Exec(ctx, `INSERT INTO experience_events (tenant_id, scope_domain, source_session_id, source_turn_ids, process_text, occurred_at, time_basis) VALUES
		($1, 'work', $2, ARRAY[$3::uuid], '{{owner}}完成了 VFSEventWorkMarker。', $4, 'explicit'),
		($1, 'personal_life', $5, '{}'::uuid[], 'SecretPersonalEventMarker', $4, 'explicit')`,
		tenant, workSess, workTurnID, now.Add(-4*time.Minute), personalSess); err != nil {
		t.Fatalf("seed experience_events: %v", err)
	}

	var userEnt, persEnt uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO kg_entities (tenant_id, scope_domain, entity_type, canonical_name) VALUES ($1, 'work', 'person', 'User') RETURNING entity_id`, tenant).Scan(&userEnt); err != nil {
		t.Fatalf("seed work entity: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO kg_entities (tenant_id, scope_domain, entity_type, canonical_name) VALUES ($1, 'personal_life', 'person', 'User') RETURNING entity_id`, tenant).Scan(&persEnt); err != nil {
		t.Fatalf("seed personal entity: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO kg_edges (tenant_id, scope_domain, src_entity_id, predicate, literal_value, fact_sentence, source_session_id, source_turn_ids, source_trust_tier, trust_state, disclosure_channel, mention_policy, valid_period, system_period) VALUES
		($1, 'work', $2, 'uses_tech', 'VFSFactWorkMarker', '{{owner}}使用 VFSFactWorkMarker。', $3, ARRAY[$4::uuid], 'user_explicit', 'verified', 'explicit', 'proactive_ok', tstzrange(now() - interval '1 hour', NULL, '[)'), tstzrange(now() - interval '1 hour', NULL, '[)')),
		($1, 'personal_life', $5, 'prefers_style', 'SecretPersonalFactMarker', 'SecretPersonalFactMarker', $6, '{}'::uuid[], 'user_explicit', 'verified', 'explicit', 'proactive_ok', tstzrange(now() - interval '1 hour', NULL, '[)'), tstzrange(now() - interval '1 hour', NULL, '[)'))`,
		tenant, userEnt, workSess, workTurnID, persEnt, personalSess); err != nil {
		t.Fatalf("seed kg_edges: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO experience_rules (tenant_id, scope_domain, rule_kind, title, trigger_condition, guidance_body, abandoned_approach, failure_reason, working_alternative, effort_burned, trust_state) VALUES
		($1, 'work', 'rule', 'VFS 规范规则', '修改索引时', 'VFSRuleWorkMarker 显式 STORED', NULL, NULL, NULL, NULL, 'verified'),
		($1, 'work', 'graveyard', 'VFS 死胡同', 'PG18 区间', 'VFSGraveyardWorkMarker', '写 infinity', 'upper_inf 为 false', '用 NULL', 3, 'verified')`,
		tenant); err != nil {
		t.Fatalf("seed experience_rules: %v", err)
	}

	srv := httptest.NewServer(application.HTTPHandler())
	t.Cleanup(srv.Close)

	// --- Work-isolated session assertions ---
	workClient := connectVFSMCP(t, ctx, srv.URL+"/mcp?mode=work_engineering")

	rootLS := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "ls", "path": "/"})
	if rootLS.List == nil || len(rootLS.List.Entries) != 5 {
		t.Fatalf("unexpected root ls: %+v", rootLS)
	}

	idx := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "read", "path": "/INDEX.md", "limit": 200})
	if idx.Read == nil {
		t.Fatalf("nil index read: %+v", idx)
	}
	for _, want := range []string{"VFS 架构模型", "TECH-1001", "VFSProactiveLessonMarker", "VFSProactiveImpressionMarker", "VFS 死胡同", today} {
		if !strings.Contains(idx.Read.Content, want) {
			t.Errorf("/INDEX.md missing %q:\n%s", want, idx.Read.Content)
		}
	}
	for _, forbidden := range []string{
		"VFSHiddenAskLessonMarker", "VFSExplicitAskOnlyMarker",
		"SecretSubconsciousMarker", "SecretImplicitOnlyMarker", "SecretQuarantinedMarker",
		"SecretCandidateMarker", "SecretForgottenEpisodeMarker", "SecretForgottenTurnMarker",
		"SecretUntrustedToolTurnMarker", "SecretCronTurnMarker", "SecretEphemeralInjectedMarker",
		"{{owner}}", "{{agent}}",
	} {
		if strings.Contains(idx.Read.Content, forbidden) {
			t.Errorf("/INDEX.md leaked forbidden %q", forbidden)
		}
	}

	// Alias redirect + line slicing on KB record.
	kbAlias := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "read", "path": "/kb/OLD-1001.md", "start_line": 1, "limit": 6})
	if kbAlias.Read == nil || kbAlias.Read.Path != "/kb/tech/TECH-1001.md" || !kbAlias.Read.HasMore || kbAlias.Read.EndLine != 6 {
		t.Fatalf("unexpected alias/slice read: %+v", kbAlias.Read)
	}

	// Work mode can read personal paths unless explicitly narrowed.
	for _, privatePath := range []string{
		"/kb/notes/NOTE-9001.md",
		"/models/personal_life/private-life.md",
		"/memories/facts/personal_life.md",
		"/sessions/" + vfs.EncodeSegment(personalSess) + ".md",
	} {
		callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "read", "path": privatePath})
		callKBToolError(t, ctx, workClient, "memory_fs", map[string]any{"op": "read", "path": privatePath, "scopes": []string{"work"}})
	}

	callKBToolError(t, ctx, workClient, "memory_fs", map[string]any{"op": "read", "path": "/sessions/" + vfs.EncodeSegment(forgottenSess) + ".md"})
	// Daily, lessons, impressions, facts, graveyard, sessions reads with participant rendering.
	daily := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "read", "path": "/memories/daily/" + today + ".md", "limit": 300})
	for _, want := range []string{"猫师傅与小薇确认 VFSProactiveEpisodeMarker", "VFSExplicitAskOnlyMarker", "猫师傅完成了 VFSEventWorkMarker", "/sessions/" + vfs.EncodeSegment(workSess) + ".md"} {
		if !strings.Contains(daily.Read.Content, want) {
			t.Errorf("daily log missing %q:\n%s", want, daily.Read.Content)
		}
	}
	for _, forbidden := range []string{"SecretSubconsciousMarker", "SecretImplicitOnlyMarker", "SecretQuarantinedMarker", "SecretCandidateMarker", "SecretForgottenEpisodeMarker"} {
		if strings.Contains(daily.Read.Content, forbidden) {
			t.Errorf("daily log leaked %q", forbidden)
		}
	}

	lessons := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "read", "path": "/memories/lessons/work.md"})
	if !strings.Contains(lessons.Read.Content, "VFSRuleWorkMarker") || !strings.Contains(lessons.Read.Content, "VFSProactiveLessonMarker") {
		t.Errorf("lessons md unexpected:\n%s", lessons.Read.Content)
	}
	impr := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "read", "path": "/memories/impressions/general.md"})
	if !strings.Contains(impr.Read.Content, "VFSProactiveImpressionMarker") {
		t.Errorf("impressions md unexpected:\n%s", impr.Read.Content)
	}
	facts := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "read", "path": "/memories/facts/work.md"})
	if !strings.Contains(facts.Read.Content, "猫师傅使用 VFSFactWorkMarker") {
		t.Errorf("facts md unexpected:\n%s", facts.Read.Content)
	}
	grave := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "read", "path": "/memories/graveyard/work.md"})
	if !strings.Contains(grave.Read.Content, "VFSGraveyardWorkMarker") {
		t.Errorf("graveyard md unexpected:\n%s", grave.Read.Content)
	}
	sess := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "read", "path": "/sessions/" + vfs.EncodeSegment(workSess) + ".md"})
	if !strings.Contains(sess.Read.Content, "VFSWorkTurnMarker") || !strings.Contains(sess.Read.Content, "VFSWorkTurnReply") {
		t.Errorf("session md unexpected:\n%s", sess.Read.Content)
	}
	for _, forbidden := range []string{"SecretEphemeralInjectedMarker", "SecretUntrustedToolTurnMarker", "SecretCronTurnMarker"} {
		if strings.Contains(sess.Read.Content, forbidden) {
			t.Errorf("session md leaked %q", forbidden)
		}
	}

	// Literal grep (including participant canonical query & KB tag match) + regex grep + scope filtering.
	tagGrep := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "grep", "pattern": "vfstagonly", "path": "/kb"})
	if tagGrep.Grep == nil || tagGrep.Grep.TotalMatches != 1 || tagGrep.Grep.Matches[0].Path != "/kb/tech/TECH-1001.md" {
		t.Fatalf("tag grep unexpected: %+v", tagGrep.Grep)
	}
	entryGrep := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "grep", "pattern": "VFSMilestoneEntryMarker", "path": "/kb"})
	if entryGrep.Grep == nil || entryGrep.Grep.TotalMatches != 1 || entryGrep.Grep.Matches[0].Path != "/kb/tech/TECH-1001.md" || entryGrep.Grep.Matches[0].Kind != "kb_entry" {
		t.Fatalf("kb entry grep unexpected: %+v", entryGrep.Grep)
	}
	canonGrep := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "grep", "pattern": "猫师傅使用 VFSFactWorkMarker"})
	if canonGrep.Grep == nil || canonGrep.Grep.TotalMatches == 0 {
		t.Fatalf("canonical participant grep missed fact: %+v", canonGrep.Grep)
	}
	regexGrep := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "grep", "pattern": `vfs(work|model)turn|vfsmodelworkmarker`, "regex": true})
	if regexGrep.Grep == nil || regexGrep.Grep.TotalMatches < 2 {
		t.Fatalf("regex grep unexpected: %+v", regexGrep.Grep)
	}
	// A model following a grep hit should see the matched line, not the
	// corresponding line in the underlying SQL column.
	for _, term := range []string{
		"VFSMarkerWorkDoc", "vfstagonly", "VFSMilestoneEntryMarker", "VFSModelWorkMarker",
		"VFSProactiveEpisodeMarker", "VFSExplicitAskOnlyMarker", "VFSProactiveLessonMarker",
		"VFSProactiveImpressionMarker", "VFSEventWorkMarker", "VFSFactWorkMarker",
		"VFSRuleWorkMarker", "VFSGraveyardWorkMarker", "VFSWorkTurnMarker", "VFSWorkTurnReply",
	} {
		result := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "grep", "pattern": term})
		if len(result.Grep.Matches) == 0 {
			t.Errorf("no match for %s", term)
		}
		for _, hit := range result.Grep.Matches {
			page := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{
				"op": "read", "path": hit.Path, "start_line": hit.LineHint, "limit": 1,
			})
			if hit.LineHint == 0 || !strings.Contains(page.Read.Content, term) {
				t.Errorf("%s:%d expected %q, got %q", hit.Path, hit.LineHint, term, page.Read.Content)
			}
		}
	}
	secretGrep := callKBTool[vfsToolOut](t, ctx, workClient, "memory_fs", map[string]any{"op": "grep", "pattern": "Secret", "scopes": []string{"work"}})
	if secretGrep.Grep == nil || secretGrep.Grep.TotalMatches != 0 {
		t.Fatalf("explicit work filter returned excluded items: %+v", secretGrep.Grep)
	}

	// MCP resource read & directory/read extension over real HTTP /mcp.
	rr, err := workClient.ReadResource(ctx, &mcp.ReadResourceParams{URI: "vitacore://fs/INDEX.md"})
	if err != nil || len(rr.Contents) == 0 || !strings.Contains(rr.Contents[0].Text, "TECH-1001") || !strings.Contains(rr.Contents[0].Text, "SecretPersonal") {
		t.Fatalf("ReadResource(vitacore://fs/INDEX.md) failed: err=%v res=%+v", err, rr)
	}
	dirRes, err := mcp.CallCustomMethod[*vmcp.ReadResourceDirectoryParams, *vmcp.ReadResourceDirectoryResult](
		ctx, workClient, "resources/directory/read", &vmcp.ReadResourceDirectoryParams{URI: "vitacore://fs"})
	if err != nil || dirRes.CacheScope != "private" || dirRes.TTLMs != 0 || len(dirRes.Resources) != 5 {
		t.Fatalf("resources/directory/read(vitacore://fs) failed: err=%v res=%+v", err, dirRes)
	}

	// --- Casual chat sees personal_life, still blocks subconscious/quarantined/candidate/forgotten/tool/cron ---
	casualClient := connectVFSMCP(t, ctx, srv.URL+"/mcp?mode=casual_chat")
	casualGrep := callKBTool[vfsToolOut](t, ctx, casualClient, "memory_fs", map[string]any{"op": "grep", "pattern": "SecretPersonal"})
	if casualGrep.Grep == nil || casualGrep.Grep.TotalMatches < 4 {
		t.Fatalf("casual_chat grep should see personal_life items, got %+v", casualGrep.Grep)
	}
	for _, hidden := range []string{"SecretSubconsciousMarker", "SecretImplicitOnlyMarker", "SecretQuarantinedMarker", "SecretCandidateMarker", "SecretForgotten", "SecretUntrustedToolTurnMarker", "SecretCronTurnMarker", "SecretEphemeralInjectedMarker"} {
		res := callKBTool[vfsToolOut](t, ctx, casualClient, "memory_fs", map[string]any{"op": "grep", "pattern": hidden})
		if res.Grep == nil || res.Grep.TotalMatches != 0 {
			t.Errorf("casual_chat leaked hidden marker %q: %+v", hidden, res.Grep)
		}
	}

	// --- Incognito sees nothing ---
	incogClient := connectVFSMCP(t, ctx, srv.URL+"/mcp?mode=incognito")
	incogLS := callKBTool[vfsToolOut](t, ctx, incogClient, "memory_fs", map[string]any{"op": "ls", "path": "/"})
	if incogLS.List == nil || len(incogLS.List.Entries) != 0 {
		t.Fatalf("incognito ls not empty: %+v", incogLS.List)
	}
	callKBToolError(t, ctx, incogClient, "memory_fs", map[string]any{"op": "read", "path": "/INDEX.md"})
}

func TestVFSNavigation(t *testing.T) {
	application, tenant := setupIsolatedApp(t)
	ctx := t.Context()
	if _, err := application.KB.ListTaxonomy(ctx, tenant, 10, false); err != nil {
		t.Fatal(err)
	}
	const path = "/kb/tech/TECH-1002.md"
	_, err := application.KB.CreateRecord(ctx, core.KBCreateRecordInput{
		TenantID: tenant, CategorySlug: "tech", RecordCode: "TECH-1002", Title: "导航测试", Summary: "长档案",
		BodyMarkdown: strings.Repeat("正文\n", 456) + "CHECK_457\n" + strings.Repeat("续行\n", 62) + "LAST_LINE",
		ScopeDomain:  "work", TrustTier: core.TrustUserExplicit,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = application.Pool.Exec(ctx, `INSERT INTO conversation_turns
		(tenant_id, session_id, session_kind, scope_domain, channel, role, clean_content, source_trust_tier, turn_chain_hash, created_at)
		SELECT $1,'repeat','interactive','work','codex','user','同一行','user_explicit',
		'repeat_'||i,now()+i*interval '1 second' FROM generate_series(1,5) i`, tenant)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(application.HTTPHandler())
	t.Cleanup(srv.Close)
	client := connectVFSMCP(t, ctx, srv.URL+"/mcp")
	continuation := func(text string) map[string]any {
		t.Helper()
		_, raw, _ := strings.Cut(text, "memory_fs(")
		args, _, _ := strings.Cut(raw, ")`")
		var out map[string]any
		if err := json.Unmarshal([]byte(args), &out); err != nil {
			t.Fatalf("bad continuation %q: %v", args, err)
		}
		return out
	}
	first, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "memory_fs", Arguments: map[string]any{
		"op": "read", "path": "/INDEX.md", "scopes": []string{"work"}, "limit": 4, "has_work_tools": true, "mode": "casual_chat",
	}})
	if err != nil || first.IsError {
		t.Fatalf("read: %v %+v", err, first)
	}
	next := continuation(first.Content[0].(*mcp.TextContent).Text)
	if next["mode"] != "casual_chat" || next["has_work_tools"] != true || next["path"] != "/INDEX.md" || next["limit"] != float64(4) {
		t.Fatalf("incomplete continuation: %v", next)
	}
	page := callKBTool[vfsToolOut](t, ctx, client, "memory_fs", next).Read
	scopes, _ := next["scopes"].([]any)
	if page.StartLine != 5 || page.EndLine != 8 || len(scopes) != 1 || scopes[0] != "work" {
		t.Fatalf("unexpected next page: %+v", page)
	}
	resource, err := client.ReadResource(ctx, &mcp.ReadResourceParams{URI: "vitacore://fs" + path})
	if err != nil {
		t.Fatal(err)
	}
	meta, ok := resource.Meta["vitacore/vfs"].(map[string]any)
	if !ok || meta["has_more"] != true || meta["next_start_line"] != float64(401) || resource.CacheScope != "private" {
		t.Fatalf("long resource: meta=%v scope=%q", resource.Meta, resource.CacheScope)
	}
	tail := callKBTool[vfsToolOut](t, ctx, client, "memory_fs", continuation(resource.Contents[0].Text)).Read
	if tail.StartLine != 401 || tail.HasMore || !strings.Contains(tail.Content, "LAST_LINE") || meta["total_lines"] != float64(tail.EndLine) {
		t.Fatalf("incomplete tail: %d-%d/%d", tail.StartLine, tail.EndLine, tail.TotalLines)
	}
	for _, tc := range []struct {
		path, pattern, want string
		count               int
	}{
		{path, "CHECK_[0-9]+", "CHECK_457", 1},
		{"/sessions/repeat.md", "同一行", "同一行", 3},
	} {
		hits := callKBTool[vfsToolOut](t, ctx, client, "memory_fs", map[string]any{
			"op": "grep", "regex": true, "pattern": tc.pattern, "path": tc.path,
		}).Grep
		if len(hits.Matches) != tc.count || hits.Truncated != (tc.count == 3) {
			t.Fatalf("unexpected results: %+v", hits)
		}
		seen := map[int]bool{}
		for _, hit := range hits.Matches {
			line := callKBTool[vfsToolOut](t, ctx, client, "memory_fs", map[string]any{
				"op": "read", "path": hit.Path, "start_line": hit.LineHint, "limit": 1,
			}).Read
			if seen[hit.LineHint] || !strings.Contains(line.Content, tc.want) {
				t.Errorf("bad hint: %+v => %q", hit, line.Content)
			}
			seen[hit.LineHint] = true
		}
	}
}

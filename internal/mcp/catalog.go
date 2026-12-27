package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	guideTool  = "vitacore_guide"
	readTool   = "vitacore_read"
	writeTool  = "vitacore_write"
	manageTool = "vitacore_manage"
)

// The compact catalog is an explicit allowlist. Never infer routing permission
// from a tool name, its description, or a client-supplied access mode.
type actionSpec struct {
	route   string // empty means the original tool is advertised directly
	example string
}

var agentActions = map[string]actionSpec{
	"vault_request":     {writeTool, `{"operation":"add"}`},
	"memory_timeline":   {readTool, `{"query":"昨天我们一起做了什么","limit":12}`},
	"practice_trial":    {writeTool, `{"operation":"start","scope_domain":"general","occasion":"resume","method":"check_context","days":7,"expected_revision":0}`},
	"set_practice":      {writeTool, `{"habit":"continuity","intensity":"brief","expected_revision":0}`},
	"link_memory":       {writeTool, `{"from":"00000000-0000-4000-8000-000000000001","to":"00000000-0000-4000-8000-000000000002","relation":"corrects"}`},
	"bootstrap_session": {"", `{}`},
	"recall_memory":     {"", `{"query":"上次部署决定","include_graveyard":true}`},
	"memory_fs":         {"", `{"op":"grep","path":"/kb","pattern":"PG18"}`},
	"record_insight":    {"", `{"kind":"lesson","summary":"VitaCore前端 #417。背景：分页错位。尝试按下标定位失败。结果：按 ID 测试通过。经验：排序后用稳定 ID。后续：待验窄屏。","scope_domain":"project","session_id":"<host-id-or-fallback_session_id>","mention_policy":"proactive_ok"}`},
	"update_memory":     {"", `{"memory_id":"00000000-0000-4000-8000-000000000001","new_content":"仅本次部署需额外检查后台任务。","reason":"明确为一次性例外"}`},
	"commit_memory":     {"", `{"session_id":"<host-id-or-fallback_session_id>","scope_domain":"project","turns":[{"role":"user","content":"VitaCore前端 #417 分页错位，定位测试结果如何？"},{"role":"assistant","content":"按下标失败，改用稳定 ID 测试通过。后续待验窄屏。"}]}`},
	"memory_forget":     {"", `{"memory_id":"00000000-0000-4000-8000-000000000001","reason":"用户明确要求永久遗忘"}`},
	"kb_search":         {"", `{"query":"部署流程","limit":5}`},
	"kb_get_record":     {"", `{"record_code":"TECH-0001"}`},

	"memory_briefing":    {readTool, `{"topic":"部署"}`},
	"check_dead_ends":    {readTool, `{"query":"迁移"}`},
	"code_search":        {readTool, `{"project":"VitaCore","pattern":"dream","output":"files"}`},
	"code_read":          {readTool, `{"project":"VitaCore","ranges":[{"path":"internal/dream/engine.go","start":87,"end":110}]}`},
	"project_context":    {readTool, `{"project":"VitaCore","query":"梦境 审批","symbol":"dream review"}`},
	"code_graph":         {readTool, `{"project":"VitaCore","op":"callers","symbol":"packRecall"}`},
	"query_graph":        {readTool, `{"query_text":"VitaCore","max_depth":1}`},
	"maintenance_status": {readTool, `{}`},
	"mask_list_lessons":  {readTool, `{}`},
	"mask_review_lesson": {manageTool, `{"id":"00000000-0000-0000-0000-000000000001","status":"rejected"}`},
	"dream_list_pending": {readTool, `{}`},
	"dream_decide":       {manageTool, `{"dream_run_id":"00000000-0000-0000-0000-000000000001","action":"reject"}`},
	"dream_inspect":      {readTool, `{}`},
	"kb_list_categories": {readTool, `{}`},
	"kb_record_history":  {readTool, `{"record_code":"TECH-0001"}`},
	"kb_link_graph":      {readTool, `{"center_code":"TECH-0001"}`},
	"kb_list_proposals":  {readTool, `{"status":"pending"}`},
	"kb_export_bundle":   {readTool, `{"category_slug":"tech","format":"json"}`},

	"kb_create_record":    {writeTool, `{"category_slug":"tech","title":"网关部署验收","summary":"部署后验证服务可用性","body_markdown":"## 验收步骤\n请求 /healthz，记录响应与版本。仅凭进程状态无法确认服务可用。"}`},
	"kb_update_record":    {writeTool, `{"record_code":"TECH-0001","expected_version":1,"summary":"部署后验证健康端点和静态资源。","change_note":"补充验收范围"}`},
	"kb_append_entry":     {writeTool, `{"record_code":"TECH-0001","entry_kind":"milestone","entry_text":"测试环境首次通过健康检查，生产环境待验证。"}`},
	"propose_memory_edit": {writeTool, `{"target_table":"memory_episodes","target_id":"00000000-0000-4000-8000-000000000001","proposed_change":{"summary_text":"<correction>"},"reason":"需要人工复核"}`},
	"reflect_synthesis":   {writeTool, `{"topic":"部署","read_only":true}`},
	"dream_task_claim":    {"", `{"task_id":"00000000-0000-4000-8000-000000000001"}`},
	"dream_task_submit":   {"", `{"task_id":"00000000-0000-4000-8000-000000000001","lease_id":"00000000-0000-4000-8000-000000000002","title":"发布核验","points":["发布前核对目录"],"quotes":["T1"]}`},
	"dream_trigger":       {writeTool, `{}`},

	"kb_manage_links":    {manageTool, `{"action":"add","src_code":"TECH-0001","dst_code":"TECH-0002"}`},
	"kb_delete_record":   {manageTool, `{"record_code":"TECH-0001"}`},
	"kb_restore_record":  {manageTool, `{"record_code":"TECH-0001"}`},
	"kb_rollback_record": {manageTool, `{"record_code":"TECH-0001","target_version":1,"reason":"恢复上一版"}`},
}

type agentCatalog struct {
	// Immutable after NewServer. The SDK still validates the original tool's
	// input and output, including when dispatched through a grouped entry.

	validators map[string]*jsonschema.Resolved
	tools      []*mcp.Tool
}

func registerTool[In, Out any](s *Server, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	if t.InputSchema == nil {
		t.InputSchema = enumSchema[In](nil)
	}
	mcp.AddTool(s.mcpServer, s.tool(t), h)
	action, ok := agentActions[t.Name]
	if !ok {
		return
	}
	if adminOnlyTools[t.Name] || (action.route == readTool && !t.Annotations.ReadOnlyHint) ||
		(action.route == writeTool && (t.Annotations.DestructiveHint == nil || *t.Annotations.DestructiveHint)) {
		panic("invalid agent route for " + t.Name)
	}
	// Don't advertise server-stamped, human-only or ignored fields. Preserve
	// compatibility for clients using the original named tools.
	schema := *t.InputSchema.(*jsonschema.Schema)
	schema.Properties = maps.Clone(schema.Properties)
	for _, key := range []string{"tenant_id", "trust_tier", "source_trust_tier", "include_human_diary", "hard_delete", "editor_actor", "author_actor", "active_mode"} {
		delete(schema.Properties, key)
	}
	if t.Name == "kb_create_record" || t.Name == "kb_update_record" {
		schema.Properties["metadata"] = &jsonschema.Schema{Type: "object", Description: "Use the category field_schema from kb_list_categories."}
	}
	if t.Name == "propose_memory_edit" {
		schema.Properties["proposed_change"] = &jsonschema.Schema{Type: "object", Description: "Proposed field changes for human review."}
	}
	if t.Name == "kb_update_record" {
		schema.Properties["expected_version"] = &jsonschema.Schema{Type: "integer", Description: "Copy current_version from kb_get_record. Re-read and merge if the version changed."}
		schema.Required = append(slices.Clone(schema.Required), "expected_version")
	}
	if t.Name == "kb_create_record" {
		schema.Required = append(slices.Clone(schema.Required), "category_slug")
	}
	if s.agent.validators == nil {
		s.agent.validators = make(map[string]*jsonschema.Resolved)
	}
	validator, err := schema.Resolve(nil)
	if err != nil {
		panic(err)
	}
	s.agent.validators[t.Name] = validator

	if action.route == "" {
		compact := *t
		schemaCopy := schema
		schemaCopy.Properties = maps.Clone(schema.Properties)
		// Bootstrap documents context tags once. Keep resolved validators immutable.
		if t.Name != "bootstrap_session" {
			for name, desc := range map[string]string{
				"importance_score": "0–1", "arousal_score": "0–1", "thematic_scope": "Auto for typed entries.", "occurred_at": "Past RFC3339 if known.",
				"disclosure_channel": "explicit or silent subconscious.", "valid_from": "RFC3339", "valid_to": "RFC3339",
				"scopes": "", "scope_domain": "", "deleted_mode": "Default active.", "search_mode": "Lookup method.", "mode": "Omit by default.", "has_work_tools": "Code/ops hint.",
			} {
				if prop := schema.Properties[name]; prop != nil {
					brief := *prop
					brief.Description = desc
					schemaCopy.Properties[name] = &brief
				}
			}
		}
		compact.InputSchema = &schemaCopy
		compact.OutputSchema = nil
		s.agent.tools = append(s.agent.tools, &compact)
	}
}

type actionInput struct {
	Action string          `json:"action"`
	Params json.RawMessage `json:"params"`
}

type guideInput struct {
	Action string          `json:"action,omitempty" jsonschema:"Operation name for schema and example."`
	Params json.RawMessage `json:"params,omitempty" jsonschema:"Draft arguments for action. No credentials."`
	Skill  string          `json:"skill,omitempty" jsonschema:"Built-in workflow instead of action."`
	File   string          `json:"file,omitempty" jsonschema:"Relative reference from skill. Default SKILL.md."`
}

func (s *Server) registerAgentCatalog() {
	guide := s.tool(&mcp.Tool{Name: guideTool,
		Description: "Use {} for write choices, skill for workflow, action for schema. Add params for dry validation.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		InputSchema: applyEnumProps(rawJSONSchema[guideInput](&jsonschema.Schema{Type: "object"}), map[string]enumProperty{
			"skill": {values: []any{"vitacore-memory", "vitacore-kb", "vitacore-practices"}},
		}),
	})
	mcp.AddTool(s.mcpServer, guide, s.guide)
	s.agent.tools = append(s.agent.tools, guide)
	for name, desc := range map[string]string{
		readTool:   "vitacore_guide(action) for params. code_search {project,pattern}, code_read {project,ranges:[{path,start,end}]}, code_graph {project,op,symbol}, project_context {project,query}. Timeline: anchor_id. Graph: entity. maintenance_status, dream_list_pending, dream_inspect, mask_list_lessons.",
		writeTool:  "Guide first. link_memory corrects: new lesson to old. KB: expected_version or append. Links, habits, reflect_synthesis (read_only), vault_request (no secrets).",
		manageTool: "On request: dream_decide, mask_review_lesson, KB links, trash, restore or rollback after kb_record_history.",
	} {
		schema := rawJSONSchema[actionInput](&jsonschema.Schema{Type: "object"})
		for _, key := range slices.Sorted(maps.Keys(agentActions)) {
			if agentActions[key].route == name || acceptsDreamWrite(name, key) {
				schema.Properties["action"].Enum = append(schema.Properties["action"].Enum, key)
			}
		}
		t := s.tool(&mcp.Tool{Name: name, Description: desc, InputSchema: schema,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: name == readTool, DestructiveHint: new(name == manageTool)}})
		s.agent.tools = append(s.agent.tools, t)
	}
	slices.SortFunc(s.agent.tools, func(a, b *mcp.Tool) int { return strings.Compare(a.Name, b.Name) })
}

func (s *Server) guide(_ context.Context, _ *mcp.CallToolRequest, in guideInput) (*mcp.CallToolResult, any, error) {
	var b strings.Builder
	if in.Skill != "" {
		return s.guideSkill(in)
	}
	if in.File != "" {
		return nil, nil, errors.New("supply skill with file")
	}
	if in.Action == "" {
		if len(in.Params) > 0 {
			return nil, nil, errors.New("supply action with params to check a draft")
		}
		return workflowMap()
	}
	spec, ok := agentActions[in.Action]
	if !ok {
		return nil, nil, errors.New("unknown agent action. Call vitacore_guide({}) for available actions")
	}
	schema := s.agent.validators[in.Action].Schema()
	if len(in.Params) > 0 {
		if _, ok := sourceHelp[in.Action]; ok {
			in.Params = s.sourceParams(in.Action, in.Params)
		}
		if err := s.checkParams(in.Action, in.Params); err != nil {
			return nil, nil, err
		}
		b.WriteString(draftHints(in))
		b.WriteString("参数格式检查通过，未执行。分类、权限、版本和写入结果以实际调用为准。\n\n")
	}
	desc := s.defaultDescriptions[in.Action]
	if custom, ok := s.toolOverride(in.Action); ok {
		desc = custom
	}
	tool, example := agentEntry(in.Action), spec.example
	if spec.route != "" {
		example = fmt.Sprintf(`{"action":%q,"params":%s}`, in.Action, spec.example)
	}
	skill, related := relatedActions(in.Action)
	doc := toolDocsRegistry[in.Action]
	fmt.Fprintf(&b, "## %s · %s\n\n%s", in.Action, doc.TitleZH, desc)
	if len(in.Params) > 0 {
		if spec.route == "" {
			fmt.Fprintf(&b, "\n\n如需执行，直接把原 params 对象传给 %s。", tool)
		} else {
			fmt.Fprintf(&b, "\n\n如需执行，把原 {action,params} 传给 %s。", tool)
		}
	} else {
		fmt.Fprintf(&b, "\n\n调用 %s · 示例中的编号、版本和内容请换成实际值", tool)
		writeCodeBlock(&b, "json", example)
	}
	switch in.Action {
	case "commit_memory", "record_insight", "update_memory", "link_memory", "memory_forget", "propose_memory_edit":
		b.WriteString(writeGuide)
	}
	b.WriteString(sourceHelp[in.Action])
	fmt.Fprintf(&b, "\n\n完整流程 vitacore_guide({\"skill\":%q})", skill)
	if len(related) > 0 {
		b.WriteString("\n\n相关操作（按需选择）\n")
		for _, name := range related {
			entry := agentEntry(name)
			if entry == name {
				entry = "直接调用"
			}
			writeMarkdownBullet(&b, toolDocsRegistry[name].TitleZH+" · "+entry+" · "+name)
		}
	}
	data, err := json.Marshal(schema)
	if err != nil {
		return nil, nil, err
	}
	b.WriteString("\n\n参数结构")
	writeCodeBlock(&b, "json", string(data))
	return textResult(b.String()), map[string]any{"action": in.Action, "tool": tool, "example": json.RawMessage(example), "input_schema": schema, "checked": len(in.Params) > 0, "skill": skill, "related_actions": related, "usage": strings.TrimSpace(sourceHelp[in.Action])}, nil
}

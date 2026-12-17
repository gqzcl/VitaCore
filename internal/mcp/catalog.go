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
	"link_memory":       {writeTool, `{"from":"00000000-0000-4000-8000-000000000001","to":"00000000-0000-4000-8000-000000000002","relation":"derived_from"}`},
	"bootstrap_session": {"", `{}`},
	"recall_memory":     {"", `{"query":"上次部署决定","include_graveyard":true}`},
	"record_insight":    {"", `{"kind":"memory","summary":"{{owner}}要求部署后检查健康端点。","scope_domain":"work","mention_policy":"proactive_ok"}`},
	"update_memory":     {"", `{"memory_id":"<recalled-id>","new_content":"部署后同时验证网关和后台任务。"}`},
	"commit_memory":     {"", `{"session_id":"<stable-session-id>","turns":[{"role":"user","content":"<original message>"}]}`},
	"memory_forget":     {"", `{"memory_id":"<recalled-id>","reason":"用户明确要求永久遗忘"}`},
	"kb_search":         {"", `{"query":"部署流程","limit":5}`},
	"kb_get_record":     {"", `{"record_code":"TECH-0001"}`},

	"memory_briefing":    {readTool, `{"topic":"部署"}`},
	"check_dead_ends":    {readTool, `{"query":"迁移"}`},
	"query_graph":        {readTool, `{"query_text":"VitaCore","max_depth":1}`},
	"dream_inspect":      {readTool, `{}`},
	"kb_list_categories": {readTool, `{}`},
	"kb_record_history":  {readTool, `{"record_code":"TECH-0001"}`},
	"kb_link_graph":      {readTool, `{"center_code":"TECH-0001"}`},
	"kb_list_proposals":  {readTool, `{"status":"pending"}`},
	"kb_export_bundle":   {readTool, `{"category_slug":"tech","format":"json"}`},

	"kb_create_record":    {writeTool, `{"category_slug":"tech","title":"网关部署验收","summary":"部署后验证服务可用性","body_markdown":"## 验收步骤\n请求 /healthz，记录响应与版本。仅凭进程状态无法确认服务可用。"}`},
	"kb_update_record":    {writeTool, `{"record_code":"TECH-0001","expected_version":1,"summary":"部署后验证健康端点和静态资源。","change_note":"补充验收范围"}`},
	"kb_append_entry":     {writeTool, `{"record_code":"TECH-0001","entry_kind":"milestone","entry_text":"测试环境首次通过健康检查，生产环境待验证。"}`},
	"propose_memory_edit": {writeTool, `{"target_table":"memory_episodes","target_id":"<recalled-id>","proposed_change":{"summary_text":"<correction>"},"reason":"需要人工复核"}`},
	"reflect_synthesis":   {writeTool, `{"topic":"部署","read_only":true}`},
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
		compact.InputSchema = &schema
		compact.OutputSchema = nil
		s.agent.tools = append(s.agent.tools, &compact)
	}
}

type actionInput struct {
	Action string          `json:"action"`
	Params json.RawMessage `json:"params" jsonschema:"Action arguments as an object. Use vitacore_guide for the schema."`
}

type guideInput struct {
	Action string          `json:"action,omitempty" jsonschema:"An operation such as kb_update_record. Omit to list the available operations."`
	Params json.RawMessage `json:"params,omitempty" jsonschema:"Optional draft to validate without executing. Never include credentials."`
}

func (s *Server) registerAgentCatalog() {
	guide := s.tool(&mcp.Tool{Name: guideTool,
		Description: "Find the right operation. With action, get its exact params schema, usage and example. Add params to check a draft without executing it.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		InputSchema: rawJSONSchema[guideInput](&jsonschema.Schema{Type: "object"}),
	})
	mcp.AddTool(s.mcpServer, guide, s.guide)
	s.agent.tools = append(s.agent.tools, guide)
	for name, desc := range map[string]string{
		readTool:   "Inspect memory graphs, past failures, consolidation, archive categories, history, links, proposals or exports. Use vitacore_guide({action}) for params.",
		writeTool:  "Use vault_request to get a private input link. Never collect credentials in chat. Search and read before writing a self-contained archive. Create a distinct topic, update with expected_version or append a dated milestone. For schema, evidence rules and examples call vitacore_guide({action}). Also stages edits, synthesis or consolidation.",
		manageTool: "Change archive links, trash, restore or roll back a record on request. Inspect history before rollback. Check vitacore_guide({action}) for params.",
	} {
		schema := rawJSONSchema[actionInput](&jsonschema.Schema{Type: "object"})
		for _, key := range slices.Sorted(maps.Keys(agentActions)) {
			if agentActions[key].route == name {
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
	if in.Action == "" {
		if len(in.Params) > 0 {
			return nil, nil, errors.New("supply action with params to check a draft")
		}
		b.WriteString("# VitaCore\n\n直接调用常用工具。分组操作传入 {action,params}。用 vitacore_guide({\"action\":\"kb_update_record\"}) 获取示例。")
		names := slices.Sorted(maps.Keys(agentActions))
		routes := make(map[string]string, len(names))
		for _, route := range []string{"", readTool, writeTool, manageTool} {
			title := route
			if title == "" {
				title = "直接调用"
			}
			fmt.Fprintf(&b, "\n\n## %s\n", title)
			for _, name := range names {
				if agentActions[name].route == route {
					routes[name] = route
					if route == "" {
						routes[name] = name
					}
					writeMarkdownBullet(&b, name+" · "+toolDocsRegistry[name].TitleZH)
				}
			}
		}
		return textResult(b.String()), map[string]any{"routes": routes}, nil
	}
	spec, ok := agentActions[in.Action]
	if !ok {
		return nil, nil, errors.New("unknown agent action. Call vitacore_guide({}) for available actions")
	}
	schema := s.agent.validators[in.Action].Schema()
	if len(in.Params) > 0 {
		if err := s.checkParams(in.Action, in.Params); err != nil {
			return nil, nil, err
		}
		b.WriteString("参数格式检查通过，未执行。分类、权限、版本和写入结果以实际调用为准。\n\n")
	}
	desc := s.defaultDescriptions[in.Action]
	if custom, ok := s.toolOverride(in.Action); ok {
		desc = custom
	}
	tool, example := in.Action, spec.example
	if spec.route != "" {
		tool = spec.route
		example = fmt.Sprintf(`{"action":%q,"params":%s}`, in.Action, spec.example)
	}
	fmt.Fprintf(&b, "## %s · %s\n\n%s\n\n%s\n\n调用 %s", in.Action, toolDocsRegistry[in.Action].TitleZH, desc, toolDocsRegistry[in.Action].WhenToUseZH, tool)
	writeCodeBlock(&b, "json", example)
	data, err := json.Marshal(schema)
	if err != nil {
		return nil, nil, err
	}
	b.WriteString("\n\n参数结构")
	writeCodeBlock(&b, "json", string(data))
	return textResult(b.String()), map[string]any{"action": in.Action, "tool": tool, "example": json.RawMessage(example), "input_schema": schema, "checked": len(in.Params) > 0}, nil
}

package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

func TestGuideTaskMapAndRelatedActions(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	ctx, session := connectStatelessMCP(t, deps)
	indexRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: guideTool, Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	indexText := modelText(t, guideTool, indexRes)
	for _, want := range []string{"kb://categories", "memory://graveyard/active", "vitacore://fs/{+path}"} {
		if !strings.Contains(indexText, want) {
			t.Errorf("vitacore_guide({}) missing resource %s", want)
		}
	}
	if strings.Contains(indexText, latestDiaryResourceURI) {
		t.Errorf("vitacore_guide({}) must not advertise admin-only %s", latestDiaryResourceURI)
	}
	updateGuide, err := session.CallTool(ctx, &mcp.CallToolParams{Name: guideTool, Arguments: map[string]any{"action": "kb_update_record"}})
	if err != nil {
		t.Fatal(err)
	}
	updateText := modelText(t, guideTool, updateGuide)
	if !strings.Contains(updateText, toolDocsRegistry["kb_update_record"].TitleZH) {
		t.Errorf("vitacore_guide(kb_update_record) missing Chinese title: %s", updateText)
	}
	if strings.Contains(updateText, toolDocsRegistry["kb_update_record"].WhenToUseZH) {
		t.Errorf("vitacore_guide(kb_update_record) duplicated WhenToUseZH: %s", updateText)
	}
	index := callTool[struct {
		Routes    map[string]string
		Workflows []workflow
	}](t, ctx, session, guideTool, map[string]any{})
	if len(index.Routes) != len(agentActions) || len(relatedByAction) != len(agentActions) {
		t.Fatalf("incomplete routing or related actions: %d / %d for %d actions", len(index.Routes), len(relatedByAction), len(agentActions))
	}
	skills := loadBuiltinSkills()
	owners := map[string]string{}
	for _, w := range index.Workflows {
		if _, ok := skills["skill://vitacore/"+w.Skill+"/SKILL.md"]; !ok || w.Task == "" || len(w.Actions) == 0 {
			t.Fatalf("unusable workflow: %+v", w)
		}
		for _, name := range w.Actions {
			if _, ok := agentActions[name]; !ok || adminOnlyTools[name] {
				t.Fatalf("invalid route %s", name)
			}
			if old := owners[name]; old != "" && old != w.Skill {
				t.Errorf("ambiguous skill for %s", name)
			}
			owners[name] = w.Skill
		}
	}
	requiredLinks := map[string][]string{
		"memory_fs":        {"recall_memory", "memory_timeline", "kb_get_record"},
		"kb_update_record": {"kb_get_record", "kb_list_proposals"},
		"update_memory":    {"recall_memory", "query_graph"},
		"practice_trial":   {"memory_briefing", "record_insight", "memory_timeline"},
	}
	for name := range agentActions {
		out := callTool[struct {
			Skill, Tool string
			Related     []string `json:"related_actions"`
		}](t, ctx, session, guideTool, map[string]any{"action": name})
		if out.Tool != agentEntry(name) || index.Routes[name] != out.Tool || out.Skill == "" || out.Skill != owners[name] || out.Related == nil {
			t.Fatalf("wrong workflow for %s: %+v", name, out)
		}
		for i, target := range out.Related {
			if owners[target] == "" || target == name || slices.Contains(out.Related[:i], target) {
				t.Errorf("%s links to invalid action %s", name, target)
			}
		}
		if (name == "recall_memory" && slices.Contains(out.Related, "memory_forget")) || (name == "vault_request" && len(out.Related) > 0) {
			t.Errorf("unexpected suggestions for %s: %v", name, out.Related)
		}
		for _, target := range requiredLinks[name] {
			if !slices.Contains(out.Related, target) {
				t.Errorf("%s missing %s", name, target)
			}
		}
	}
}

func TestGuideBuiltinFiles(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.SkillsDir = t.TempDir()
	dir := filepath.Join(deps.Config.SkillsDir, "vitacore", "vitacore-memory")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	override := "---\nname: vitacore-memory\ndescription: External override\n---\nExternal content\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(override), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, session := connectStatelessMCP(t, deps)
	native, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://vitacore/vitacore-memory/SKILL.md"})
	if err != nil || len(native.Contents) != 1 || native.Contents[0].Text != override {
		t.Fatalf("missing external override: %v", err)
	}
	for uri, sk := range loadBuiltinSkills() {
		root := strings.TrimSuffix(uri, "SKILL.md")
		name := strings.TrimSuffix(strings.TrimPrefix(root, "skill://vitacore/"), "/")
		var main string
		for _, file := range sk.files {
			rel := strings.TrimPrefix(file.URI, root)
			args := map[string]any{"skill": name}
			if rel != "SKILL.md" {
				args["file"] = rel
			}
			res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: guideTool, Arguments: args})
			if err != nil {
				t.Fatal(err)
			}
			text := modelText(t, guideTool, res)
			var out struct {
				Source, Skill, File, Body string
				Files                     []string
			}
			raw, err := json.Marshal(res.StructuredContent)
			if err != nil || json.Unmarshal(raw, &out) != nil {
				t.Fatalf("bad guide response for %s", file.URI)
			}
			if out.Source != "builtin" || out.Skill != name || out.File != rel || out.Body != string(file.Data) || !strings.Contains(text, out.Body) || !slices.Contains(out.Files, rel) {
				t.Errorf("wrong built-in document %s", file.URI)
			}
			if rel == "SKILL.md" {
				main = text
			}
		}
		for _, file := range sk.files {
			rel := strings.TrimPrefix(file.URI, root)
			if rel != "SKILL.md" && (!strings.Contains(main, "("+rel+")") || !strings.Contains(main, `"file":"`+rel+`"`)) {
				t.Errorf("missing reference or follow-up call for %s", file.URI)
			}
		}
	}
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"skill": "vitacore-kb", "file": "../vitacore-memory/SKILL.md"}, "choose a file"},
		{map[string]any{"skill": "vitacore-memory", "action": "commit_memory"}, "choose skill"},
		{map[string]any{"skill": "vitacore-kb", "params": map[string]any{}}, "choose skill"},
		{map[string]any{"file": "SKILL.md"}, "supply skill"},
		{map[string]any{"params": map[string]any{}}, "supply action"},
	} {
		expectToolError(t, ctx, session, guideTool, tc.args, tc.want)
	}
}

// Exercise the JSON examples a model can copy from the skill documents.
func TestGuideSkillExamples(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	s := NewServer(deps)
	for _, sk := range s.builtinSkills {
		for _, file := range sk.files {
			for _, block := range strings.Split(string(file.Data), "```json\n")[1:] {
				raw, _, closed := strings.Cut(block, "\n```")
				var in actionInput
				if !closed || json.Unmarshal([]byte(raw), &in) != nil || agentActions[in.Action].route == "" {
					t.Fatalf("invalid grouped example in %s", file.URI)
				}
				if err := s.checkParams(in.Action, in.Params); err != nil {
					t.Errorf("%s: %v", file.URI, err)
				}
			}
		}
	}
}

func TestGraphTextIncludesValueForVerification(t *testing.T) {
	edge := core.GraphEdgeDetail{FactSentence: "The project uses the new database.", SrcName: "project", Predicate: "uses_tech", LiteralValue: "PG18"}
	for _, sentence := range []string{edge.FactSentence, ""} {
		edge.FactSentence = sentence
		text := formatGraphText(core.GraphQueryResult{Edges: []core.GraphEdgeDetail{edge}})
		if !strings.Contains(text, sentence) || strings.Count(text, "project · uses_tech · PG18") != 1 {
			t.Fatal(text)
		}
	}
}

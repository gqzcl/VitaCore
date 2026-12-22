package dream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/memory"
)

func TestDialogueSeparation(t *testing.T) {
	var sc dailyScopeInput
	now := time.Now()
	// The same answer from the user has opposite meanings in the two threads.
	for i, who := range []string{"hakimi:hakimipara", "dafeiyu:aurabot", "hakimi:hakimipara", "dafeiyu:aurabot"} {
		sid := fmt.Sprintf("qq:%s:mask:%064x:%064x", who, 1, i)
		for j, role := range []string{"user", "assistant"} {
			id := uuid.New()
			text := [][]string{{"聊聊方案", "要开启吗？"}, {"聊聊方案", "要关闭吗？"}, {"这样就好", "已开启"}, {"这样就好", "已关闭"}}[i][j]
			sc.Items = append(sc.Items, dailyInputItem{Kind: "turn", ID: id, TurnIDs: []uuid.UUID{id}, SessionID: sid, Role: role, Ref: fmt.Sprintf("T%d", 2*i+j+1), Text: text, at: now.Add(time.Duration(i) * time.Minute)})
		}
	}
	sc.Existing = []existingModelBrief{{Title: "不应混入", sessions: []string{sc.Items[0].SessionID, sc.Items[2].SessionID}}, {Title: "单独", sessions: []string{sc.Items[0].SessionID}}}
	parts := splitDialogueInputs(sc)
	if len(parts) != 2 || len(parts[0].Existing) != 1 || len(parts[1].Existing) != 0 {
		t.Fatal("mixed existing models")
	}
	var first string
	for i, part := range parts {
		payload, _ := json.Marshal(part)
		if strings.Contains(string(payload), "qq:") || strings.Contains(string(payload), "不应混入") || strings.Contains(string(payload), sc.Items[3-i*2].Text) {
			t.Fatalf("leaked dialogue context %s", payload)
		}
		if len(part.Items) != 4 || part.Items[0].Exchange != part.Items[1].Exchange || part.Items[2].PreviousRef != part.Items[1].Ref {
			t.Fatal("wrong pairing")
		}
		prev, user := part.Items[1], part.Items[2]
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body := fmt.Sprintf(`{"models":[{"topic_slug":"same","title":"操作方案","points":["示例"],"source_refs":["%s"],"evidence_quotes":["这样就好"]},{"topic_slug":"fake","title":"助手猜测","points":["示例"],"source_refs":["%s"],"evidence_quotes":["%s"]}]}`, user.Ref, prev.Ref, prev.Text)
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": body}}}})
		}))
		defer srv.Close()
		llm := dreamLLM{baseURL: srv.URL, model: "gpt-test", apiKey: "test"}
		drafts, dropped, err := llm.synthesizeModels(t.Context(), part)
		if err != nil || dropped != 1 || len(drafts) != 1 {
			t.Fatal(err, dropped, drafts)
		}
		d := drafts[0]
		if d.Slug == first || len(d.Sessions) != 2 || len(d.Turns) != 2 || d.Quotes[0].TurnID != user.ID || d.Contexts[0].Previous != prev.Text || d.Contexts[0].Mask != part.Mask {
			t.Fatalf("wrong source or merged slug: %+v", d)
		}
		first = d.Slug
	}
	sc.Items[4].at = now.Add(2 * time.Hour)
	if splitDialogueInputs(sc)[0].Items[2].PreviousRef != "" {
		t.Fatal("linked distant reply")
	}
}

func TestMaskModelApprovalAndRollback(t *testing.T) {
	db := openDreamDB(t)
	for i, who := range []string{"hakimi:hakimipara", "dafeiyu:aurabot", "hakimi:hakimipara", "dafeiyu:aurabot"} {
		session := fmt.Sprintf("qq:%s:mask:%064x:%064x", who, 1, i)
		for j, role := range []string{"user", "assistant"} {
			text := [][]string{{"讨论一下", "使用横屏吗"}, {"讨论一下", "使用竖屏吗"}, {"这次这样安排", "收到"}, {"这次这样安排", "收到"}}[i][j]
			db.exec(t, `INSERT INTO conversation_turns
    (tenant_id,session_id,session_kind,scope_domain,channel,role,clean_content,source_trust_tier,turn_chain_hash,created_at)
    VALUES ($1,$2,'interactive','personal_life','test',$3,$4,'assistant_derived',$5,$6)`, session, role, text, uuid.NewString(), db.now.Add(time.Duration(i*2+j-10)*time.Minute))
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
			return
		}
		var part dailyScopeInput
		body := "diary"
		if json.Unmarshal([]byte(in.Messages[len(in.Messages)-1].Content), &part) == nil && part.Mask != "" {
			if len(part.Items) != 4 || part.Items[2].PreviousRef != part.Items[1].Ref {
				t.Error("missing prior reply")
				return
			}
			body = fmt.Sprintf(`{"models":[{"topic_slug":"screens","title":"屏幕方向","points":["示例"],"source_refs":["%s"],"evidence_quotes":["这次这样安排"]}]}`, part.Items[2].Ref)
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": body}}}})
	}))
	defer srv.Close()
	engine := NewEngine(db.pool, config.Config{TenantID: db.tenant})
	engine.SetLLMConfigLoader(func(context.Context) (LLMConfig, error) {
		return LLMConfig{Enabled: true, Model: "gpt-test", BaseURL: srv.URL}, nil
	})
	run, err := engine.RunDry(db.ctx, db.tenant, db.now.Add(-time.Hour), db.now)
	if err != nil {
		t.Fatal(err)
	}
	view, err := engine.Inspect(db.ctx, db.tenant, run)
	if err != nil || len(view.Proposals) != 2 {
		t.Fatal(err, len(view.Proposals))
	}
	for _, p := range view.Proposals {
		if len(p.SourceMasks) != 1 || !strings.Contains(string(p.AfterState), "previous_reply") {
			t.Fatal("missing source", p)
		}
	}
	if err := engine.ApplyDecision(db.ctx, run, "partial_accept", []string{view.Proposals[1].ProposalID}); err != nil {
		t.Fatal(err)
	}
	id := uuid.MustParse(run)
	svc := memory.NewService(db.pool, nil, db.tenant)
	pages, err := svc.AdminModels(db.ctx, db.tenant, []string{"personal_life"}, &id)
	if err != nil || len(pages) != 1 || pages[0].DreamRunID != run || len(pages[0].Masks) != 1 || pages[0].Masks[0] != view.Proposals[0].SourceMasks[0] || pages[0].Pinned {
		t.Fatal(err, pages)
	}
	if err := engine.Rollback(db.ctx, run); err != nil {
		t.Fatal(err)
	}
	pages, err = svc.AdminModels(db.ctx, db.tenant, []string{"personal_life"}, &id)
	if err != nil || len(pages) != 0 {
		t.Fatal("rolled back result remains", err)
	}
}

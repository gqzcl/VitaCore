package dream

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func TestREMThreadGrounding(t *testing.T) {
	refs := []quoteRef{{uuid.New(), "主题：蓝月上线。背景是缺少测试。"}, {uuid.New(), "主题：蓝月上线。结果仍失败。下一步复测。"}}
	turns := map[uuid.UUID]sqlcgen.ConversationTurn{}
	for i, q := range refs {
		turns[q.TurnID] = sqlcgen.ConversationTurn{Role: "user", SessionID: q.TurnID.String(), ScopeDomain: "work", CleanContent: q.Text, CreatedAt: pgtype.Timestamptz{Time: time.Unix(int64(i), 0), Valid: true}}
	}
	if got := remTimeline("work", refs, turns); len(got) != 1 || got[0].EvidenceIDs[0] != refs[0].TurnID.String() {
		t.Fatal(got)
	}
	refs[1].Text = "主题：蓝月上线。已完成"
	if len(remTimeline("work", refs, turns)) != 0 {
		t.Fatal("unsupported quote")
	}
}

func TestREMStandaloneTimelineReplay(t *testing.T) {
	at := time.Now()
	a := summaryRow{ID: uuid.New(), Scope: "project", Session: "one", Body: "VitaCore前端分页遇到超时。排查网络。", At: at}
	b := summaryRow{ID: uuid.New(), Scope: "project", Session: "two", Body: "pavo前端分页测试通过。后续部署。", At: at.Add(48 * time.Hour)}
	other := summaryRow{ID: uuid.New(), Scope: "project", Session: "one", Body: "VitaCore签名遇到问题。", At: at}
	groups := summaryGroups([]summaryRow{a, other, b})
	if len(groups) != 2 || len(groups[0]) != 2 {
		t.Fatal(groups)
	}
	x, y := summaryDraft(groups[0]), summaryDraft(groups[0])
	if len(x.Timeline) != 1 || x.TopicSlug != y.TopicSlug || x.Timeline[0].Summary != y.Timeline[0].Summary || len(x.Timeline[0].EvidenceIDs) != 2 {
		t.Fatal(x)
	}
}

func TestREMResumeContract(t *testing.T) {
	var replay struct{ Full core.RecallPacket }
	raw, err := os.ReadFile("../../web/testdata/resume.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &replay); err != nil {
		t.Fatal(err)
	}
	var rows []summaryRow
	for _, m := range replay.Full.ExplicitFacts {
		at := *m.OccurredAt
		rows = append(rows, summaryRow{ID: uuid.MustParse(m.ID), Scope: m.ScopeDomain, Session: m.ID, Body: m.Content, At: time.Date(at.Year(), at.Month(), at.Day(), 9, 0, 0, 0, time.Local)})
	}
	groups := summaryGroups(rows)
	if len(groups) != 1 {
		t.Fatal(groups)
	}
	draft := summaryDraft(groups[0])
	if !reflect.DeepEqual(draft.Timeline, replay.Full.Observations) {
		t.Fatal(draft.Timeline)
	}
}

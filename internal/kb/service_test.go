package kb

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/core"
)

const (
	testRecordID   = "00000000-0000-4000-8000-000000000001"
	testPeerID     = "00000000-0000-4000-8000-000000000002"
	testProposalID = "00000000-0000-4000-8000-000000000003"
	testTime       = "2026-12-01 12:00:00+00"
	testSnapshot   = "begin isolation level repeatable read read only"
)

func TestKBWriteScope(t *testing.T) {
	private := testRecord(testRecordID, "TECH-01", "tech", "personal_life")
	public := testRecord(testPeerID, "TECH-02", "tech", "knowledge")
	lockPrivate := testSelect("GetKBRecordByIDForUpdate", private)
	lockPublic := testSelect("GetKBRecordByIDForUpdate", public)
	tests := []struct {
		name    string
		invoke  func(*Service, core.PersonaMode, bool) error
		queries []testKBQuery
	}{
		{
			name: "create private scope",
			invoke: func(s *Service, mode core.PersonaMode, tools bool) error {
				_, err := s.CreateRecord(t.Context(), core.KBCreateRecordInput{
					Title: "Test", BodyMarkdown: "Body", ScopeDomain: " Personal_Life ",
					ActiveMode: mode, HasWorkTools: tools,
				})
				return err
			},
		},
		{
			name: "create related to private scope",
			invoke: func(s *Service, mode core.PersonaMode, tools bool) error {
				_, err := s.CreateRecord(t.Context(), core.KBCreateRecordInput{
					Title: "Test", BodyMarkdown: "Body", RelatedCodes: []string{"TECH-01"},
					ActiveMode: mode, HasWorkTools: tools,
				})
				return err
			},
			queries: []testKBQuery{testSelect("SELECT EXISTS", []any{true}), testSelect("GetKBRecordByCode", private), testLinkLock(private)},
		},
		{
			name: "update from private scope",
			invoke: func(s *Service, mode core.PersonaMode, tools bool) error {
				scope := "knowledge"
				expected := int32(1)
				_, err := s.UpdateRecord(t.Context(), core.KBUpdateRecordInput{
					RecordID: testRecordID, ScopeDomain: &scope, ExpectedVersion: &expected,
					ActiveMode: mode, HasWorkTools: tools,
				})
				return err
			},
			queries: []testKBQuery{
				testSelect("GetKBRecordByID", testRecord(testRecordID, "TECH-01", "tech", "knowledge")),
				testCommand("begin"), lockPrivate,
			},
		},
		{
			name: "update into private scope",
			invoke: func(s *Service, mode core.PersonaMode, tools bool) error {
				scope := "personal_life"
				_, err := s.UpdateRecord(t.Context(), core.KBUpdateRecordInput{
					RecordID: testPeerID, ScopeDomain: &scope, ActiveMode: mode, HasWorkTools: tools,
				})
				return err
			},
			queries: []testKBQuery{testSelect("GetKBRecordByID", public), testCommand("begin"), lockPublic},
		},
		{
			name: "append",
			invoke: func(s *Service, mode core.PersonaMode, tools bool) error {
				_, err := s.AppendEntry(t.Context(), core.KBAppendEntryInput{
					RecordID: testRecordID, EntryText: "New note", ActiveMode: mode, HasWorkTools: tools,
				})
				return err
			},
			queries: []testKBQuery{lockPrivate},
		},
		{
			name: "rollback private current record",
			invoke: func(s *Service, mode core.PersonaMode, tools bool) error {
				_, err := s.RollbackRecord(t.Context(), core.KBRollbackInput{
					RecordID: testRecordID, TargetVersion: 1, ActiveMode: mode, HasWorkTools: tools,
				})
				return err
			},
			queries: []testKBQuery{testSelect("GetKBRecordByID", private), testCommand("begin"), lockPrivate},
		},
		{
			name: "rollback to private version",
			invoke: func(s *Service, mode core.PersonaMode, tools bool) error {
				_, err := s.RollbackRecord(t.Context(), core.KBRollbackInput{
					RecordID: testPeerID, TargetVersion: 1, ActiveMode: mode, HasWorkTools: tools,
				})
				return err
			},
			queries: []testKBQuery{
				testSelect("GetKBRecordByID", public), testCommand("begin"), lockPublic,
				testSelect("GetKBRecordVersion", testVersion(testPeerID, 1, "personal_life", "Private origin")),
			},
		},
		{
			name: "link from private scope",
			invoke: func(s *Service, mode core.PersonaMode, tools bool) error {
				_, err := s.ManageLink(t.Context(), core.KBLinkInput{
					Action: "add", SrcCode: "TECH-01", DstCode: "TECH-02", ActiveMode: mode, HasWorkTools: tools,
				})
				return err
			},
			queries: []testKBQuery{testSelect("GetKBRecordByCode", private), testLinkLock(private)},
		},
		{
			name: "unlink from private destination",
			invoke: func(s *Service, mode core.PersonaMode, tools bool) error {
				_, err := s.ManageLink(t.Context(), core.KBLinkInput{
					Action: "remove", SrcCode: "TECH-02", DstCode: "TECH-01", ActiveMode: mode, HasWorkTools: tools,
				})
				return err
			},
			queries: []testKBQuery{testSelect("GetKBRecordByCode", public), testLinkLock(public), testSelect("GetKBRecordByCode", private), testLinkLock(private)},
		},
		{
			name: "delete",
			invoke: func(s *Service, mode core.PersonaMode, tools bool) error {
				_, err := s.DeleteRecord(t.Context(), core.KBDeleteRecordInput{
					RecordID: testRecordID, ActiveMode: mode, HasWorkTools: tools,
				})
				return err
			},
			queries: []testKBQuery{lockPrivate},
		},
		{
			name: "hard delete by admin",
			invoke: func(s *Service, mode core.PersonaMode, tools bool) error {
				_, err := s.DeleteRecord(t.Context(), core.KBDeleteRecordInput{
					RecordID: testRecordID, HardDelete: true, TrustTier: core.TrustUserExplicit,
					ActiveMode: mode, HasWorkTools: tools,
				})
				return err
			},
			queries: []testKBQuery{lockPrivate},
		},
		{
			name: "restore",
			invoke: func(s *Service, mode core.PersonaMode, tools bool) error {
				_, err := s.RestoreRecord(t.Context(), core.KBRestoreRecordInput{
					RecordID: testRecordID, ActiveMode: mode, HasWorkTools: tools,
				})
				return err
			},
			queries: []testKBQuery{testSelect("GetKBRecordByIDForUpdate", append(private[:18:18], testTimestamp(testTime)))},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.invoke(NewService(nil, nil, ""), core.ModeIncognito, false); !errors.Is(err, ErrIncognitoBlocked) {
				t.Fatalf("incognito error = %v", err)
			}
			for _, mode := range []core.PersonaMode{core.ModeWorkEngineering, core.ModeCasualChat} {
				queries := tt.queries
				if len(queries) == 0 || queries[0].match != "GetKBRecordByID" {
					queries = append([]testKBQuery{testCommand("begin")}, queries...)
				}
				queries = append(queries, testCommand("rollback"))
				s := newScriptedKB(t, queries...)
				if err := tt.invoke(s, mode, mode == core.ModeCasualChat); !errors.Is(err, ErrScopeRestricted) {
					t.Fatalf("scope error for %s = %v", mode, err)
				}
			}
		})
	}
}

func TestKBRollbackStagedReceiptAndProposalScope(t *testing.T) {
	public := testRecord(testRecordID, "TECH-01", "tech", "knowledge")
	privateVersion := testVersion(testRecordID, 1, "personal_life", "Private origin")
	proposal := testProposal("rollback", testRecordID, "TECH-01", "tech", `{"target_version":1}`, "pending")
	s := newScriptedKB(t,
		testSelect("GetKBRecordByID", public), testCommand("begin"),
		testSelect("GetKBRecordByIDForUpdate", public), testSelect("GetKBRecordVersion", privateVersion),
		testSelect("agent_write_policy", []any{core.KBPolicyPendingReview}),
		testSelect("InsertKBWriteProposal", proposal), testCommand("commit"),
		testCommand(testSnapshot), testSelect("ListKBWriteProposals", proposal), testCommand("commit"),
		testCommand(testSnapshot), testSelect("ListKBWriteProposals", proposal),
		testSelect("GetKBRecordByID", public), testSelect("GetKBRecordVersion", privateVersion), testCommand("commit"),
	)
	got, err := s.RollbackRecord(t.Context(), core.KBRollbackInput{
		RecordID: testRecordID, TargetVersion: 1, TrustTier: core.TrustAssistantDerived,
		Reason: "Remove test token sk-1234567890abcdef123456",
	})
	want := core.KBRecordWriteResult{PendingReview: true, StagedProposalID: testProposalID, RedactedSecrets: 1}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("staged rollback = %+v, %v; want only %+v", got, err, want)
	}
	all, err := s.ListProposals(t.Context(), core.KBListProposalsRequest{})
	if err != nil || len(all.Proposals) != 1 {
		t.Fatalf("unrestricted proposals = %+v, %v", all, err)
	}
	work, err := s.ListProposals(t.Context(), core.KBListProposalsRequest{ActiveMode: core.ModeWorkEngineering})
	if err != nil || len(work.Proposals) != 0 {
		t.Fatalf("work proposals exposed private rollback = %+v, %v", work, err)
	}
}

func TestKBListProposalsExcludesCurrentAndProposedScopes(t *testing.T) {
	private := testRecord(testRecordID, "TECH-01", "tech", "personal_life")
	public := testRecord(testPeerID, "TECH-02", "tech", "knowledge")
	proposals := testSelect("ListKBWriteProposals",
		testProposal("update", testRecordID, "TECH-01", "tech", `{"scope_domain":"knowledge"}`, "pending"),
		testProposal("update", testPeerID, "TECH-02", "tech", `{"scope_domain":"personal_life"}`, "pending"),
		testProposal("create", "", "NOTE-01", "notes", `{"scope_domain":"personal_life"}`, "pending"),
		testProposal("create", "", "NOTE-02", "notes", `{"related_codes":["TECH-01"]}`, "pending"),
		testProposal("link", testPeerID, "TECH-02", "tech", `{"src_code":"TECH-02","dst_code":"TECH-01"}`, "pending"),
		testProposal("update", testPeerID, "TECH-02", "tech", `{"body_markdown":"Public edit"}`, "pending"),
	)
	s := newScriptedKB(t,
		testCommand(testSnapshot), proposals,
		testSelect("GetKBRecordByID", private),   // Update from a private current scope.
		testSelect("GetKBRecordByCode", private), // Create with a private related record.
		testSelect("GetKBRecordByID", public), testSelect("GetKBRecordByCode", public), testSelect("GetKBRecordByCode", private),
		testSelect("GetKBRecordByID", public), testCommand("commit"),
	)
	got, err := s.ListProposals(t.Context(), core.KBListProposalsRequest{HasWorkTools: true})
	if err != nil || len(got.Proposals) != 1 || string(got.Proposals[0].ProposedPayload) != `{"body_markdown":"Public edit"}` {
		t.Fatalf("work proposals = %+v, %v", got, err)
	}
}

func TestKBHistoryExcludesPrivateVersions(t *testing.T) {
	rec := testRecord(testRecordID, "TECH-01", "tech", "knowledge")
	rec[12] = 3
	versions := testSelect("ListKBRecordVersions",
		testVersion(testRecordID, 3, "knowledge", "Public revision"),
		testVersion(testRecordID, 2, "knowledge", "Public origin"),
		testVersion(testRecordID, 1, "personal_life", "Private origin"),
	)
	read := testSelect("GetKBRecordByCode", rec)
	history := []testKBQuery{testCommand(testSnapshot), read, versions, testCommand("commit")}
	s := newScriptedKB(t,
		testCommand(testSnapshot), read, read, testSelect("ListKBRecordEntries"), testSelect("ListKBCodeAliasesForRecord"), versions, testCommand("commit"),
	)
	detail, err := s.GetRecord(t.Context(), core.KBGetRecordRequest{
		Ref: "TECH-01", IncludeVersions: true, ActiveMode: core.ModeWorkEngineering,
	})
	if err != nil || len(detail.Versions) != 2 || detail.Versions[0].VersionNo != 3 || detail.Versions[1].VersionNo != 2 {
		t.Fatalf("restricted detail versions = %+v, %v", detail.Versions, err)
	}

	req := core.KBRecordHistoryRequest{RecordCode: "TECH-01", HasWorkTools: true}
	got, err := newScriptedKB(t, history...).RecordHistory(t.Context(), req)
	if err != nil || len(got.Versions) != 2 || got.CompareFrom != 2 || got.CompareTo != 3 ||
		!strings.Contains(got.UnifiedDiff, "-Public origin") || !strings.Contains(got.UnifiedDiff, "+Public revision") ||
		strings.Contains(got.UnifiedDiff, "Private") {
		t.Fatalf("restricted history = %+v, %v", got, err)
	}
	recBeforeEdit := testRecord(testRecordID, "TECH-01", "tech", "knowledge")
	s = newScriptedKB(t,
		testCommand(testSnapshot), testSelect("GetKBRecordByCode", recBeforeEdit),
		testSelect("ListKBRecordVersions", versions.rows[1:]...), testCommand("commit"),
	)
	got, err = s.RecordHistory(t.Context(), req)
	if err != nil || len(got.Versions) != 1 || got.Versions[0].VersionNo != 2 ||
		got.CompareFrom != 0 || got.CompareTo != 0 || got.UnifiedDiff != "" {
		t.Fatalf("history immediately after scope change = %+v, %v", got, err)
	}
	for _, tc := range []struct{ from, to, missing int32 }{{1, 3, 1}, {2, 1, 1}, {0, 1, 1}, {0, 4, 4}} {
		req.CompareFromVersion, req.CompareToVersion = tc.from, tc.to
		got, err := newScriptedKB(t, history...).RecordHistory(t.Context(), req)
		want := fmt.Sprintf("version v%d not found for TECH-01", tc.missing)
		if err == nil || err.Error() != want || len(got.Versions) != 0 || got.UnifiedDiff != "" {
			t.Fatalf("comparison %d -> %d = %+v, %v; want %q", tc.from, tc.to, got, err, want)
		}
	}
	req.HasWorkTools, req.CompareFromVersion, req.CompareToVersion = false, 1, 2
	got, err = newScriptedKB(t, history...).RecordHistory(t.Context(), req)
	if err != nil || len(got.Versions) != 3 || !strings.Contains(got.UnifiedDiff, "-Private origin") {
		t.Fatalf("unrestricted history = %+v, %v", got, err)
	}
}

func TestKBCreateRelatedCodeRequiresDestinationReview(t *testing.T) {
	peer := testRecord(testPeerID, "TECH-02", "tech", "knowledge")
	var staged core.KBCreateRecordInput
	writeProposal := testSelect("InsertKBWriteProposal", testProposal("create", "", "NOTE-01", "notes", `{}`, "pending"))
	writeProposal.check = func(sql string) error { return decodeStagedPayload(sql, &staged) }
	s := newScriptedKB(t,
		testCommand("begin"), testSelect("SELECT EXISTS", []any{true}),
		testSelect("GetKBRecordByCode", peer), testLinkLock(peer),
		testSelect("GetKBRecordByID", peer), testLinkLock(peer),
		testSelect("slug = 'notes' FOR SHARE", []any{core.KBPolicyDirect}),
		testSelect("slug = 'tech' FOR SHARE", []any{core.KBPolicyPendingReview}),
		testSelect("GetKBRecordByCode"), testSelect("GetKBRecordByAlias"),
		writeProposal, testCommand("commit"),
	)
	got, err := s.CreateRecord(t.Context(), core.KBCreateRecordInput{
		RecordCode: "NOTE-01", CategorySlug: "notes", Title: "New note", BodyMarkdown: "Link to tech",
		RelatedCodes: []string{" tech-02 ", "", "TECH-02", testPeerID}, TrustTier: core.TrustAssistantDerived,
	})
	if err != nil || !reflect.DeepEqual(got, core.KBRecordWriteResult{PendingReview: true, StagedProposalID: testProposalID}) {
		t.Fatalf("create = %+v, %v", got, err)
	}
	if !reflect.DeepEqual(staged.RelatedCodes, []string{"TECH-02"}) {
		t.Fatalf("staged related codes = %v", staged.RelatedCodes)
	}
}

func TestKBApproveLinkRemovalWithoutRelationType(t *testing.T) {
	src := testRecord(testRecordID, "TECH-01", "tech", "knowledge")
	dst := testRecord(testPeerID, "NOTE-02", "notes", "knowledge")
	payload := `{"action":"remove","src_code":"TECH-01","dst_code":"NOTE-02"}`
	pending := testProposal("link", testRecordID, "TECH-01", "tech", payload, "pending")
	approved := testProposal("link", testRecordID, "TECH-01", "tech", payload, "approved")
	writeProposal := testSelect("InsertKBWriteProposal", pending)
	writeProposal.check = func(sql string) error {
		var staged core.KBLinkInput
		if err := decodeStagedPayload(sql, &staged); err != nil {
			return err
		}
		if staged.Action != "remove" || staged.RelationType != "" {
			return fmt.Errorf("expected wildcard removal payload, got %+v", staged)
		}
		return nil
	}
	deleteLink := testKBQuery{
		match: "DeleteKBRecordLink", tag: "DELETE 1",
		check: func(sql string) error {
			// The fixture has one depends_on edge. The generated delete must
			// send a wildcard and target that pair for it to affect the edge.
			for _, fragment := range []string{
				"src_record_id = '" + testRecordID + "'",
				"dst_record_id = '" + testPeerID + "'",
				"'' ::TEXT = '' OR relation_type = '' ::TEXT",
			} {
				if !strings.Contains(sql, fragment) {
					return fmt.Errorf("expected wildcard delete for a %s link, SQL: %s", core.KBRelDependsOn, sql)
				}
			}
			return nil
		},
	}
	s := newScriptedKB(t,
		testCommand("begin"), testSelect("GetKBRecordByCode", src), testLinkLock(src),
		testSelect("GetKBRecordByCode", dst), testLinkLock(dst),
		testSelect("agent_write_policy", []any{core.KBPolicyDirect}),
		testSelect("agent_write_policy", []any{core.KBPolicyPendingReview}),
		writeProposal, testCommand("commit"),
		testCommand("begin"), testSelect("GetKBWriteProposalByIDForUpdate", pending),
		testSelect("GetKBRecordByCode", src), testLinkLock(src),
		testSelect("GetKBRecordByCode", dst), testLinkLock(dst),
		deleteLink, testSelect("GetKBRecordByID", src),
		testSelect("UpdateKBWriteProposalDecision", approved), testCommand("commit"),
	)
	staged, err := s.ManageLink(t.Context(), core.KBLinkInput{
		Action: "remove", SrcCode: "TECH-01", DstCode: "NOTE-02", RelationType: " ",
		TrustTier: core.TrustAssistantDerived,
	})
	if err != nil || !staged.PendingReview || staged.Affected != 0 || staged.RelationType != "" {
		t.Fatalf("staged link removal = %+v, %v", staged, err)
	}
	result, err := s.ReviewProposal(t.Context(), core.KBReviewProposalInput{
		ProposalID: staged.StagedProposalID, Action: "approve", TrustTier: core.TrustUserExplicit,
	})
	if err != nil || result.Proposal.Status != "approved" || result.AppliedLink == nil ||
		result.AppliedLink.Affected != 1 || result.AppliedLink.RelationType != "" ||
		result.Applied == nil || result.Applied.Record.RecordID != testRecordID {
		t.Fatalf("applied link removal = %+v, %v", result, err)
	}
}

var testPayloadPattern = regexp.MustCompile(`'\\x([0-9a-f]+)'`)

func decodeStagedPayload(sql string, dest any) error {
	match := testPayloadPattern.FindStringSubmatch(sql)
	if len(match) != 2 {
		return errors.New("staged payload missing")
	}
	payload, err := hex.DecodeString(match[1])
	if err != nil {
		return err
	}
	return json.Unmarshal(payload, dest)
}

type testTimestamp string
type testJSON string
type testTags string

func testRecord(id, code, category, scope string) []any {
	return []any{
		uuid.MustParse(id), core.DefaultTenantID, code, category, "Title", "Summary",
		"Current body", testTags("{}"), "active", scope, "human", "user_explicit", 2,
		testJSON(`{"field":"current metadata"}`), "", false, testTimestamp(testTime), testTimestamp(testTime), testTimestamp(""),
	}
}

func testVersion(id string, n int32, scope, body string) []any {
	return []any{
		uuid.MustParse(testProposalID), core.DefaultTenantID, uuid.MustParse(id), int(n),
		"tech", "Title", "", body, testTags("{}"), "active", scope, testJSON("{}"),
		"Edited", "human", "user_explicit", nil, testTimestamp(testTime),
	}
}

func testProposal(action, target, code, category, payload, status string) []any {
	var targetID any
	if target != "" {
		targetID = uuid.MustParse(target)
	}
	return []any{
		uuid.MustParse(testProposalID), core.DefaultTenantID, action, targetID, code, category,
		testJSON(payload), "", "agent", "assistant_derived", status, "", testTimestamp(testTime), testTimestamp(""),
	}
}

type testKBQuery struct {
	match string
	tag   string
	rows  [][]any
	check func(string) error
}

func testSelect(match string, rows ...[]any) testKBQuery {
	return testKBQuery{match: match, tag: fmt.Sprintf("SELECT %d", len(rows)), rows: rows}
}

func testCommand(sql string) testKBQuery {
	return testKBQuery{match: sql, tag: strings.ToUpper(strings.Fields(sql)[0])}
}

func testLinkLock(record []any) testKBQuery {
	return testSelect("FOR SHARE", []any{record[2], record[3], record[9], record[18]})
}

// Exercise the public service and generated SQL through pgx without requiring
// a running database. Each script rejects unexpected statements or missing SQL.
func newScriptedKB(t *testing.T, script ...testKBQuery) *Service {
	t.Helper()
	cfg, err := pgxpool.ParseConfig("postgres://test@localhost/test?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	client, server := net.Pipe()
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	cfg.ConnConfig.DialFunc = func(context.Context, string, string) (net.Conn, error) { return client, nil }
	cfg.MaxConns = 1
	done := make(chan error, 1)
	go func() {
		defer server.Close()
		done <- runKBScript(server, script)
	}()
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		client.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		client.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return NewService(pool, nil, "")
}

func runKBScript(conn net.Conn, script []testKBQuery) error {
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	backend := pgproto3.NewBackend(conn, conn)
	if _, err := backend.ReceiveStartupMessage(); err != nil {
		return err
	}
	backend.Send(&pgproto3.AuthenticationOk{})
	backend.Send(&pgproto3.ParameterStatus{Name: "standard_conforming_strings", Value: "on"})
	backend.Send(&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"})
	backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	if err := backend.Flush(); err != nil {
		return err
	}
	status := byte('I')
	for _, step := range script {
		msg, err := backend.Receive()
		if err != nil {
			return fmt.Errorf("waiting for %q: %w", step.match, err)
		}
		query, ok := msg.(*pgproto3.Query)
		if !ok {
			return fmt.Errorf("expected query containing %q, got %T", step.match, msg)
		}
		sql := strings.Join(strings.Fields(query.String), " ")
		if !strings.Contains(sql, step.match) || (step.tag == "BEGIN" && sql != step.match) {
			return fmt.Errorf("expected query containing %q, got %s", step.match, sql)
		}
		if step.check != nil {
			if err := step.check(sql); err != nil {
				return err
			}
		}
		for i, row := range step.rows {
			fields, values := encodeKBRow(row)
			if i == 0 {
				backend.Send(&pgproto3.RowDescription{Fields: fields})
			}
			backend.Send(&pgproto3.DataRow{Values: values})
		}
		switch step.tag {
		case "BEGIN":
			status = 'T'
		case "COMMIT", "ROLLBACK":
			status = 'I'
		}
		backend.Send(&pgproto3.CommandComplete{CommandTag: []byte(step.tag)})
		backend.Send(&pgproto3.ReadyForQuery{TxStatus: status})
		if err := backend.Flush(); err != nil {
			return err
		}
	}
	msg, err := backend.Receive()
	if err != nil {
		return err
	}
	if _, ok := msg.(*pgproto3.Terminate); !ok {
		return fmt.Errorf("unexpected message after last query: %v", msg)
	}
	return nil
}

func encodeKBRow(row []any) ([]pgproto3.FieldDescription, [][]byte) {
	fields := make([]pgproto3.FieldDescription, len(row))
	values := make([][]byte, len(row))
	for i, value := range row {
		oid := uint32(pgtype.TextOID)
		switch v := value.(type) {
		case uuid.UUID:
			oid = pgtype.UUIDOID
		case int:
			oid = pgtype.Int4OID
		case bool:
			oid = pgtype.BoolOID
		case testTimestamp:
			oid = pgtype.TimestamptzOID
			if v == "" {
				value = nil
			}
		case testJSON:
			oid = pgtype.JSONBOID
		case testTags:
			oid = pgtype.TextArrayOID
		}
		fields[i] = pgproto3.FieldDescription{DataTypeOID: oid, DataTypeSize: -1, TypeModifier: -1}
		if value != nil {
			values[i] = []byte(fmt.Sprint(value))
		}
	}
	return fields, values
}

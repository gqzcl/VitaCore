package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/codegraph"
	"github.com/vitacore/vitacore/internal/library"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/vault"
)

// Input-only validation. No DB access, embedding, or side effects. Forward the
// original JSON to the SDK, not the temporary map used for validation.
func (s *Server) checkParams(action string, raw json.RawMessage) error {
	var p map[string]any
	if err := json.Unmarshal(raw, &p); err != nil || p == nil {
		return errors.New("params must be a JSON object")
	}
	if action == "kb_update_record" && p["expected_version"] == nil {
		return errors.New("missing expected_version. Read kb_get_record and copy current_version before editing")
	}
	if action == "kb_create_record" && p["category_slug"] == nil {
		return errors.New("missing category_slug. Check kb_list_categories through vitacore_read")
	}
	if err := s.agent.validators[action].Validate(p); err != nil {
		return fmt.Errorf("%s: %w. See vitacore_guide({\"action\":%q})", action, err, action)
	}
	for _, key := range s.agent.validators[action].Schema().Required {
		if value, ok := p[key].(string); ok && strings.TrimSpace(value) == "" {
			return fmt.Errorf("%s must not be blank", key)
		}
	}
	str := func(k string) string { v, _ := p[k].(string); return strings.TrimSpace(v) }
	switch action {
	case "mask_review_lesson":
		var in lessonReview
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		return in.candidate().ValidateReview()
	case "dream_decide":
		var in dreamDecisionInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		return in.validateExclusions()
	case "reflect_synthesis":
		var in synthesisInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		if len(strings.TrimSpace(in.Topic)) > 512 {
			return errors.New("reflection topic exceeds 512 bytes")
		}
		if !in.TimeWindow.Valid() {
			return errors.New("time_window requires start < end (RFC3339)")
		}
	case "recall_memory":
		var in recallInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		if !in.TimeWindow.Valid() {
			return errors.New("time_window requires start < end (RFC3339)")
		}
	case "memory_timeline":
		var in timelineInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		if len(strings.TrimSpace(in.Query)) > 512 {
			return errors.New("timeline query exceeds 512 bytes")
		}
		if !in.Window.Valid() {
			return errors.New("time_window requires start < end (RFC3339)")
		}
		if in.Anchor != "" {
			if _, err := uuid.Parse(in.Anchor); err != nil {
				return errors.New("anchor_id must be a node UUID from memory_timeline")
			}
		}
	case "code_search":
		var in codegraph.SearchRequest
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		return in.Validate()
	case "code_read":
		var in codegraph.ReadRequest
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		return in.Validate()
	case "project_context":
		var in projectInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		return in.validate()
	case "library_read":
		var in library.Query
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		return in.Validate()
	case "library_write":
		var in library.Write
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		return in.Validate()
	case "code_graph":
		var q codegraph.Query
		if err := json.Unmarshal(raw, &q); err != nil {
			return err
		}
		return q.Validate()
	case "memory_fs":
		var in memoryFSInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		return checkMemoryFSInput(in)
	case "record_insight":
		if str("summary") == "" {
			return errors.New("summary must not be blank")
		}
		var in insightInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		if mentionsL0(in.ScopeDomain, in.ThematicScope, in.SessionID, in.MentionPolicy, in.SubjectEntity, in.Predicate) {
			return errors.New("L0 persona and immutable rules are read-only")
		}
		if err := in.normalizeKind(); err != nil {
			return err
		}
		return checkFact(in.SubjectEntity, in.Predicate, in.ObjectValue, in.IsObjectEntity, in.ValidFrom, in.ValidTo)
	case "update_memory":
		if str("memory_id") == "" || str("new_content") == "" {
			return errors.New("memory_id and new_content must not be blank")
		}
		var in updateMemoryInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		if mentionsL0(in.MemoryID, in.ScopeDomain, in.ObjectValue) {
			return errors.New("L0 persona and immutable rules are read-only")
		}
		return checkInterval(in.ValidFrom, in.ValidTo)
	case "propose_memory_edit":
		for _, k := range []string{"target_table", "target_id", "scope_domain"} {
			if protectedEditTarget.MatchString(str(k)) {
				return errors.New("L0 persona and immutable rules are read-only")
			}
		}
	case "memory_forget":
		if mentionsL0(str("memory_id"), str("claim"), str("session_id"), str("scope_domain")) {
			return errors.New("L0 persona and immutable rules are read-only")
		}
		return checkForgetTarget(str("memory_id"), str("claim"), str("session_id"))
	case "vault_request":
		var in vault.Request
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		return in.Validate()
	case "practice_trial":
		var in memory.TrialInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		return in.Validate()
	case "set_practice":
		if v, ok := p["expected_revision"].(float64); !ok || v < 0 {
			return errors.New("expected_revision must be nonnegative")
		}
	case "link_memory":
		fromID, err := uuid.Parse(str("from"))
		if err != nil {
			return errors.New("two different valid UUIDs required")
		}
		toID, err := uuid.Parse(str("to"))
		if err != nil || fromID == toID {
			return errors.New("two different valid UUIDs required")
		}
	case "commit_memory":
		if protectedEditTarget.MatchString(str("session_id")) || protectedEditTarget.MatchString(str("scope_domain")) {
			return errors.New("L0 persona and immutable rules are read-only")
		}
		turns, _ := p["turns"].([]any)
		content := str("summary") != ""
		for _, v := range turns {
			turn, _ := v.(map[string]any)
			switch turn["role"] {
			case nil, "", "user", "assistant", "tool":
			default:
				return errors.New("turn role must be user, assistant, or tool")
			}
			text, _ := turn["content"].(string)
			content = content || strings.TrimSpace(text) != ""
		}
		if !content {
			return errors.New("summary or at least one non-blank turn is required")
		}
	case "kb_create_record":
		if str("category_slug") == "" {
			return errors.New("choose category_slug from vitacore_read({\"action\":\"kb_list_categories\",\"params\":{}})")
		}
	case "kb_get_record", "kb_update_record", "kb_append_entry", "kb_record_history", "kb_delete_record", "kb_restore_record", "kb_rollback_record":
		if (str("record_id") == "") == (str("record_code") == "") {
			return errors.New("pass exactly one record_code or record_id from kb_search")
		}
		if action == "kb_update_record" {
			if version, _ := p["expected_version"].(float64); version < 1 {
				return errors.New("copy a positive expected_version from kb_get_record before updating")
			}
			for _, key := range []string{"category_slug", "title", "summary", "body_markdown", "tags", "status", "scope_domain", "metadata"} {
				if p[key] != nil {
					return nil
				}
			}
			return errors.New("no changes supplied. Include changed fields such as summary or body_markdown")
		}
	}
	return nil
}

func checkInterval(from, to *time.Time) error {
	if from != nil && to != nil && !from.Before(*to) {
		return errors.New("valid_to must be after valid_from")
	}
	return nil
}

func checkFact(subject, predicate, object string, entity bool, from, to *time.Time) error {
	a, b, c := strings.TrimSpace(subject) != "", strings.TrimSpace(predicate) != "", strings.TrimSpace(object) != ""
	if (a || b || c || entity || from != nil || to != nil) && !(a && b && c) {
		return errors.New("provide subject_entity, predicate and object_value together for a graph fact, or omit all graph fields and validity dates for a summary")
	}
	return checkInterval(from, to)
}

func checkForgetTarget(id, claim, session string) error {
	n := 0
	for _, v := range []string{id, claim, session} {
		if strings.TrimSpace(v) != "" {
			n++
		}
	}
	if n != 1 {
		return errors.New("choose exactly one memory_id, claim, or session_id for explicit erasure. For corrections use update_memory")
	}
	return nil
}

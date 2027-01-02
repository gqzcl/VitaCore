package dream

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/memory"
)

type quoteContext struct {
	Text     string `json:"text"`
	Role     string `json:"role"`
	Mask     string `json:"mask,omitempty"`
	Previous string `json:"previous_reply,omitempty"`
}

func streamOf(session string) string {
	key, _ := memory.QQStream(session)
	return key
}

func sameStream(sessions []string, stream string) bool {
	if len(sessions) == 0 {
		return stream == ""
	}
	for _, session := range sessions {
		if streamOf(session) != stream {
			return false
		}
	}
	return true
}

func topicPrefix(stream string) string {
	if stream == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(stream))
	return fmt.Sprintf("qq-%x-", digest[:8])
}

// A QQ session stores one user/assistant exchange. Only adjacent turns in
// the same mask space can supply context, never the response to the quote.
func splitDialogueInputs(sc dailyScopeInput) []dailyScopeInput {
	var out []dailyScopeInput
	index := make(map[string]int)
	threads := make(map[string]string)
	exchanges := make(map[string]string)
	for _, item := range sc.Items {
		stream, mask := memory.QQStream(item.SessionID)
		i, ok := index[stream]
		if !ok {
			i = len(out)
			index[stream] = i
			part := dailyScopeInput{Scope: sc.Scope, DateLabel: sc.DateLabel, Mask: mask, stream: stream, byRef: make(map[string]dailyInputItem)}
			for _, m := range sc.Existing {
				if sameStream(m.sessions, stream) {
					m.originalSlug = m.TopicSlug
					m.TopicSlug = strings.TrimPrefix(m.TopicSlug, topicPrefix(stream))
					part.Existing = append(part.Existing, m)
				}
			}
			out = append(out, part)
		}
		part := &out[i]
		if item.SessionID != "" {
			key := logicalSessionID(item.SessionID)
			if threads[key] == "" {
				threads[key] = fmt.Sprintf("S%d", len(threads)+1)
			}
			item.Thread = threads[key]
		}
		if mask != "" && item.Kind == "turn" {
			if exchanges[item.SessionID] == "" {
				exchanges[item.SessionID] = fmt.Sprintf("X%d", len(exchanges)+1)
			}
			item.Exchange = exchanges[item.SessionID]
			if n := len(part.Items); n > 0 && item.Role == "user" {
				prev := part.Items[n-1]
				gap := item.at.Sub(prev.at)
				if prev.Kind == "turn" && prev.Role == "assistant" && prev.SessionID != item.SessionID && !item.at.IsZero() && gap >= 0 && gap <= 30*time.Minute {
					item.PreviousRef = prev.Ref
				}
			}
		}
		part.Items = append(part.Items, item)
		part.byRef[item.Ref] = item
	}
	return out
}

// Quotes must be literal and traceable. A response or derived memory can
// never stand in for what the user said in a masked conversation.
func (sc dailyScopeInput) quotedItem(text string, refs map[string]bool) (dailyInputItem, bool) {
	var match dailyInputItem
	for _, item := range sc.Items {
		if !refs[item.Ref] || !strings.Contains(item.Text, text) {
			continue
		}
		if item.Kind == "turn" && item.Role == "user" {
			if sc.Mask == "" {
				return item, true
			}
			if match.Ref != "" {
				return dailyInputItem{}, false
			}
			match = item
		} else if sc.Mask == "" && match.Ref == "" {
			match = item
		}
	}
	return match, match.Ref != ""
}

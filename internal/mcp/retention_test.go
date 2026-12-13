package mcp

import (
	"testing"
	"time"
)

func TestTypedMemoryTarget(t *testing.T) {
	at := time.Now().Add(-2 * time.Hour)
	for _, c := range []struct {
		in    insightInput
		valid bool
	}{
		{insightInput{Kind: "event", OccurredAt: &at}, true},
		{insightInput{Kind: "lesson"}, true},
		{insightInput{Kind: "fact"}, false},
		{insightInput{Kind: "archive"}, false},
		{insightInput{Kind: "event", Predicate: "decided_on"}, false},
		{insightInput{Kind: "fact", SubjectEntity: "User", Predicate: "uses_tech", ObjectValue: "Go"}, true},
	} {
		if err := c.in.normalizeKind(); (err == nil) != c.valid {
			t.Errorf("kind %q validity = %v", c.in.Kind, err)
		}
	}
}

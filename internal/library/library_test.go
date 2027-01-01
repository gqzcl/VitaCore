package library

import (
	"strings"
	"testing"
)

func TestSnapshotBoundaries(t *testing.T) {
	for _, files := range [][]File{
		{{"../file", "a"}}, {{"/root", "a"}}, {{"a/b/../f", "a"}}, {{"C:/file", "a"}},
		{{"f", "a"}, {"f", "b"}}, {{"f", "a\x00"}}, {{"f", strings.Repeat("a", 131073)}},
		{{"f", "\u200bhidden"}}, {{"f", "postgres://example:password@localhost/db"}},
		{{"a", strings.Repeat("a", 131072)}, {"b", strings.Repeat("a", 131072)}, {"c", strings.Repeat("a", 131072)}, {"d", strings.Repeat("a", 131072)}, {"e", "a"}},
	} {
		if _, err := snapshot(files); err == nil {
			t.Errorf("accepted invalid snapshot for %s", files[0].Path)
		}
	}
}
func TestLibraryInput(t *testing.T) {
	for _, w := range []Write{
		{Action: "save", Patch: Object{"title": "bad", "url": "javascript:alert(1)"}},
		{Action: "save", Patch: Object{"title": "bad", "repository": "https://user:password@example.org"}},
		{Action: "save", Patch: Object{"title": "bad", "tags": "x"}},
		{Action: "save", Patch: Object{"title": "bad", "tenant_id": "unknown"}},
		{Action: "update", Code: "LIB-0001", Patch: Object{"notes": "x"}},
		{Action: "snapshot", Code: "LIB-0001", Expected: 1},
		{Action: "trash", Code: "LIB-0001", Expected: 1, Target: 1},
	} {
		if w.Validate() == nil {
			t.Errorf("invalid %s accepted", w.Action)
		}
	}
}

package persona

import (
	"regexp"
	"strings"
	"testing"
)

func TestOverviewChineseLabelsNoEnglishLeak(t *testing.T) {
	c := NewCompiler(nil, fixtureRepo, "test_persona")
	if _, err := c.SyncFromGit(t.Context(), fixtureRepo); err != nil {
		t.Fatalf("SyncFromGit: %v", err)
	}
	ov := c.Overview()

	snakePattern := regexp.MustCompile(`^[a-z]+_[a-z0-9_]+$`)
	var checkedSections int
	for _, sec := range ov.Sections {
		if sec.Key == "core_psychology" || sec.Key == "voice_dna" || sec.Key == "lifestyle_tastes_desensitized" {
			checkedSections++
		}
		for _, item := range sec.Items {
			if snakePattern.MatchString(item.Label) {
				t.Errorf("section %q item %q leaked raw snake_case label %q", sec.Key, item.Key, item.Label)
			}
			for _, badSub := range []string{"default_self:", "playful_self_rare:", "prefers:", "dislikes:", "tilde_policy:", "easy_or_new_company:"} {
				if strings.Contains(item.Text, badSub) {
					t.Errorf("section %q item %q leaked raw subkey %q in text %q", sec.Key, item.Key, badSub, item.Text)
				}
			}
		}
	}
	if checkedSections < 3 {
		t.Fatalf("expected all 3 core persona sections, got %d", checkedSections)
	}
}

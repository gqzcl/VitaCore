package persona

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func copyPersonaRepoForAdminTest(t *testing.T) string {
	t.Helper()
	dst := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dst, "patches"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, spec := range AllowedPersonaFiles {
		raw, err := os.ReadFile(filepath.Join(fixtureRepo, spec.Path))
		if err != nil {
			t.Fatalf("read %s: %v", spec.Path, err)
		}
		if err := os.WriteFile(filepath.Join(dst, spec.Path), raw, 0o644); err != nil {
			t.Fatalf("write %s: %v", spec.Path, err)
		}
	}
	return dst
}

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

func TestReadRepoStateDetectsDiskChangesAndSyncFromDisk(t *testing.T) {
	dir := copyPersonaRepoForAdminTest(t)
	c := NewCompiler(nil, dir, "test_persona")
	if _, err := c.SyncFromGit(t.Context(), dir); err != nil {
		t.Fatalf("SyncFromGit: %v", err)
	}

	initial, err := c.ReadRepoState(t.Context(), dir)
	if err != nil {
		t.Fatalf("ReadRepoState initial: %v", err)
	}
	if initial.DiskOutOfSync || len(initial.DiskChangedFiles) != 0 {
		t.Fatalf("expected initial state in sync, got out_of_sync=%v changed=%v", initial.DiskOutOfSync, initial.DiskChangedFiles)
	}

	// Modify immutable_rules.yaml semantically and persona.ir.yaml with a comment only on disk.
	rulesPath := filepath.Join(dir, "immutable_rules.yaml")
	rulesRaw, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatal(err)
	}
	updatedRules := string(rulesRaw) + "\n  - id: \"IR-099\"\n    title: \"本地磁盘热同步\"\n    statement: \"磁盘修改后应被识别并允许直接热同步。\"\n"
	if err := os.WriteFile(rulesPath, []byte(updatedRules), 0o644); err != nil {
		t.Fatal(err)
	}
	irPath := filepath.Join(dir, "persona.ir.yaml")
	irRaw, err := os.ReadFile(irPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(irPath, append(irRaw, []byte("\n# local comment edit\n")...), 0o644); err != nil {
		t.Fatal(err)
	}

	drifted, err := c.ReadRepoState(t.Context(), dir)
	if err != nil {
		t.Fatalf("ReadRepoState drifted: %v", err)
	}
	if !drifted.DiskOutOfSync {
		t.Fatalf("expected DiskOutOfSync=true after disk edits")
	}
	if !slices.Contains(drifted.DiskChangedFiles, "immutable_rules.yaml") || !slices.Contains(drifted.DiskChangedFiles, "persona.ir.yaml") {
		t.Fatalf("expected both changed files in DiskChangedFiles, got %v", drifted.DiskChangedFiles)
	}
	for _, f := range drifted.Files {
		wantChanged := f.Path == "immutable_rules.yaml" || f.Path == "persona.ir.yaml"
		if f.DiskChanged != wantChanged {
			t.Errorf("file %s DiskChanged=%v, want %v", f.Path, f.DiskChanged, wantChanged)
		}
	}

	// Sync directly from disk without sending edited file contents.
	res, err := c.SaveRepoFiles(t.Context(), dir, SavePersonaRequest{
		Files:        map[string]string{},
		SyncFromDisk: true,
	})
	if err != nil {
		t.Fatalf("SaveRepoFiles sync_from_disk: %v", err)
	}
	if !res.Synced {
		t.Fatalf("expected res.Synced=true")
	}
	if res.State.DiskOutOfSync || len(res.State.DiskChangedFiles) != 0 {
		t.Fatalf("expected synced state clear, got out_of_sync=%v changed=%v", res.State.DiskOutOfSync, res.State.DiskChangedFiles)
	}
	var foundIR099 bool
	for _, r := range c.Overview().Rules {
		if r.ID == "IR-099" {
			foundIR099 = true
			break
		}
	}
	if !foundIR099 {
		t.Fatalf("expected IR-099 in active overview after disk sync")
	}

	// Break modes.yaml on disk and verify ReadRepoState reports DiskValidationError without failing.
	if err := os.WriteFile(filepath.Join(dir, "modes.yaml"), []byte(":::invalid_yaml:::\n  [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	broken, err := c.ReadRepoState(t.Context(), dir)
	if err != nil {
		t.Fatalf("ReadRepoState broken modes.yaml should not fail: %v", err)
	}
	if !broken.DiskOutOfSync || broken.DiskValidationError == "" {
		t.Fatalf("expected DiskOutOfSync=true and non-empty DiskValidationError, got out_of_sync=%v err=%q", broken.DiskOutOfSync, broken.DiskValidationError)
	}
}

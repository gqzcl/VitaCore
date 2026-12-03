package e2e_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepoHygieneNoLocalPathsOrPersonalHandles(t *testing.T) {
	root := repoRoot(t)
	forbidden := []struct {
		needle string
		label  string
	}{
		{"file:///home/", "host home file URI"},
		{"file:///Users/", "host macOS Users file URI"},
		{"例如 gqzcl", "personal author handle in schema/migration placeholder"},
	}

	var files []string
	for _, single := range []string{"README.md", "AGENTS.md", "web/README.md"} {
		files = append(files, filepath.Join(root, single))
	}
	for _, dir := range []string{"docs", "internal/store/migrations"} {
		walkRoot := filepath.Join(root, dir)
		err := filepath.WalkDir(walkRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			ext := filepath.Ext(path)
			if ext == ".md" || ext == ".sql" {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", walkRoot, err)
		}
	}

	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(raw)
		for _, rule := range forbidden {
			if strings.Contains(text, rule.needle) {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s contains forbidden %s (%q)", rel, rule.label, rule.needle)
			}
		}
	}
}

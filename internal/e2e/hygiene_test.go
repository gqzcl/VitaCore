package e2e_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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

// The relay matches the URI without its query string. A working list route
// alone does not guarantee that the review buttons can reach the gateway.
func TestAdminRelayDreamRoutes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "deploy", "admin-relay.nginx.example"))
	if err != nil {
		t.Fatal(err)
	}
	var routes []*regexp.Regexp
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[0] == "location" && fields[1] == "~" {
			routes = append(routes, regexp.MustCompile(fields[2]))
		}
	}
	check := func(path string, want bool) {
		t.Helper()
		for _, route := range routes {
			if route.MatchString(path) {
				if !want {
					t.Errorf("unexpected remote route %s", path)
				}
				return
			}
		}
		if want {
			t.Errorf("missing remote route %s", path)
		}
	}
	for _, suffix := range []string{"dreams", "dreams/review", "dreams/review-all"} {
		check("/admin/api/"+suffix, true)
	}
	for _, suffix := range []string{"oauth-owner", "dreams/other", "dreams/review-all/other", "dreams/review-all-extra"} {
		check("/admin/api/"+suffix, false)
	}
}

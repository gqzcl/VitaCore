package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/integrations/hooks"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
)

func TestParseStdioTrust(t *testing.T) {
	for option, want := range map[string]core.TrustTier{
		"agent": core.TrustAssistantDerived,
		"admin": core.TrustUserExplicit,
	} {
		got, err := parseStdioTrust(option)
		if err != nil || got != want {
			t.Errorf("parseStdioTrust(%q) = %q, %v, want %q", option, got, err, want)
		}
	}
	for _, value := range []string{"", "root", "user_explicit"} {
		if _, err := parseStdioTrust(value); err == nil {
			t.Errorf("parseStdioTrust(%q) accepted invalid trust", value)
		}
	}
}

func TestValidateStdioMode(t *testing.T) {
	for _, mode := range []string{"", "work_engineering", "work_analysis", "casual_chat", "incognito"} {
		if err := validateStdioMode(mode); err != nil {
			t.Errorf("validateStdioMode(%q) returned %v", mode, err)
		}
	}
	if err := validateStdioMode("work_custom"); err == nil {
		t.Error("validateStdioMode accepted an invalid mode")
	}
}

func TestDoctorJSONWithUnreachablePostgres(t *testing.T) {
	repo := t.TempDir()
	for _, name := range []string{"persona.ir.yaml", "modes.yaml", "immutable_rules.yaml"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PAVO_URL", "http://127.0.0.1:0")
	cfg := config.Config{
		PersonaRepoDir: repo,
		DatabaseURL:    "user=pavo password=doctor-test-password dbname=vitacore host=" + repo,
		TenantID:       "doctor-test",
		DefaultMode:    "work_engineering",
		ForceWorkMode:  true,
		StdioTrust:     "agent",
	}
	for _, tc := range []struct {
		name string
		args []string
		fail bool
	}{
		{name: "informational", args: []string{"--json"}},
		{name: "strict", args: []string{"--json", "--strict"}, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newDoctorCmd(func() config.Config { return cfg })
			var output bytes.Buffer
			cmd.SetOut(&output)
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs(tc.args)
			if err := cmd.Execute(); (err != nil) != tc.fail {
				t.Fatalf("Execute() = %v, want error %v", err, tc.fail)
			}
			var checks []doctorCheck
			if err := json.Unmarshal(output.Bytes(), &checks); err != nil {
				t.Fatalf("decode doctor JSON: %v\n%s", err, output.String())
			}
			want := map[string]string{
				"config": "warn", "persona_repo": "ok", "postgres": "fail",
				"embedding": "warn", "gateway": "warn", "cold_recall": "warn",
			}
			for _, check := range checks {
				if check.Status != want[check.Name] {
					t.Errorf("%s status = %q, want %q", check.Name, check.Status, want[check.Name])
				}
				delete(want, check.Name)
				if check.Detail == "" || (check.Status != doctorOK && check.Hint == "") {
					t.Errorf("incomplete check: %+v", check)
				}
			}
			if len(want) != 0 {
				t.Errorf("missing checks: %v", want)
			}
			if strings.Contains(output.String(), "doctor-test-password") {
				t.Error("doctor leaked the database password")
			}
		})
	}
}

func TestHookInstallClaude(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hooks with spaces")
	var output bytes.Buffer
	cmd := newHookCmd()
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"install", "--agent", "claude", "--dir", dir, "--mode", "work_engineering"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"pavo_recall.sh", "pavo_ingest.sh", "client_hook.py"} {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != 0o755 {
			t.Errorf("%s mode = %v, want 0755", name, info.Mode())
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want, err := hooks.EmbeddedFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the embedded script", name)
		}
	}
	for _, want := range []string{
		".claude/settings.local.json", "UserPromptSubmit", filepath.Join(dir, "pavo_recall.sh"),
		"PAVO_URL=http://127.0.0.1:8080", "mcp-stdio --mode work_engineering --force-work-mode",
	} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("missing %q from installer output:\n%s", want, output.String())
		}
	}
}

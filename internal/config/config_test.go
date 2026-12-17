package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigSearchOrderAndRelativePersonaDir(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	work := t.TempDir()
	explicitDir := t.TempDir()

	globalCfg := filepath.Join(xdg, "pavo", "env")
	if err := os.MkdirAll(filepath.Dir(globalCfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(globalCfg, []byte("PAVO_TENANT_ID=from-global\nPAVO_DEFAULT_MODE=work_analysis\nPAVO_STDIO_TRUST=admin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cwdEnv := filepath.Join(work, ".env")
	if err := os.WriteFile(cwdEnv, []byte("PAVO_TENANT_ID=from-cwd\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	explicitCfg := filepath.Join(explicitDir, "custom.env")
	if err := os.WriteFile(explicitCfg, []byte("PAVO_TENANT_ID=from-explicit\nPAVO_PERSONA_REPO_DIR=./custom-persona\nPAVO_SKILLS_DIR=./custom-skills\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("PAVO_TENANT_ID", "")
	t.Setenv("PAVO_PERSONA_REPO_DIR", "")
	t.Setenv("PAVO_SKILLS_DIR", "")
	t.Setenv("PAVO_DEFAULT_MODE", "")
	t.Setenv("PAVO_STDIO_TRUST", "")
	t.Setenv("PAVO_CONFIG", explicitCfg)

	t.Chdir(work)

	cfg := Load()
	if cfg.ConfigPath != explicitCfg || cfg.TenantID != "from-explicit" {
		t.Fatalf("explicit config = %q tenant=%q", cfg.ConfigPath, cfg.TenantID)
	}
	wantPersona := filepath.Join(explicitDir, "custom-persona")
	if cfg.PersonaRepoDir != wantPersona {
		t.Fatalf("persona dir = %q, want %q", cfg.PersonaRepoDir, wantPersona)
	}
	wantSkills := filepath.Join(explicitDir, "custom-skills")
	if cfg.SkillsDir != wantSkills {
		t.Fatalf("skills dir = %q, want %q", cfg.SkillsDir, wantSkills)
	}
	if cfg.StdioTrust != "agent" {
		t.Fatalf("default stdio trust = %q, want agent", cfg.StdioTrust)
	}

	t.Setenv("PAVO_CONFIG", "")
	cfg = Load()
	if cfg.ConfigPath != ".env" || cfg.TenantID != "from-cwd" || cfg.PersonaRepoDir != "./persona-repo" {
		t.Fatalf("cwd config = %+v", cfg)
	}

	if err := os.Remove(cwdEnv); err != nil {
		t.Fatal(err)
	}
	cfg = Load()
	if cfg.ConfigPath != globalCfg || cfg.TenantID != "from-global" || cfg.DefaultMode != "work_analysis" || cfg.StdioTrust != "admin" {
		t.Fatalf("global config = %+v", cfg)
	}
	if cfg.PersonaRepoDir != filepath.Join(xdg, "pavo", "persona-repo") {
		t.Fatalf("global relative persona dir = %q", cfg.PersonaRepoDir)
	}
}

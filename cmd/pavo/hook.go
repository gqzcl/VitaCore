package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/vitacore/vitacore/integrations/hooks"
	"github.com/vitacore/vitacore/internal/core"
)

func newHookCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "hook", Short: "Manage VitaCore client hooks"}
	var agent, dir, mode, pavoBin string
	var global bool
	install := &cobra.Command{
		Use:   "install",
		Short: "Install embedded scripts and print client configuration to merge",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			switch agent {
			case "claude", "codex", "antigravity":
			default:
				return fmt.Errorf("invalid --agent %q (expected claude, codex, or antigravity)", agent)
			}
			if mode == "" {
				return fmt.Errorf("--mode requires a persona mode")
			}
			if err := validateStdioMode(mode); err != nil {
				return err
			}
			target, err := hookInstallDir(dir, global)
			if err != nil {
				return err
			}
			bin := pavoBin
			if bin == "" {
				bin = "pavo"
			} else if strings.ContainsRune(bin, filepath.Separator) && !filepath.IsAbs(bin) {
				bin, err = filepath.Abs(bin)
				if err != nil {
					return err
				}
			}
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			for _, name := range []string{"pavo_recall.sh", "pavo_ingest.sh", "client_hook.py"} {
				data, err := hooks.EmbeddedFS.ReadFile(name)
				if err != nil {
					return err
				}
				path := filepath.Join(target, name)
				if err := installHookScript(path, data); err != nil {
					return fmt.Errorf("install %s: %w", path, err)
				}
			}
			return printHookConfig(cmd.OutOrStdout(), agent, target, mode, bin, global)
		},
	}
	install.Flags().StringVar(&agent, "agent", "claude", "Client to configure (claude|codex|antigravity)")
	install.Flags().BoolVar(&global, "global", false, "Use the user data directory and print global configuration locations")
	install.Flags().StringVar(&dir, "dir", "", "Override the script installation directory")
	install.Flags().StringVar(&mode, "mode", string(core.ModeWorkEngineering), "Persona mode for recall hooks and MCP stdio")
	install.Flags().StringVar(&pavoBin, "pavo-bin", "", "pavo executable path or command name for the generated configuration")
	cmd.AddCommand(install, newCodexCaptureCmd(), newAntigravityCaptureCmd())
	return cmd
}

func hookInstallDir(dir string, global bool) (string, error) {
	if dir == "" && global {
		dataDir := os.Getenv("XDG_DATA_HOME")
		if dataDir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			dataDir = filepath.Join(home, ".local", "share")
		}
		dir = filepath.Join(dataDir, "pavo", "hooks")
	}
	if dir == "" {
		dir = filepath.Join("integrations", "hooks")
	}
	return filepath.Abs(dir)
}

func installHookScript(path string, data []byte) error {
	if info, err := os.Lstat(path); err == nil && info.Mode() == 0o755 {
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
			return nil
		}
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".pavo-hook-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	modeErr := tmp.Chmod(0o755)
	closeErr := tmp.Close()
	for _, err := range []error{writeErr, modeErr, closeErr} {
		if err != nil {
			return err
		}
	}
	return os.Rename(tmp.Name(), path)
}

type hookHandler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
	Async   bool   `json:"async,omitempty"`
}

type hookGroup struct {
	Hooks []hookHandler `json:"hooks"`
}

func printHookConfig(out io.Writer, agent, target, mode, bin string, global bool) error {
	var report bytes.Buffer
	writeConfig := func(location string, config any) error {
		fmt.Fprintf(&report, "\nMerge into %s\n", location)
		encoder := json.NewEncoder(&report)
		encoder.SetIndent("", "  ")
		return encoder.Encode(config)
	}

	fmt.Fprintf(&report, "Installed hooks in %s\n", target)
	fmt.Fprintln(&report, "Start pavo serve and set PAVO_URL=http://127.0.0.1:8080 in the agent environment for fast recall. Set PAVO_MEMORY_API_KEY there if the gateway requires it.")

	env := "env PAVO_MODE=" + shellQuote(mode)
	mcpBin := bin
	if bin != "pavo" {
		mcpBin = shellQuote(bin)
		env += " PAVO_BIN=" + mcpBin
	}
	recall := hookHandler{Type: "command", Command: env + " " + shellQuote(filepath.Join(target, "pavo_recall.sh")), Timeout: 2}
	adapter := "python3 " + shellQuote(filepath.Join(target, "client_hook.py"))
	mcpArgs := "mcp-stdio --mode " + mode + " --force-work-mode"

	switch agent {
	case "claude", "codex":
		location := ".claude/settings.local.json"
		if agent == "codex" {
			location = ".codex/hooks.json"
		}
		if global {
			location = "~/" + location
			if agent == "claude" {
				location = "~/.claude/settings.json"
			}
		}
		config := map[string]any{"hooks": map[string][]hookGroup{"UserPromptSubmit": {{Hooks: []hookHandler{recall}}}}}
		if err := writeConfig(location, config); err != nil {
			return err
		}
		if agent == "claude" {
			scope := "local"
			if global {
				scope = "user"
			}
			fmt.Fprintf(&report, "\nRegister MCP with\nclaude mcp add --transport stdio --scope %s vitacore -- %s %s\n", scope, mcpBin, mcpArgs)
			if mode != string(core.ModeIncognito) {
				stop := hookHandler{Type: "command", Command: env + " " + adapter + " claude-stop", Timeout: 10, Async: true}
				fmt.Fprintln(&report, "\nFor optional conversation writeback, add this Stop hook.")
				if err := writeConfig(location, map[string]any{"hooks": map[string][]hookGroup{"Stop": {{Hooks: []hookHandler{stop}}}}}); err != nil {
					return err
				}
			}
		} else {
			fmt.Fprintf(&report, "\nRegister MCP with\ncodex mcp add vitacore -- %s %s\n", mcpBin, mcpArgs)
		}
	case "antigravity":
		location, mcpLocation := ".agents/hooks.json", ".agents/mcp_config.json"
		if global {
			location, mcpLocation = "~/.gemini/config/hooks.json", "~/.gemini/config/mcp_config.json"
		}
		recall.Command = env + " " + adapter + " antigravity-recall"
		if err := writeConfig(location, map[string]any{"vitacore-recall": map[string][]hookHandler{"PreInvocation": {recall}}}); err != nil {
			return err
		}
		if err := writeConfig(mcpLocation, map[string]any{"mcpServers": map[string]any{
			"vitacore": map[string]any{"command": bin, "args": strings.Fields(mcpArgs)},
		}}); err != nil {
			return err
		}
		fmt.Fprintf(&report, "\nMCP invocation\n%s %s\n", mcpBin, mcpArgs)
	}
	_, err := report.WriteTo(out)
	return err
}

func shellQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'"
}

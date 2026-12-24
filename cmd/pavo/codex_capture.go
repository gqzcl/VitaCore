package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
	"github.com/vitacore/vitacore/internal/app"
	"github.com/vitacore/vitacore/internal/codexcapture"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
)

func newCodexCaptureCmd() *cobra.Command {
	var retry, check bool
	var remotePath string
	cmd := &cobra.Command{Use: "codex", Short: "Capture opted-in Codex chat and project events", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		var cfg config.Config
		var remote *codexcapture.Remote
		var chatRoot, projectRoot string
		if cmd.Flags().Changed("remote-config") {
			var err error
			remote, err = codexcapture.LoadRemote(remotePath)
			if err != nil {
				return err
			}
			defer remote.Close()
			chatRoot, projectRoot = remote.ChatRoot, remote.ProjectRoot
			if check {
				return checkRemoteCapture(cmd.Context(), cmd.OutOrStdout(), remote)
			}
		} else if check {
			return errors.New("--check requires --remote-config")
		} else {
			chatRoot = os.Getenv("PAVO_CODEX_CHAT_ROOT")
			if !filepath.IsAbs(chatRoot) || !filepath.IsAbs(os.Getenv("PAVO_CONFIG")) {
				return errors.New("absolute PAVO_CODEX_CHAT_ROOT and PAVO_CONFIG required")
			}
			cfg = config.Load()
			projectRoot = cfg.CodexProjectRoot
		}
		var event codexcapture.Event
		if !retry {
			if err := json.NewDecoder(io.LimitReader(cmd.InOrStdin(), 8<<20)).Decode(&event); err != nil {
				return err
			}
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		state := os.Getenv("XDG_STATE_HOME")
		if !filepath.IsAbs(state) {
			state = filepath.Join(home, ".local", "state")
		}
		timeout := 1800 * time.Millisecond
		if remote != nil {
			timeout = 6500 * time.Millisecond
			if event.Name == "Stop" {
				timeout = 9000 * time.Millisecond
			}
		}
		if retry {
			timeout = 20 * time.Second
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
		defer cancel()
		var a *app.App
		defer func() {
			if a != nil {
				a.Close()
			}
		}()
		var remaining int
		for index, base := range []string{chatRoot, projectRoot} {
			if !filepath.IsAbs(base) {
				continue
			}
			var target string
			if remote != nil {
				target = remote.QueueName(base)
			} else {
				target = fmt.Sprintf("%x", captureTarget(cfg, base))
			}
			store := codexcapture.Store{
				Root:       base,
				Project:    index == 1,
				CaptureAll: remote != nil && remote.CaptureAll && index == 1,
				Dir:        filepath.Join(state, "pavo", "codex", target),
			}
			if store.Project {
				store.Dir += "-work"
			}
			if !retry && !store.Accepts(event.CWD) {
				continue
			}
			if remote != nil {
				remote.Bind(ctx, &store)
			} else {
				store.Allow = func() (bool, error) {
					if a == nil {
						if _, err := os.Stat(cfg.ConfigPath); err != nil {
							return false, err
						}
						a, err = app.New(ctx, cfg, app.Options{StdioTrustTier: core.TrustAssistantDerived})
						if err != nil {
							return false, err
						}
					}
					return a.MCPStdio.AllowsCodexScope(ctx, store.Project)
				}
				if !store.Project {
					store.Recall = func(ctx context.Context, text string, review bool) (string, []string) {
						return a.CodexContext(ctx, text, review)
					}
				}
				store.Send = func(ctx context.Context, p codexcapture.Pair) (int, error) {
					return a.MCPStdio.CaptureCodexTurn(ctx, p.Session, p.Prompt, p.Answer, store.Project)
				}
			}
			if retry {
				left, err := store.Retry(ctx)
				if err != nil {
					return err
				}
				remaining += left
				continue
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(store.Handle(ctx, event))
		}
		if remaining > 0 {
			return fmt.Errorf("%d turns still pending", remaining)
		}
		if retry {
			return nil
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(codexcapture.Output{})
	}}
	cmd.Flags().StringVar(&remotePath, "remote-config", "", "Private JSON file for HTTPS MCP capture instead of a local database")
	cmd.Flags().BoolVar(&check, "check", false, "Check remote access and policy without sending a conversation")
	cmd.Flags().BoolVar(&retry, "retry", false, "Retry local pending deliveries and expire old spool files")
	cmd.MarkFlagsMutuallyExclusive("check", "retry")
	return cmd
}

func captureTarget(cfg config.Config, root string) [32]byte {
	return sha256.Sum256([]byte(root + "\x00" + cfg.TenantID + "\x00" + cfg.DatabaseURL))
}

func checkRemoteCapture(parent context.Context, out io.Writer, remote *codexcapture.Remote) error {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	policy := make(map[string]bool)
	for scope, root := range map[string]string{"personal_life": remote.ChatRoot, "work": remote.ProjectRoot} {
		if root != "" {
			if stat, err := os.Stat(root); err != nil || !stat.IsDir() {
				return fmt.Errorf("check %s capture root", scope)
			}
			allowed, err := remote.Allowed(ctx, scope)
			if err != nil {
				return err
			}
			policy[scope] = allowed
		}
	}
	return json.NewEncoder(out).Encode(policy)
}

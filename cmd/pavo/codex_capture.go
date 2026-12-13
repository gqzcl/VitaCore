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
	var retry bool
	cmd := &cobra.Command{Use: "codex", Short: "Capture opted-in projectless Codex chat events", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		root := os.Getenv("PAVO_CODEX_CHAT_ROOT")
		if !filepath.IsAbs(root) || !filepath.IsAbs(os.Getenv("PAVO_CONFIG")) {
			return errors.New("absolute PAVO_CODEX_CHAT_ROOT and PAVO_CONFIG required")
		}
		var event codexcapture.Event
		if !retry {
			if err := json.NewDecoder(io.LimitReader(cmd.InOrStdin(), 8<<20)).Decode(&event); err != nil {
				return err
			}
			if !codexcapture.Matches(root, event.CWD) {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(codexcapture.Output{})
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
		cfg := config.Load()
		timeout := 1800 * time.Millisecond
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
		store := codexcapture.Store{Root: root, Dir: filepath.Join(state, "pavo", "codex", fmt.Sprintf("%x", captureTarget(cfg, root)))}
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
			return a.MCPStdio.AllowsCodexCapture(ctx)
		}
		store.Recall = func(ctx context.Context, text string, review bool) (string, []string) {
			return a.CodexContext(ctx, text, review)
		}
		store.Send = func(ctx context.Context, p codexcapture.Pair) (int, error) {
			return a.MCPStdio.CaptureCodexPair(ctx, p.Session, p.Prompt, p.Answer)
		}
		if retry {
			left, err := store.Retry(ctx)
			if err != nil {
				return err
			}
			if left > 0 {
				return fmt.Errorf("%d turns still pending", left)
			}
			return nil
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(store.Handle(ctx, event))
	}}
	cmd.Flags().BoolVar(&retry, "retry", false, "Retry local pending deliveries and expire old spool files")
	return cmd
}

func captureTarget(cfg config.Config, root string) [32]byte {
	return sha256.Sum256([]byte(root + "\x00" + cfg.TenantID + "\x00" + cfg.DatabaseURL))
}

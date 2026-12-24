package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
	"github.com/vitacore/vitacore/internal/codexcapture"
)

func newAntigravityCaptureCmd() *cobra.Command {
	var remotePath, rootDir, statePath string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "antigravity",
		Short: "Capture completed Antigravity desktop exchanges via remote HTTPS MCP",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if remotePath == "" {
				return errors.New("--remote-config is required")
			}
			remote, err := codexcapture.LoadRemote(remotePath)
			if err != nil {
				return err
			}
			defer remote.Close()
			if remote.ProjectRoot == "" {
				return errors.New("remote config must set project_root for Antigravity capture")
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			stateBase := os.Getenv("XDG_STATE_HOME")
			if !filepath.IsAbs(stateBase) {
				stateBase = filepath.Join(home, ".local", "state")
			}
			if rootDir == "" {
				rootDir = filepath.Join(home, ".gemini", "antigravity")
			}
			if statePath == "" {
				statePath = filepath.Join(stateBase, "pavo", "agy.json")
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
			defer cancel()

			store := codexcapture.Store{
				Root:       remote.ProjectRoot,
				Project:    true,
				CaptureAll: remote.CaptureAll,
				Dir:        filepath.Join(stateBase, "pavo", "codex", remote.QueueName(remote.ProjectRoot)+"-work"),
			}
			remote.Bind(ctx, &store)

			return codexcapture.ScanAntigravity(ctx, codexcapture.AgyScanOptions{
				Root:      rootDir,
				StatePath: statePath,
				HomeDir:   home,
				Deliver: func(ctx context.Context, sid string, ex codexcapture.AgyExchange, cwd string) codexcapture.AgyOutcome {
					return codexcapture.DeliverToStore(ctx, &store, sid, ex, cwd)
				},
			})
		},
	}
	cmd.Flags().StringVar(&remotePath, "remote-config", "", "Private JSON file for HTTPS MCP capture")
	cmd.Flags().StringVar(&rootDir, "root", "", "Antigravity app data directory (default ~/.gemini/antigravity)")
	cmd.Flags().StringVar(&statePath, "state", "", "Cursor state JSON path (default $XDG_STATE_HOME/pavo/agy.json)")
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "Maximum duration for one scan")
	return cmd
}

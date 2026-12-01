package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/vitacore/vitacore/internal/app"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
)

var version = "0.1.0-dev"

func main() {
	var tenantFlag string
	rootCmd := &cobra.Command{
		Use:     "pavo",
		Short:   "VitaCore — PostgreSQL 18 驱动的跨模型个人 Agent 记忆与人格内核",
		Version: version,
	}
	rootCmd.PersistentFlags().StringVar(&tenantFlag, "tenant", "", "覆盖默认租户 ID（默认读取 PAVO_TENANT_ID 或 default）")

	loadCfg := func() config.Config {
		cfg := config.Load()
		if strings.TrimSpace(tenantFlag) != "" {
			cfg.TenantID = strings.TrimSpace(tenantFlag)
		}
		return cfg
	}

	rootCmd.AddCommand(
		newServeCmd(loadCfg),
		newWorkerCmd(loadCfg),
		newMCPStdioCmd(loadCfg),
		newSyncCmd(loadCfg),
		newRecallCmd(loadCfg),
		newGraveyardCmd(loadCfg),
		newDreamCmd(),
		newForgetCmd(loadCfg),
	)

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
}

func newServeCmd(loadCfg func() config.Config) *cobra.Command {
	var listenAddr, upstreamURL string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "启动双轨统一网关（MCP 2026 Streamable HTTP + OpenAI 透明代理 + 管理 API）",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			if listenAddr != "" {
				cfg.ListenAddr = listenAddr
			}
			if upstreamURL != "" {
				cfg.UpstreamOpenAIBaseURL = upstreamURL
			}

			ctx, cancel := signalContext()
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{AllowDegradedDB: true})
			if err != nil {
				return err
			}
			defer application.Close()

			ln, err := net.Listen("tcp", cfg.ListenAddr)
			if err != nil {
				return fmt.Errorf("listen %s: %w", cfg.ListenAddr, err)
			}

			srv := &http.Server{
				Handler:           application.HTTPHandler(),
				ReadHeaderTimeout: 10 * time.Second,
			}

			errCh := make(chan error, 1)
			go func() {
				fmt.Fprintf(os.Stderr, "pavo serve listening on http://%s (tenant=%s, db_connected=%v)\n",
					ln.Addr().String(), cfg.TenantID, application.Pool != nil)
				if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
					errCh <- err
				}
				close(errCh)
			}()

			select {
			case err := <-errCh:
				return err
			case <-ctx.Done():
				shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer shutCancel()
				return srv.Shutdown(shutCtx)
			}
		},
	}
	cmd.Flags().StringVar(&listenAddr, "listen", "", "监听地址（默认读取 PAVO_LISTEN_ADDR）")
	cmd.Flags().StringVar(&upstreamURL, "upstream", "", "上游 OpenAI 兼容地址（默认读取 PAVO_UPSTREAM_OPENAI_BASE_URL）")
	return cmd
}

func newWorkerCmd(loadCfg func() config.Config) *cobra.Command {
	return &cobra.Command{
		Use:   "worker",
		Short: "启动异步队列消费者（A-MAC 过滤 / 联合抽取 / 租约回收）",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := signalContext()
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()

			fmt.Fprintf(os.Stderr, "pavo worker started (tenant=%s)\n", cfg.TenantID)
			err = application.Worker.Run(ctx)
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		},
	}
}

func newMCPStdioCmd(loadCfg func() config.Config) *cobra.Command {
	return &cobra.Command{
		Use:   "mcp-stdio",
		Short: "以 stdio 模式运行本地 MCP Server（适配 Claude Code / Cursor / Codex CLI）",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := signalContext()
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{AllowDegradedDB: true})
			if err != nil {
				return err
			}
			defer application.Close()

			fmt.Fprintf(os.Stderr, "pavo mcp-stdio ready (tenant=%s)\n", cfg.TenantID)
			err = application.MCPStdio.RunStdio(ctx)
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		},
	}
}

func newSyncCmd(loadCfg func() config.Config) *cobra.Command {
	var repoDir string
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "校验 persona-repo/ Git L0 Persona IR 并原子投影至 PostgreSQL",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			if repoDir != "" {
				cfg.PersonaRepoDir = repoDir
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()

			sha, err := application.Persona.SyncFromGit(ctx, cfg.PersonaRepoDir)
			if err != nil {
				return err
			}
			fmt.Printf("persona synced: tenant=%s commit=%s repo=%s\n", cfg.TenantID, sha, cfg.PersonaRepoDir)
			return nil
		},
	}
	cmd.Flags().StringVar(&repoDir, "repo", "", "L0 人格仓库目录（默认读取 PAVO_PERSONA_REPO_DIR）")
	return cmd
}

func newRecallCmd(loadCfg func() config.Config) *cobra.Command {
	var (
		modeStr   string
		scopes    []string
		workTools bool
		budget    int
		graveyard bool
		asJSON    bool
	)
	cmd := &cobra.Command{
		Use:   "recall [query]",
		Short: "在终端测试四路混合召回与双通道预算打包诊断",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{AllowDegradedDB: true})
			if err != nil {
				return err
			}
			defer application.Close()

			packet, err := application.Memory.Recall(ctx, core.RecallRequest{
				TenantID:         cfg.TenantID,
				QueryText:        args[0],
				AllowedScopes:    scopes,
				ActiveMode:       core.PersonaMode(modeStr),
				HasWorkTools:     workTools,
				BudgetTokens:     budget,
				IncludeGraveyard: graveyard,
			})
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(packet)
			}
			fmt.Printf("Recall (tenant=%s mode=%s degraded=%v latency=%dms tokens=%d)\n",
				cfg.TenantID, modeStr, packet.Degraded, packet.LatencyMS, packet.IncludedTokens)
			fmt.Printf("ExplicitFacts (%d):\n", len(packet.ExplicitFacts))
			for _, item := range packet.ExplicitFacts {
				fmt.Printf("  - [%s] %s (score=%.4f)\n", item.ScopeDomain, item.Content, item.Score)
			}
			fmt.Printf("SubconsciousHints (%d):\n", len(packet.SubconsciousHints))
			for _, item := range packet.SubconsciousHints {
				fmt.Printf("  - [%s] %s (score=%.4f)\n", item.ScopeDomain, item.Content, item.Score)
			}
			if len(packet.GraveyardWarnings) > 0 {
				fmt.Printf("GraveyardWarnings (%d):\n", len(packet.GraveyardWarnings))
				for _, item := range packet.GraveyardWarnings {
					fmt.Printf("  - [%s] %s\n", item.ScopeDomain, item.Content)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&modeStr, "mode", string(core.ModeCasualChat), "人格模态（work_engineering|work_analysis|casual_chat|incognito）")
	cmd.Flags().StringSliceVar(&scopes, "scope", nil, "允许检索的域白名单")
	cmd.Flags().BoolVar(&workTools, "work-tools", false, "模拟携带工程/运维工具（强隔离 personal_life）")
	cmd.Flags().IntVar(&budget, "budget", 1500, "记忆打包 Token 预算上限")
	cmd.Flags().BoolVar(&graveyard, "graveyard", false, "同时检索 L3 死胡同墓地")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出结果")
	return cmd
}

func newGraveyardCmd(loadCfg func() config.Config) *cobra.Command {
	var (
		scopes []string
		limit  int
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "graveyard [query]",
		Short: "检索 L3 死胡同墓地，规避已知踩坑方案",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			query := ""
			if len(args) > 0 {
				query = args[0]
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()

			entries, err := application.Memory.SearchGraveyard(ctx, cfg.TenantID, scopes, query, limit)
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(entries)
			}
			fmt.Printf("Graveyard entries (%d):\n", len(entries))
			for _, e := range entries {
				fmt.Printf("- %s: abandoned=%q -> alternative=%q\n", e.Title, e.AbandonedApproach, e.WorkingAlternative)
			}
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&scopes, "scope", nil, "允许检索的域白名单")
	cmd.Flags().IntVar(&limit, "limit", 10, "最大返回条数")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func newDreamCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "dream",
		Short: "触发离线三阶段做梦巩固（默认 --dry-run 仅生成暂存 Diff）",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Printf("pavo dream (dry-run=%v): 待 Phase 3 实现（Phase 1 基线暂不启用离线做梦引擎）\n", dryRun)
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", true, "仅生成暂存 Diff 与梦境日记，不修改主库")
	return cmd
}

func newForgetCmd(loadCfg func() config.Config) *cobra.Command {
	var sessionID, memoryID, claim, scope, reason string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "forget",
		Short: "执行单条遗忘、会话级血缘清除（--session）或 RTBF 彻底擦除并铸造墓碑",
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(sessionID) == "" && strings.TrimSpace(memoryID) == "" && strings.TrimSpace(claim) == "" {
				return errors.New("must specify at least one of --session, --id, or --claim")
			}
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()

			res, err := application.Memory.Forget(ctx, core.ForgetRequest{
				TenantID:    cfg.TenantID,
				ScopeDomain: scope,
				MemoryID:    memoryID,
				Claim:       claim,
				SessionID:   sessionID,
				Reason:      reason,
			})
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(res)
			}
			fmt.Printf("Forgot: episodes=%d edges=%d rules=%d turns=%d jobs=%d tombstone=%s session_forgotten=%v\n",
				res.EpisodesForgotten, res.EdgesRejected, res.RulesQuarantined, res.TurnsErased, res.JobsCancelled, res.TombstoneID, res.SessionForgotten)
			return nil
		},
	}
	cmd.Flags().StringVar(&sessionID, "session", "", "按会话 ID 执行原子血缘清除并写入 forgotten_sessions 墓碑")
	cmd.Flags().StringVar(&memoryID, "id", "", "按记忆 UUID（episode_id 或 edge_id）执行单条遗忘")
	cmd.Flags().StringVar(&claim, "claim", "", "按声明文本匹配遗忘并写入墓碑")
	cmd.Flags().StringVar(&scope, "scope", "general", "作用域（按 --claim 遗忘时使用）")
	cmd.Flags().StringVar(&reason, "reason", "user_requested", "遗忘原因说明")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

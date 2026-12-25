package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/vitacore/vitacore/internal/app"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/internalapi"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/oauth"
	"github.com/vitacore/vitacore/internal/persona"
)

var version = "0.2.0-dev"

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
		newOAuthCmd(loadCfg),
		newWorkerCmd(loadCfg),
		newMCPStdioCmd(loadCfg),
		newDoctorCmd(loadCfg),
		newHookCmd(),
		newSyncCmd(loadCfg),
		newExportPersonaCmd(loadCfg),
		newRecallCmd(loadCfg),
		newIngestCmd(loadCfg),
		newReembedCmd(loadCfg),
		newFactsCmd(loadCfg),
		newGraveyardCmd(loadCfg),
		newDreamCmd(loadCfg),
		newForgetCmd(loadCfg),
		newKBCmd(loadCfg),
		newFSCmd(loadCfg),
		newCodeGraphCmd(loadCfg),
	)

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func newServeCmd(loadCfg func() config.Config) *cobra.Command {
	var listenAddr string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "启动统一网关（MCP 2026/Legacy + /internal/* + 管理 API + 密匣）",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			if listenAddr != "" {
				cfg.ListenAddr = listenAddr
			}
			if err := oauth.Validate(cfg); err != nil {
				return err
			}
			if err := validateListenSecurity(cfg.ListenAddr, cfg.MemoryAPIKey, cfg.AdminAPIKey); err != nil {
				return err
			}

			ctx, cancel := signalContext()
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{AllowDegradedDB: true})
			if err != nil {
				return err
			}
			defer application.Close()

			fmt.Fprintf(os.Stderr, "pavo serve config=%s\n", configSource(cfg))
			warnDegradedDB(application)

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
	return cmd
}

func validateListenSecurity(listenAddr, memoryAPIKey, _ string) error {
	host, _, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", listenAddr, err)
	}
	loopback := strings.EqualFold(host, "localhost")
	if addr, parseErr := netip.ParseAddr(host); parseErr == nil {
		loopback = addr.IsLoopback()
	}
	if !loopback && strings.TrimSpace(memoryAPIKey) == "" {
		return errors.New("PAVO_MEMORY_API_KEY is required when listening on a non-loopback address")
	}
	return nil
}

func newWorkerCmd(loadCfg func() config.Config) *cobra.Command {
	return &cobra.Command{
		Use:   "worker",
		Short: "启动异步队列消费者（A-MAC 过滤 / 联合抽取 / 异步做梦 / 租约回收）",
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
	var trust, mode, profile string
	var forceWorkMode bool
	cmd := &cobra.Command{
		Use:   "mcp-stdio",
		Short: "以 stdio 模式运行本地 MCP Server（适配 Claude Code / Cursor / Codex CLI）",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			if !cmd.Flags().Changed("trust") {
				trust = cfg.StdioTrust
			}
			if !cmd.Flags().Changed("mode") {
				mode = cfg.DefaultMode
			}
			trustTier, err := parseStdioTrust(trust)
			if err != nil {
				return err
			}
			if err := validateStdioMode(mode); err != nil {
				return err
			}
			cfg.StdioTrust = trust
			cfg.DefaultMode = mode
			cfg.ForceWorkMode = cfg.ForceWorkMode || forceWorkMode

			ctx, cancel := signalContext()
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{AllowDegradedDB: true, StdioTrustTier: trustTier})
			if err != nil {
				return err
			}
			defer application.Close()

			if trustTier == core.TrustUserExplicit {
				fmt.Fprintln(os.Stderr, "WARNING: pavo mcp-stdio running with admin privilege (user_explicit); agents can approve KB proposals and dream runs.")
			}
			fmt.Fprintf(os.Stderr, "pavo mcp-stdio ready (config=%s, tenant=%s, trust=%s, default_mode=%q, force_work_mode=%t)\n",
				configSource(cfg), cfg.TenantID, trust, cfg.DefaultMode, cfg.ForceWorkMode)
			warnDegradedDB(application)
			err = application.MCPStdio.RunStdioProfile(ctx, profile)
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "agent", "MCP 工具目录（agent 精简、full 兼容完整目录）")
	cmd.Flags().StringVar(&trust, "trust", "", "stdio 信任级别（agent|admin，默认读取 PAVO_STDIO_TRUST）")
	cmd.Flags().StringVar(&mode, "mode", "", "默认人格模态（work_engineering|work_analysis|casual_chat|incognito，默认读取 PAVO_DEFAULT_MODE）")
	cmd.Flags().BoolVar(&forceWorkMode, "force-work-mode", false, "强制工程域隔离（也可通过 PAVO_FORCE_WORK_MODE 启用）")
	return cmd
}

func parseStdioTrust(trust string) (core.TrustTier, error) {
	switch trust {
	case "agent":
		return core.TrustAssistantDerived, nil
	case "admin":
		return core.TrustUserExplicit, nil
	default:
		return "", fmt.Errorf("invalid stdio trust %q (use --trust or PAVO_STDIO_TRUST: agent or admin)", trust)
	}
}

func validateStdioMode(mode string) error {
	switch core.PersonaMode(mode) {
	case "", core.ModeWorkEngineering, core.ModeWorkAnalysis, core.ModeCasualChat, core.ModeIncognito:
		return nil
	default:
		return fmt.Errorf("invalid mode %q (expected work_engineering, work_analysis, casual_chat, incognito, or empty)", mode)
	}
}

func configSource(cfg config.Config) string {
	if cfg.ConfigPath == "" {
		return "env-only"
	}
	return cfg.ConfigPath
}

func warnDegradedDB(application *app.App) {
	if application.DegradedDB {
		fmt.Fprintf(os.Stderr, "WARNING: PostgreSQL degraded (%s); memory/KB/dream tools will return unavailable errors.\n", application.DBInitError)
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
		fromStr, toStr, referenceStr string
		reflectOnly                  bool
		trace                        bool
		modeStr                      string
		scopes                       []string
		workTools                    bool
		budget                       int
		graveyard                    bool
		asJSON                       bool
		format                       string
		timeoutMS                    int
	)
	cmd := &cobra.Command{
		Use:   "recall [query]",
		Short: "检索记忆、按时间回溯并诊断双通道召回",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			outFormat := strings.ToLower(strings.TrimSpace(format))
			if asJSON {
				outFormat = "json"
			}
			switch outFormat {
			case "", "text":
				outFormat = "text"
			case "json", "ephemeral":
			default:
				return fmt.Errorf("unsupported format %q (expected text, json, or ephemeral)", format)
			}

			var window *core.RecallWindow
			if reflectOnly && (outFormat == "ephemeral" || trace || graveyard || referenceStr != "" || cmd.Flags().Changed("budget")) {
				return errors.New("--reflect supports text or json, scopes, mode and an explicit --from/--to window only")
			}
			if fromStr != "" || toStr != "" {
				start, startErr := time.Parse(time.RFC3339, fromStr)
				end, endErr := time.Parse(time.RFC3339, toStr)
				window = &core.RecallWindow{Start: start, End: end}
				if startErr != nil || endErr != nil || !window.Valid() {
					return errors.New("recall requires --from < --to (RFC3339)")
				}
			}
			var reference *time.Time
			if referenceStr != "" {
				stamp, err := time.Parse(time.RFC3339, referenceStr)
				if err != nil {
					return fmt.Errorf("parse --query-timestamp: %w", err)
				}
				reference = &stamp
			}
			effectiveMode := core.PersonaMode(strings.ToLower(strings.TrimSpace(modeStr)))
			hasWorkTools := workTools || cfg.ForceWorkMode
			workScope := hasWorkTools || strings.HasPrefix(string(effectiveMode), "work_")
			effectiveScopes := core.ResolveEffectiveScopes(scopes, effectiveMode, workScope)
			if outFormat == "ephemeral" && (strings.TrimSpace(args[0]) == "" || len(effectiveScopes) == 0) {
				return nil
			}

			timeout := 5 * time.Second
			if outFormat == "ephemeral" {
				limit := 200 * time.Millisecond
				if cfg.RecallTimeoutMS > 0 && cfg.RecallTimeoutMS < 200 {
					limit = time.Duration(cfg.RecallTimeoutMS) * time.Millisecond
				}
				if timeoutMS > 0 {
					limit = time.Duration(timeoutMS) * time.Millisecond
				}
				timeout = limit
			} else if timeoutMS > 0 {
				timeout = time.Duration(timeoutMS) * time.Millisecond
			}

			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{AllowDegradedDB: true})
			if err != nil {
				if outFormat == "ephemeral" {
					return nil
				}
				return err
			}
			defer application.Close()
			if application.Memory == nil {
				if outFormat == "ephemeral" {
					return nil
				}
				return errors.New("memory service unavailable")
			}

			if reflectOnly {
				result, err := application.Memory.ReflectSynthesis(ctx, core.ReflectSynthesisRequest{Topic: args[0], TenantID: cfg.TenantID, AllowedScopes: scopes, ActiveMode: effectiveMode, HasWorkTools: hasWorkTools, TimeWindow: window, ReadOnly: true})
				if err != nil {
					return err
				}
				if outFormat == "json" {
					return printJSON(result)
				}
				fmt.Printf("检索 %d 轮 · %d 条证据 · %d 处分歧（只读）\n%s\n", len(result.Rounds), len(result.Evidence), len(result.Conflicts), result.Synthesized)
				return nil
			}
			packet, err := application.Memory.Recall(ctx, core.RecallRequest{
				TimeWindow:       window,
				QueryTimestamp:   reference,
				Trace:            trace,
				TenantID:         cfg.TenantID,
				QueryText:        args[0],
				AllowedScopes:    effectiveScopes,
				ActiveMode:       effectiveMode,
				HasWorkTools:     hasWorkTools,
				BudgetTokens:     budget,
				IncludeGraveyard: graveyard,
			})
			if err != nil {
				if outFormat == "ephemeral" {
					return nil
				}
				return err
			}
			if outFormat == "ephemeral" {
				filtered := internalapi.FilterPacket(packet, effectiveScopes, graveyard)
				if rendered := internalapi.RenderEphemeral(filtered); rendered != "" {
					fmt.Println(rendered)
				}
				return nil
			}
			if outFormat == "json" {
				return printJSON(packet)
			}
			fmt.Printf("Recall (tenant=%s mode=%s degraded=%v latency=%dms tokens=%d)\n",
				cfg.TenantID, modeStr, packet.Degraded, packet.LatencyMS, packet.IncludedTokens)
			if window := packet.TimeWindow; window != nil {
				fmt.Printf("Window: [%s, %s)\n", window.Start.Format(time.RFC3339), window.End.Format(time.RFC3339))
			}
			fmt.Printf("ExplicitFacts (%d):\n", len(packet.ExplicitFacts))
			for _, item := range packet.ExplicitFacts {
				fmt.Printf("  - [%s] %s (score=%.4f)\n", item.ScopeDomain, item.DatedContent(), item.Score)
				if item.Trace != nil {
					fmt.Printf("    %s\n", item.Trace)
				}
			}
			for _, pattern := range packet.Observations {
				fmt.Printf("  观察（非规则）：%s [%s]\n", pattern.Summary, strings.Join(pattern.EvidenceIDs, ", "))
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
	cmd.Flags().StringVar(&fromStr, "from", "", "回溯起点（含，RFC3339，与 --to 配对）")
	cmd.Flags().StringVar(&toStr, "to", "", "回溯终点（不含，RFC3339）")
	cmd.Flags().StringVar(&referenceStr, "query-timestamp", "", "解析相对日期的参考时间（RFC3339）")
	cmd.Flags().BoolVar(&trace, "trace", false, "显示显式事实与事件的检索排名和融合分数")
	cmd.Flags().BoolVar(&reflectOnly, "reflect", false, "只读复盘：按主题追溯事件、因果陈述及反例，不创建提案")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出结果")
	cmd.Flags().StringVar(&format, "format", "text", "输出格式（text|json|ephemeral）")
	cmd.Flags().IntVar(&timeoutMS, "timeout-ms", 0, "召回超时上限（毫秒；ephemeral 模式默认 200ms 失败静默降级）")
	return cmd
}

func newReembedCmd(loadCfg func() config.Config) *cobra.Command {
	var (
		dryRun      bool
		apply       bool
		targetModel string
		sourceModel string
		tables      []string
		batchSize   int
		limit       int
		asJSON      bool
	)
	cmd := &cobra.Command{
		Use:   "reembed",
		Short: "受控回填历史向量或切换至新模型空间（默认 --dry-run 只读预览）",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			if apply {
				dryRun = false
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()

			res, err := application.Memory.Reembed(ctx, core.ReembedRequest{
				TenantID:    cfg.TenantID,
				TargetModel: targetModel,
				SourceModel: sourceModel,
				Tables:      tables,
				BatchSize:   batchSize,
				Limit:       limit,
				DryRun:      dryRun,
			})
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(res)
			}
			fmt.Printf("Reembed (tenant=%s target=%s dry_run=%v total_seen=%d total_done=%d)\n",
				res.TenantID, res.TargetModel, res.DryRun, res.TotalSeen, res.TotalDone)
			for _, t := range res.Tables {
				fmt.Printf("  - %s: candidate=%d updated=%d skipped=%d failed=%d\n",
					t.Table, t.Candidate, t.Updated, t.Skipped, t.Failed)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", true, "仅统计待回填行数，不修改数据库")
	cmd.Flags().BoolVar(&apply, "apply", false, "实际执行向量回填与空间切换（等价于 --dry-run=false）")
	cmd.Flags().StringVar(&targetModel, "target-model", "", "目标向量空间模型标识（默认当前 PAVO_EMBEDDING_MODEL）")
	cmd.Flags().StringVar(&sourceModel, "source-model", "", "仅回填指定旧模型空间（留空匹配所有缺向量或异空间行）")
	cmd.Flags().StringSliceVar(&tables, "tables", nil, "限定表：episodes,edges,rules,tombstones,entities,style_anchors,kb_records")
	cmd.Flags().IntVar(&batchSize, "batch-size", 50, "每批更新行数")
	cmd.Flags().IntVar(&limit, "limit", 0, "本次最多处理总行数（0 表示使用安全表上限）")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func newFactsCmd(loadCfg func() config.Config) *cobra.Command {
	factsCmd := &cobra.Command{
		Use:   "facts",
		Short: "L1 双时态事实治理（候选审阅/晋升/驳回、实体别名、图谱查询）",
	}

	var scopes []string
	var includeQuarantined, asJSON bool
	var limit int
	pendingCmd := &cobra.Command{
		Use:   "pending",
		Short: "列出待人工审阅的 L1 候选/冲突事实边",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			items, err := application.Memory.ListCandidateFacts(ctx, cfg.TenantID, scopes, includeQuarantined, limit)
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(items)
			}
			fmt.Printf("Candidate facts (%d):\n", len(items))
			for _, f := range items {
				fmt.Printf("- %s [%s] (%s %s -> %s) conflict=%v tier=%s valid=[%s, upper_inf=%v]\n",
					f.EdgeID, f.ScopeDomain, f.SrcName, f.Predicate, f.FactSentence, f.ConflictFlag,
					f.SourceTrustTier, f.ValidFrom.Format(time.RFC3339), f.ValidUpperInf)
			}
			return nil
		},
	}
	pendingCmd.Flags().StringSliceVar(&scopes, "scope", nil, "过滤作用域")
	pendingCmd.Flags().BoolVar(&includeQuarantined, "include-quarantined", false, "包含 quarantined 隔离边")
	pendingCmd.Flags().IntVar(&limit, "limit", 20, "最大返回条数")
	pendingCmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")

	var allowUntrusted bool
	var approveReason string
	var approveJSON bool
	approveCmd := &cobra.Command{
		Use:   "approve <edge-id>",
		Short: "人工批准并将候选事实边晋升为 verified（自动截断重叠排他旧边）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			res, err := application.Memory.ReviewCandidateFact(ctx, core.FactReviewRequest{
				TenantID:             cfg.TenantID,
				EdgeID:               args[0],
				Action:               "approve",
				Reason:               approveReason,
				AllowUntrustedBypass: allowUntrusted,
			})
			if err != nil {
				return err
			}
			if approveJSON {
				return printJSON(res)
			}
			fmt.Printf("Approved edge %s -> %s (superseded=%d)\n", res.EdgeID, res.NewTrustState, res.SupersededCount)
			return nil
		},
	}
	approveCmd.Flags().BoolVar(&allowUntrusted, "allow-untrusted", false, "显式人工覆写：允许晋升 external_tool_untrusted/system_runtime 来源边")
	approveCmd.Flags().StringVar(&approveReason, "reason", "human_approved", "审阅备注")
	approveCmd.Flags().BoolVar(&approveJSON, "json", false, "以 JSON 格式输出")

	var rejectReason string
	var rejectJSON bool
	rejectCmd := &cobra.Command{
		Use:   "reject <edge-id>",
		Short: "驳回候选事实边（关闭 system_period 并铸造防复活墓碑）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			res, err := application.Memory.ReviewCandidateFact(ctx, core.FactReviewRequest{
				TenantID: cfg.TenantID,
				EdgeID:   args[0],
				Action:   "reject",
				Reason:   rejectReason,
			})
			if err != nil {
				return err
			}
			if rejectJSON {
				return printJSON(res)
			}
			fmt.Printf("Rejected edge %s -> %s (tombstone=%s)\n", res.EdgeID, res.NewTrustState, res.TombstoneID)
			return nil
		},
	}
	rejectCmd.Flags().StringVar(&rejectReason, "reason", "human_rejected", "驳回原因")
	rejectCmd.Flags().BoolVar(&rejectJSON, "json", false, "以 JSON 格式输出")

	var aliasScope, entityType string
	aliasCmd := &cobra.Command{
		Use:   "alias <canonical-name> <alias-name>",
		Short: "注册实体别名以辅助消歧与图谱检索",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			id, err := application.Memory.RegisterAlias(ctx, core.EntityAliasInput{
				TenantID:      cfg.TenantID,
				ScopeDomain:   aliasScope,
				CanonicalName: args[0],
				EntityType:    entityType,
				AliasName:     args[1],
				Confidence:    1.0,
			})
			if err != nil {
				return err
			}
			fmt.Printf("Registered alias %q -> %q (entity=%s)\n", args[1], args[0], id)
			return nil
		},
	}
	aliasCmd.Flags().StringVar(&aliasScope, "scope", "general", "作用域")
	aliasCmd.Flags().StringVar(&entityType, "entity-type", "entity", "实体类型")

	var graphScopes []string
	var graphMode, asOfStr string
	var graphDepth, graphMax int
	var graphJSON bool
	graphCmd := &cobra.Command{
		Use:   "graph <query>",
		Short: "按时间点查询 1-2 跳双时态知识图谱及原文引证",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			var asOf *time.Time
			if strings.TrimSpace(asOfStr) != "" {
				t, err := time.Parse(time.RFC3339, strings.TrimSpace(asOfStr))
				if err != nil {
					return fmt.Errorf("parse --as-of RFC3339: %w", err)
				}
				asOf = &t
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			res, err := application.Memory.QueryGraph(ctx, core.GraphQueryRequest{
				TenantID:      cfg.TenantID,
				QueryText:     args[0],
				AllowedScopes: graphScopes,
				ActiveMode:    core.PersonaMode(graphMode),
				AsOfTime:      asOf,
				MaxDepth:      graphDepth,
				MaxResults:    graphMax,
			})
			if err != nil {
				return err
			}
			if graphJSON {
				return printJSON(res)
			}
			fmt.Printf("Graph query %q: seeds=%d edges=%d\n", args[0], len(res.SeedEntities), len(res.Edges))
			for _, e := range res.Edges {
				fmt.Printf("  - [depth=%d] %s (%s) valid_from=%s upper_inf=%v\n",
					e.Depth, e.FactSentence, e.Predicate, e.ValidFrom.Format(time.RFC3339), e.ValidUpperInf)
			}
			return nil
		},
	}
	graphCmd.Flags().StringSliceVar(&graphScopes, "scope", nil, "作用域白名单")
	graphCmd.Flags().StringVar(&graphMode, "mode", string(core.ModeCasualChat), "人格模态")
	graphCmd.Flags().StringVar(&asOfStr, "as-of", "", "历史时间点（RFC3339）")
	graphCmd.Flags().IntVar(&graphDepth, "depth", 2, "最大跳数（1-3）")
	graphCmd.Flags().IntVar(&graphMax, "limit", 20, "最大返回边数")
	graphCmd.Flags().BoolVar(&graphJSON, "json", false, "以 JSON 格式输出")

	factsCmd.AddCommand(pendingCmd, approveCmd, rejectCmd, aliasCmd, graphCmd)
	return factsCmd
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
				return printJSON(entries)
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

func newDreamCmd(loadCfg func() config.Config) *cobra.Command {
	var (
		dryRun  bool
		async   bool
		fromStr string
		toStr   string
		asJSON  bool
	)
	dreamCmd := &cobra.Command{
		Use:   "dream",
		Short: "离线三阶段做梦巩固（Light → REM → Deep 只读暂存、审阅、部分接受与回滚）",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			to := time.Now().UTC()
			from := to.Add(-24 * time.Hour)
			if strings.TrimSpace(fromStr) != "" {
				t, err := time.Parse(time.RFC3339, strings.TrimSpace(fromStr))
				if err != nil {
					return fmt.Errorf("parse --from RFC3339: %w", err)
				}
				from = t
			}
			if strings.TrimSpace(toStr) != "" {
				t, err := time.Parse(time.RFC3339, strings.TrimSpace(toStr))
				if err != nil {
					return fmt.Errorf("parse --to RFC3339: %w", err)
				}
				to = t
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()

			if async {
				res, err := application.Dream.TriggerAsync(ctx, core.DreamTriggerRequest{
					TenantID: cfg.TenantID,
					From:     &from,
					To:       &to,
				})
				if err != nil {
					return err
				}
				if asJSON {
					return printJSON(res)
				}
				fmt.Printf("Dream job queued: job_id=%s key=%s window=[%s, %s]\n",
					res.JobID, res.IdempotencyKey, res.From.Format(time.RFC3339), res.To.Format(time.RFC3339))
				return nil
			}
			if !dryRun {
				return errors.New("high-risk dream changes must be staged first via --dry-run and then approved with `pavo dream accept|partial-accept`")
			}

			runID, err := application.Dream.RunDry(ctx, cfg.TenantID, from, to)
			if err != nil {
				return err
			}
			inspected, err := application.Dream.Inspect(ctx, cfg.TenantID, runID)
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(inspected)
			}
			fmt.Printf("Dream staged: run_id=%s status=%s proposals=%d\n\n%s\n",
				inspected.Run.DreamRunID, inspected.Run.Status, len(inspected.Proposals), inspected.UnifiedDiffMD)
			return nil
		},
	}
	dreamCmd.Flags().BoolVar(&dryRun, "dry-run", true, "仅生成暂存 Diff 与梦境日记，不修改主库")
	dreamCmd.Flags().BoolVar(&async, "async", false, "向异步队列入队 dream_run 任务由 worker 执行")
	dreamCmd.Flags().StringVar(&fromStr, "from", "", "窗口起始时间（RFC3339，默认 24 小时前）")
	dreamCmd.Flags().StringVar(&toStr, "to", "", "窗口结束时间（RFC3339，默认当前时间）")
	dreamCmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")

	var inspectJSON bool
	inspectCmd := &cobra.Command{
		Use:   "inspect [run-id]",
		Short: "查看指定或最近一次做梦的提案、Unified Diff 与状态",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			runID := ""
			if len(args) == 1 {
				runID = args[0]
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			res, err := application.Dream.Inspect(ctx, cfg.TenantID, runID)
			if err != nil {
				return err
			}
			if inspectJSON {
				return printJSON(res)
			}
			fmt.Printf("Dream run %s (status=%s proposals=%d)\n\n%s\n",
				res.Run.DreamRunID, res.Run.Status, len(res.Proposals), res.UnifiedDiffMD)
			return nil
		},
	}
	inspectCmd.Flags().BoolVar(&inspectJSON, "json", false, "以 JSON 格式输出")

	diaryCmd := &cobra.Command{
		Use:   "diary",
		Short: "输出最近一次做梦的人类审阅梦境日记（DREAMS.md，严禁注入 LLM）",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			res, err := application.Dream.LatestDiary(ctx, cfg.TenantID)
			if err != nil {
				return err
			}
			fmt.Println(res.NarrativeDiary)
			return nil
		},
	}

	acceptCmd := &cobra.Command{
		Use:   "accept <run-id>",
		Short: "单事务批准并应用该次做梦的全部暂存提案（保留回滚快照）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := reviewDream(ctx, cfg, func(service core.DreamService) error {
				return service.ApplyDecisionForTenant(ctx, cfg.TenantID, args[0], "accept", nil)
			}); err != nil {
				return err
			}
			fmt.Printf("Dream run %s accepted.\n", args[0])
			return nil
		},
	}

	var excludeIDs []string
	partialAcceptCmd := &cobra.Command{
		Use:   "partial-accept <run-id>",
		Short: "部分批准提案（通过 --exclude 排除指定 proposal_id）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := reviewDream(ctx, cfg, func(service core.DreamService) error {
				return service.ApplyDecisionForTenant(ctx, cfg.TenantID, args[0], "partial_accept", excludeIDs)
			}); err != nil {
				return err
			}
			fmt.Printf("Dream run %s partially accepted (excluded=%d).\n", args[0], len(excludeIDs))
			return nil
		},
	}
	partialAcceptCmd.Flags().StringSliceVar(&excludeIDs, "exclude", nil, "排除不应用的 proposal_id 列表")

	rejectCmd := &cobra.Command{
		Use:   "reject <run-id>",
		Short: "整批拒绝该次做梦暂存提案（零主库修改）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := reviewDream(ctx, cfg, func(service core.DreamService) error {
				return service.ApplyDecisionForTenant(ctx, cfg.TenantID, args[0], "reject", nil)
			}); err != nil {
				return err
			}
			fmt.Printf("Dream run %s rejected.\n", args[0])
			return nil
		},
	}

	rollbackCmd := &cobra.Command{
		Use:   "rollback <run-id>",
		Short: "按单事务快照一键回滚已应用的做梦变更",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := reviewDream(ctx, cfg, func(service core.DreamService) error {
				return service.RollbackForTenant(ctx, cfg.TenantID, args[0])
			}); err != nil {
				return err
			}
			fmt.Printf("Dream run %s rolled back.\n", args[0])
			return nil
		},
	}

	dreamCmd.AddCommand(&cobra.Command{Use: "delegate TURN_ID [TURN_ID...]", Short: "委托一次工作域 REM 整理，返回可交给 MCP 的任务编号", Args: cobra.RangeArgs(1, 5), RunE: func(cmd *cobra.Command, args []string) error {
		cfg := loadCfg()
		ids := make([]uuid.UUID, len(args))
		for i, arg := range args {
			id, err := uuid.Parse(arg)
			if err != nil {
				return err
			}
			ids[i] = id
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 15*time.Second)
		defer cancel()
		a, err := app.New(ctx, cfg, app.Options{})
		if err != nil {
			return err
		}
		defer a.Close()
		id, err := a.Dream.Delegate(ctx, cfg.TenantID, ids)
		if err != nil {
			return err
		}
		return printJSON(map[string]string{"task_id": id})
	}})
	dreamCmd.AddCommand(inspectCmd, diaryCmd, acceptCmd, partialAcceptCmd, rejectCmd, rollbackCmd)
	return dreamCmd
}

func reviewDream(ctx context.Context, cfg config.Config, review func(core.DreamService) error) error {
	application, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		return err
	}
	defer application.Close()
	service, ok := any(application.Dream).(core.DreamService)
	if !ok {
		return errors.New("tenant-aware dream review is unavailable")
	}
	return review(service)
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
				return printJSON(res)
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

func newExportPersonaCmd(loadCfg func() config.Config) *cobra.Command {
	var (
		target         string
		modeStr        string
		format         string
		outPath        string
		replaceMarkers bool
		overwrite      bool
		skillName      string
		noMCPProtocol  bool
		asJSON         bool
	)
	cmd := &cobra.Command{
		Use:   "export-persona",
		Short: "只读导出适配外部 Agent/平台的 L0 编译人格（支持 marker 区块安全合并）",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			application, err := app.New(ctx, cfg, app.Options{SkipDB: true})
			if err != nil {
				return err
			}
			defer application.Close()

			res, err := application.Persona.ExportPersona(ctx, core.PersonaExportRequest{
				Target:             target,
				Mode:               core.PersonaMode(strings.TrimSpace(modeStr)),
				Format:             format,
				IncludeMCPProtocol: !noMCPProtocol,
				SkillName:          skillName,
			})
			if err != nil {
				return err
			}

			dest := strings.TrimSpace(outPath)
			if dest == "" || dest == "-" {
				if asJSON {
					return printJSON(res)
				}
				fmt.Print(res.Content)
				if !strings.HasSuffix(res.Content, "\n") {
					fmt.Println()
				}
				return nil
			}

			finalContent := res.Content
			existing, readErr := os.ReadFile(dest)
			switch {
			case readErr == nil:
				if replaceMarkers {
					finalContent = persona.MergeMarkedBlock(string(existing), res.Content)
				} else if !overwrite {
					return fmt.Errorf("refusing to overwrite existing %s without --replace-markers or --overwrite", dest)
				}
			case errors.Is(readErr, os.ErrNotExist):
				if replaceMarkers {
					finalContent = persona.MergeMarkedBlock("", res.Content)
				}
			default:
				return fmt.Errorf("read target %s: %w", dest, readErr)
			}
			if !strings.HasSuffix(finalContent, "\n") {
				finalContent += "\n"
			}
			if dir := filepath.Dir(dest); dir != "" && dir != "." {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return fmt.Errorf("create output directory: %w", err)
				}
			}
			if err := os.WriteFile(dest, []byte(finalContent), 0o644); err != nil {
				return fmt.Errorf("write %s: %w", dest, err)
			}
			if asJSON {
				return printJSON(res)
			}
			fmt.Printf("persona exported: target=%s mode=%s tokens=%d path=%s\n", res.Target, res.Mode, res.TokenEstimate, dest)
			return nil
		},
	}
	cmd.Flags().StringVar(&target, "target", "openai", "导出目标（gemini|claude|openai|deepseek|qwen|gemini-skill|compact）")
	cmd.Flags().StringVar(&modeStr, "mode", string(core.ModeCasualChat), "编译人格模态（work_engineering|work_analysis|casual_chat|incognito）")
	cmd.Flags().StringVar(&format, "format", "", "导出格式（full|compact）")
	cmd.Flags().StringVar(&outPath, "out", "", "输出文件路径（留空或 '-' 输出到标准输出）")
	cmd.Flags().BoolVar(&replaceMarkers, "replace-markers", false, "仅替换文件中的 <!-- VITACORE:BEGIN/END --> 区块，保留宿主规则其余内容")
	cmd.Flags().BoolVar(&overwrite, "overwrite", false, "允许全量覆盖已存在目标文件（推荐优先使用 --replace-markers）")
	cmd.Flags().StringVar(&skillName, "skill-name", "", "当 --target gemini-skill 时自定义 SKILL.md 名称")
	cmd.Flags().BoolVar(&noMCPProtocol, "no-mcp-protocol", false, "不附加 MCP 无状态协议提示")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出结果")
	return cmd
}

type cliIngestTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type cliIngestPayload struct {
	SessionID     string          `json:"session_id"`
	ScopeDomain   string          `json:"scope_domain"`
	Channel       string          `json:"channel"`
	ModelFamily   string          `json:"model_family"`
	ModelID       string          `json:"model_id"`
	Turns         []cliIngestTurn `json:"turns"`
	UserText      string          `json:"user_text"`
	AssistantText string          `json:"assistant_text"`
}

func newIngestCmd(loadCfg func() config.Config) *cobra.Command {
	var (
		sessionID string
		scope     string
		channel   string
		role      string
		content   string
		useStdin  bool
		dryRun    bool
		asJSON    bool
	)
	cmd := &cobra.Command{
		Use:   "ingest",
		Short: "将外部 Agent / 归档对话安全去噪并异步入库提取记忆",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			var payload cliIngestPayload
			if useStdin {
				raw, err := io.ReadAll(io.LimitReader(os.Stdin, 8<<20))
				if err != nil {
					return fmt.Errorf("read stdin: %w", err)
				}
				trimmed := strings.TrimSpace(string(raw))
				switch {
				case strings.HasPrefix(trimmed, "{"):
					if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
						return fmt.Errorf("decode stdin ingest json: %w", err)
					}
				case strings.HasPrefix(trimmed, "["):
					if err := json.Unmarshal([]byte(trimmed), &payload.Turns); err != nil {
						return fmt.Errorf("decode stdin turns json: %w", err)
					}
				case trimmed != "":
					payload.Turns = append(payload.Turns, cliIngestTurn{Role: role, Content: string(raw)})
				}
			}
			if strings.TrimSpace(content) != "" {
				payload.Turns = append(payload.Turns, cliIngestTurn{Role: role, Content: content})
			}
			if strings.TrimSpace(payload.UserText) != "" {
				payload.Turns = append(payload.Turns, cliIngestTurn{Role: "user", Content: payload.UserText})
			}
			if strings.TrimSpace(payload.AssistantText) != "" {
				payload.Turns = append(payload.Turns, cliIngestTurn{Role: "assistant", Content: payload.AssistantText})
			}
			if len(payload.Turns) == 0 {
				return errors.New("no turns supplied: use --stdin or --content")
			}

			if cmd.Flags().Changed("session") || strings.TrimSpace(payload.SessionID) == "" {
				payload.SessionID = strings.TrimSpace(sessionID)
			}
			if payload.SessionID == "" {
				payload.SessionID = uuid.NewString()
			}
			if cmd.Flags().Changed("scope") || strings.TrimSpace(payload.ScopeDomain) == "" {
				payload.ScopeDomain = scope
			}
			effectiveScope := strings.ToLower(strings.TrimSpace(payload.ScopeDomain))
			if effectiveScope == "" {
				effectiveScope = "general"
			}
			if cmd.Flags().Changed("channel") || strings.TrimSpace(payload.Channel) == "" {
				payload.Channel = channel
			}
			effectiveChannel := strings.TrimSpace(payload.Channel)
			if effectiveChannel == "" {
				effectiveChannel = "cli"
			}

			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			defense := memory.Defense{}
			previousHash := "genesis"
			records := make([]core.TurnIngestRecord, 0, len(payload.Turns))
			for _, turn := range payload.Turns {
				stripped := strings.TrimSpace(defense.StripEphemeralBlocks(turn.Content))
				if stripped == "" {
					continue
				}
				turnRole := strings.ToLower(strings.TrimSpace(turn.Role))
				if turnRole == "" {
					turnRole = strings.ToLower(strings.TrimSpace(role))
				}
				var tier core.TrustTier
				switch turnRole {
				case "user":
					tier = core.TrustUserExplicit
				case "assistant":
					tier = core.TrustAssistantDerived
				case "tool":
					tier = core.TrustExternalUntrusted
				default:
					return fmt.Errorf("invalid turn role %q (expected user|assistant|tool)", turn.Role)
				}
				meta := core.SanitizedTurn{
					TenantID:    cfg.TenantID,
					SessionID:   payload.SessionID,
					SessionKind: "interactive",
					ScopeDomain: effectiveScope,
					Channel:     effectiveChannel,
					Role:        turnRole,
					TrustTier:   tier,
					ModelFamily: strings.TrimSpace(payload.ModelFamily),
					ModelID:     strings.TrimSpace(payload.ModelID),
				}
				clean, err := defense.SanitizeTurn(ctx, stripped, previousHash, meta)
				if err != nil {
					return fmt.Errorf("sanitize turn: %w", err)
				}
				if strings.TrimSpace(clean.CleanContent) == "" {
					continue
				}
				previousHash = clean.TurnChainHash
				records = append(records, core.TurnIngestRecord{
					TenantID:    meta.TenantID,
					SessionID:   meta.SessionID,
					SessionKind: meta.SessionKind,
					ScopeDomain: meta.ScopeDomain,
					Channel:     meta.Channel,
					Role:        meta.Role,
					TrustTier:   meta.TrustTier,
					ModelFamily: meta.ModelFamily,
					ModelID:     meta.ModelID,
					RawContent:  clean.CleanContent,
					TokenCount:  core.EstimateTokens(clean.CleanContent),
				})
			}
			if len(records) == 0 {
				return errors.New("at least one non-empty sanitized turn is required")
			}

			summaryTier := string(records[0].TrustTier)
			for _, rec := range records[1:] {
				if string(rec.TrustTier) != summaryTier {
					summaryTier = string(core.TrustUserExplicit)
					break
				}
			}

			if dryRun {
				preview := struct {
					DryRun         bool                    `json:"dry_run"`
					TenantID       string                  `json:"tenant_id"`
					SessionID      string                  `json:"session_id"`
					ScopeDomain    string                  `json:"scope_domain"`
					Channel        string                  `json:"channel"`
					TurnsPrepared  int                     `json:"turns_prepared"`
					TrustTier      string                  `json:"trust_tier"`
					PreparedRecord []core.TurnIngestRecord `json:"records,omitempty"`
				}{
					DryRun:         true,
					TenantID:       cfg.TenantID,
					SessionID:      payload.SessionID,
					ScopeDomain:    effectiveScope,
					Channel:        effectiveChannel,
					TurnsPrepared:  len(records),
					TrustTier:      summaryTier,
					PreparedRecord: records,
				}
				if asJSON {
					return printJSON(preview)
				}
				fmt.Printf("Dry-run ingest: tenant=%s session=%s scope=%s channel=%s prepared=%d tier=%s\n",
					preview.TenantID, preview.SessionID, preview.ScopeDomain, preview.Channel, preview.TurnsPrepared, preview.TrustTier)
				return nil
			}

			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()

			inserted, err := application.Memory.IngestTurnsAtomic(ctx, records, "extract_turns")
			if err != nil {
				return err
			}
			res := core.CommitMemoryResult{
				TenantID:      cfg.TenantID,
				SessionID:     payload.SessionID,
				ScopeDomain:   effectiveScope,
				TurnsIngested: inserted,
				QueuedAsync:   inserted > 0,
				TrustTier:     summaryTier,
			}
			if asJSON {
				return printJSON(res)
			}
			fmt.Printf("Ingested: tenant=%s session=%s scope=%s turns=%d queued=%v\n",
				res.TenantID, res.SessionID, res.ScopeDomain, res.TurnsIngested, res.QueuedAsync)
			return nil
		},
	}
	cmd.Flags().StringVar(&sessionID, "session", "", "会话 ID（留空时自动生成 UUID）")
	cmd.Flags().StringVar(&scope, "scope", "general", "记忆作用域（general|work|learning|personal_life|health|relationship）")
	cmd.Flags().StringVar(&channel, "channel", "cli", "来源通道标识（cli|hook|claude|codex|antigravity|chatgpt_export 等）")
	cmd.Flags().StringVar(&role, "role", "user", "单条内容角色（user|assistant|tool）")
	cmd.Flags().StringVar(&content, "content", "", "单条待写入内容（可与 --stdin 组合使用）")
	cmd.Flags().BoolVar(&useStdin, "stdin", false, "从标准输入读取 JSON 载荷、turns 数组或纯文本")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "仅本地清洗与预览条数，不写入数据库")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出结果")
	return cmd
}

package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var version = "0.1.0-dev"

func main() {
	rootCmd := &cobra.Command{
		Use:     "pavo",
		Short:   "VitaCore — PostgreSQL 18 驱动的跨模型个人 Agent 记忆与人格内核",
		Version: version,
	}

	rootCmd.AddCommand(
		newServeCmd(),
		newWorkerCmd(),
		newMCPStdioCmd(),
		newSyncCmd(),
		newRecallCmd(),
		newGraveyardCmd(),
		newDreamCmd(),
		newForgetCmd(),
	)

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newServeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "启动双轨统一网关（MCP 2026 Streamable HTTP + OpenAI/Anthropic 透明代理 + 管理 API）",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Println("pavo serve: 待 Phase 1 实现（请参考 docs/PHASE1_SPEC.md）")
			return nil
		},
	}
}

func newWorkerCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "worker",
		Short: "启动异步队列消费者（A-MAC 过滤 / 联合抽取 / 夜间三阶段做梦调度）",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Println("pavo worker: 待 Phase 1 实现（请参考 docs/PHASE1_SPEC.md）")
			return nil
		},
	}
}

func newMCPStdioCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "mcp-stdio",
		Short: "以 stdio 模式运行本地 MCP Server（适配 Claude Code / Cursor / Codex CLI）",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Println("pavo mcp-stdio: 待 Phase 1 实现")
			return nil
		},
	}
}

func newSyncCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sync",
		Short: "校验 persona-repo/ Git L0 Persona IR 并原子投影至 PostgreSQL",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Println("pavo sync: 待 Phase 1 实现")
			return nil
		},
	}
}

func newRecallCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "recall [query]",
		Short: "在终端测试四路混合召回与双通道预算打包诊断",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Printf("pavo recall %q: 待 Phase 1 实现\n", args[0])
			return nil
		},
	}
}

func newGraveyardCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "graveyard [query]",
		Short: "检索 L3 死胡同墓地，规避已知踩坑方案",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Println("pavo graveyard: 待 Phase 3 实现")
			return nil
		},
	}
}

func newDreamCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "dream",
		Short: "触发离线三阶段做梦巩固（默认 --dry-run 仅生成暂存 Diff）",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Printf("pavo dream (dry-run=%v): 待 Phase 3 实现\n", dryRun)
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", true, "仅生成暂存 Diff 与梦境日记，不修改主库")
	return cmd
}

func newForgetCmd() *cobra.Command {
	var sessionID string
	cmd := &cobra.Command{
		Use:   "forget",
		Short: "执行单条遗忘、会话级血缘清除（--session）或 RTBF 彻底擦除并铸造墓碑",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Printf("pavo forget (session=%q): 待 Phase 1/3 实现\n", sessionID)
			return nil
		},
	}
	cmd.Flags().StringVar(&sessionID, "session", "", "按会话 ID 执行原子血缘清除并写入 forgotten_sessions 墓碑")
	return cmd
}

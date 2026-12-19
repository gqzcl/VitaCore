package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/vitacore/vitacore/internal/app"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
)

func newFSCmd(loadCfg func() config.Config) *cobra.Command {
	fsCmd := &cobra.Command{
		Use:   "fs",
		Short: "只读虚拟 Markdown 文件系统（ls / read / grep 探索记忆、档案、心智模型与对话）",
	}

	var (
		lsMode   string
		lsScopes []string
		lsWork   bool
		lsLimit  int
		lsOffset int
		lsJSON   bool
	)
	lsCmd := &cobra.Command{
		Use:   "ls [path]",
		Short: "列出虚拟目录内容（默认 /）",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := "/"
			if len(args) == 1 {
				path = args[0]
			}
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			res, err := application.VFS.List(ctx, core.VFSListRequest{
				TenantID:      cfg.TenantID,
				Path:          path,
				AllowedScopes: lsScopes,
				ActiveMode:    core.PersonaMode(lsMode),
				HasWorkTools:  lsWork || cfg.ForceWorkMode,
				Limit:         lsLimit,
				Offset:        lsOffset,
			})
			if err != nil {
				return err
			}
			if lsJSON {
				return printJSON(res)
			}
			fmt.Printf("# %s (scopes: %s, total: %d)\n", res.Path, strings.Join(res.ActiveScopes, ", "), res.TotalCount)
			for _, e := range res.Entries {
				count := ""
				if e.ItemCount > 0 {
					count = fmt.Sprintf(" (%d)", e.ItemCount)
				}
				scope := ""
				if e.ScopeDomain != "" {
					scope = fmt.Sprintf(" [%s]", e.ScopeDomain)
				}
				fmt.Printf("  %-4s %s%s%s", e.Kind, e.Path, count, scope)
				if e.Summary != "" {
					fmt.Printf(" — %s", e.Summary)
				}
				fmt.Println()
			}
			if res.HasMore {
				fmt.Printf("  ... more entries (use --offset %d)\n", res.Offset+len(res.Entries))
			}
			return nil
		},
	}
	lsCmd.Flags().StringVar(&lsMode, "mode", "", "情境模态（如 casual_chat / work_engineering / incognito）")
	lsCmd.Flags().StringSliceVar(&lsScopes, "scopes", nil, "限定作用域（可重复或逗号分隔）")
	lsCmd.Flags().BoolVar(&lsWork, "work", false, "启用工作隔离（屏蔽 personal_life）")
	lsCmd.Flags().IntVar(&lsLimit, "limit", 50, "返回最大条数（上限 200）")
	lsCmd.Flags().IntVar(&lsOffset, "offset", 0, "分页偏移")
	lsCmd.Flags().BoolVar(&lsJSON, "json", false, "以 JSON 格式输出")

	var (
		readMode   string
		readScopes []string
		readWork   bool
		readStart  int
		readLimit  int
		readJSON   bool
	)
	readCmd := &cobra.Command{
		Use:   "read <path>",
		Short: "按行读取虚拟 Markdown 文档",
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
			res, err := application.VFS.Read(ctx, core.VFSReadRequest{
				TenantID:      cfg.TenantID,
				Path:          args[0],
				AllowedScopes: readScopes,
				ActiveMode:    core.PersonaMode(readMode),
				HasWorkTools:  readWork || cfg.ForceWorkMode,
				StartLine:     readStart,
				Limit:         readLimit,
			})
			if err != nil {
				return err
			}
			if readJSON {
				return printJSON(res)
			}
			fmt.Printf("# %s (lines %d-%d / %d)\n\n", res.Path, res.StartLine, res.EndLine, res.TotalLines)
			if res.Content != "" {
				for i, line := range strings.Split(res.Content, "\n") {
					fmt.Printf("%4d | %s\n", res.StartLine+i, line)
				}
			}
			if res.HasMore {
				fmt.Printf("\n... more lines (use --start-line %d)\n", res.EndLine+1)
			}
			if res.Truncated {
				fmt.Println("\n... transcript truncated at server limit")
			}
			return nil
		},
	}
	readCmd.Flags().IntVar(&readStart, "start-line", 1, "起始行号（从 1 开始）")
	readCmd.Flags().IntVar(&readLimit, "limit", 120, "最大读取行数（上限 400）")
	readCmd.Flags().StringVar(&readMode, "mode", "", "情境模态")
	readCmd.Flags().StringSliceVar(&readScopes, "scopes", nil, "限定作用域")
	readCmd.Flags().BoolVar(&readWork, "work", false, "启用工作隔离（屏蔽 personal_life）")
	readCmd.Flags().BoolVar(&readJSON, "json", false, "以 JSON 格式输出")

	var (
		grepPath   string
		grepRegex  bool
		grepMode   string
		grepScopes []string
		grepWork   bool
		grepLimit  int
		grepOffset int
		grepJSON   bool
	)
	grepCmd := &cobra.Command{
		Use:   "grep <pattern>",
		Short: "在虚拟文件系统中执行字面或正则检索",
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
			res, err := application.VFS.Grep(ctx, core.VFSGrepRequest{
				TenantID:      cfg.TenantID,
				Path:          grepPath,
				Pattern:       args[0],
				Regex:         grepRegex,
				AllowedScopes: grepScopes,
				ActiveMode:    core.PersonaMode(grepMode),
				HasWorkTools:  grepWork || cfg.ForceWorkMode,
				Limit:         grepLimit,
				Offset:        grepOffset,
			})
			if err != nil {
				return err
			}
			if grepJSON {
				return printJSON(res)
			}
			fmt.Printf("# grep %q in %s (total: %d)\n", res.Pattern, res.Path, res.TotalMatches)
			for _, m := range res.Matches {
				fmt.Printf("  - %s [%s · %s] L%d — %s\n", m.Path, m.Kind, m.ScopeDomain, m.LineHint, m.Snippet)
			}
			if res.HasMore {
				fmt.Printf("  ... more matches (use --offset %d)\n", res.Offset+len(res.Matches))
			}
			if res.Truncated {
				fmt.Println("  ... scan capped in one or more layers")
			}
			return nil
		},
	}
	grepCmd.Flags().StringVar(&grepPath, "path", "/", "限定搜索路径前缀")
	grepCmd.Flags().BoolVar(&grepRegex, "regex", false, "启用 RE2 正则模式（忽略大小写）")
	grepCmd.Flags().StringVar(&grepMode, "mode", "", "情境模态")
	grepCmd.Flags().StringSliceVar(&grepScopes, "scopes", nil, "限定作用域")
	grepCmd.Flags().BoolVar(&grepWork, "work", false, "启用工作隔离（屏蔽 personal_life）")
	grepCmd.Flags().IntVar(&grepLimit, "limit", 30, "返回最大命中数（上限 100）")
	grepCmd.Flags().IntVar(&grepOffset, "offset", 0, "分页偏移")
	grepCmd.Flags().BoolVar(&grepJSON, "json", false, "以 JSON 格式输出")

	fsCmd.AddCommand(lsCmd, readCmd, grepCmd)
	return fsCmd
}

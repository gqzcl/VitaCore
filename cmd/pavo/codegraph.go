package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
	"github.com/vitacore/vitacore/internal/codegraph"
	"github.com/vitacore/vitacore/internal/config"
)

func newCodeGraphCmd(load func() config.Config) *cobra.Command {
	var dir, repo, bin, scip string
	var rebuild, withContext, publishSource bool
	var q codegraph.Query
	root := &cobra.Command{Use: "codegraph", Short: "构建或按版本查询本地 SQLite 代码图谱"}
	f := root.PersistentFlags()
	f.StringVar(&dir, "dir", "", "索引目录（默认 PAVO_CODEGRAPH_DIR 或用户缓存目录）")
	f.StringVar(&q.Project, "project", "", "项目 ID")
	f.StringVar(&q.Ref, "ref", codegraph.DefaultRef, "完整分支引用")
	store := func() (codegraph.SQLite, error) {
		cfg := load()
		if dir == "" {
			dir = cfg.CodeGraphDir
		}
		if dir == "" {
			base, err := os.UserCacheDir()
			if err != nil {
				return codegraph.SQLite{}, err
			}
			dir = filepath.Join(base, "vitacore", "graphs")
		}
		abs, err := filepath.Abs(dir)
		return codegraph.SQLite{Dir: abs, Tenant: cfg.TenantID}, err
	}
	index := &cobra.Command{Use: "index", Short: "从已提交的 Git 版本构建或更新索引", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		db, err := store()
		if err != nil {
			return err
		}
		ctx, stop := signalContext()
		defer stop()
		ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		result, err := db.Index(ctx, repo, q.Project, q.Ref, codegraph.BuildOptions{PublishSource: publishSource, SpannerCG: bin, SCIPGo: scip, Rebuild: rebuild, WithContext: withContext})
		if err != nil {
			return err
		}
		return printJSON(result)
	}}
	index.Flags().StringVar(&repo, "repo", ".", "Git 仓库目录")
	index.Flags().StringVar(&bin, "spannercg", "spannercg", "SpannerCG "+codegraph.Version+" 可执行文件")
	index.Flags().StringVar(&scip, "scip-go", "", "可选 scip-go 可执行文件，离线解析 Go 跨包调用")
	index.Flags().BoolVar(&withContext, "with-context", false, "缓存受限的 Go 定义与源码片段（仅限有源码访问权的工作环境）")
	index.Flags().BoolVar(&publishSource, "publish-source", false, "另存 Git 已跟踪文件的只读快照，按源码权限保护目录")
	index.Flags().BoolVar(&rebuild, "rebuild", false, "跳过缓存并完整重建")
	query := &cobra.Command{Use: "query status|resolve|search|explore|callers|callees|impact [symbol]", Short: "按符号查询已发布索引", Args: cobra.RangeArgs(1, 2), RunE: func(cmd *cobra.Command, args []string) error {
		db, err := store()
		if err != nil {
			return err
		}
		q.Op = args[0]
		if len(args) > 1 {
			q.Symbol = args[1]
		}
		result, err := db.Query(cmd.Context(), q)
		if err != nil {
			return err
		}
		return printJSON(result)
	}}
	query.Flags().IntVar(&q.Line, "line", 0, "resolve 源码行号")
	query.Flags().StringVar(&q.File, "file", "", "限定符号定义所在的仓库相对路径")
	query.Flags().StringVar(&q.Commit, "commit", "", "预期的完整 Git SHA")
	query.Flags().BoolVar(&q.NoContext, "no-context", false, "只返回图谱，不附加源码")
	query.Flags().IntVar(&q.Limit, "limit", 0, "最多返回 1–50 项，调用查询默认 50，其他默认 12")
	query.Flags().IntVar(&q.Depth, "depth", 0, "callers/callees 调用层数 1–3，默认 1")
	query.Flags().IntVar(&q.Offset, "offset", 0, "从 next_offset 继续，须指定同一 --commit")
	query.Flags().StringArrayVar(&q.Dirs, "scope-dir", nil, "只查指定仓库相对目录，可重复，最多 8 个")
	query.Flags().BoolVar(&q.GoDirect, "go-direct", false, "只查与 Go 调用表达式对应的 SCIP 调用边")
	query.Flags().BoolVar(&q.ExcludeTests, "exclude-tests", false, "按路径跳过测试文件和经过测试文件的调用")
	query.Flags().IntVar(&q.BudgetBytes, "budget-bytes", 0, "匹配与定义的紧凑 JSON 字节预算 512–65536，默认 16384")
	root.AddCommand(index, query)
	return root
}

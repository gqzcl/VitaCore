package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/vitacore/vitacore/internal/app"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
)

func newKBCmd(loadCfg func() config.Config) *cobra.Command {
	kbCmd := &cobra.Command{
		Use:   "kb",
		Short: "个人与 Agent 共用分类知识档案库（检索 / 写入 / 更新 / 版本对比与回滚 / 关联）",
	}

	var catJSON bool
	categoriesCmd := &cobra.Command{
		Use:   "categories",
		Short: "列出知识库分类与高频标签",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			res, err := application.KB.ListTaxonomy(ctx, cfg.TenantID, 30, cfg.ForceWorkMode)
			if err != nil {
				return err
			}
			if catJSON {
				return printJSON(res)
			}
			fmt.Printf("Categories (%d):\n", len(res.Categories))
			for _, c := range res.Categories {
				fmt.Printf("  - [%s] %s (%s): %d records (next_seq=%d, write_policy=%s)\n",
					c.CodePrefix, c.Name, c.Slug, c.RecordCount, c.NextSeq, c.AgentWritePolicy)
				for _, field := range c.FieldSchema {
					fmt.Printf("      %s (%s, %s, required=%t)\n", field.Key, field.Label, field.Type, field.Required)
				}
			}
			return nil
		},
	}
	categoriesCmd.Flags().BoolVar(&catJSON, "json", false, "以 JSON 格式输出")

	var (
		searchMode, searchCategory, searchStatus, searchScope, searchSort string
		searchDeleted                                                     string
		searchTags, searchAttrs                                           []string
		searchLimit, searchOffset                                         int
		searchJSON, searchIncludeBody                                     bool
	)
	searchCmd := &cobra.Command{
		Use:   "search [query]",
		Short: "多模式检索知识档案（混合/词法/语义/编号直达）",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var metadataFilters map[string]string
			if len(searchAttrs) > 0 {
				metadataFilters = make(map[string]string, len(searchAttrs))
				for _, attr := range searchAttrs {
					key, value, ok := strings.Cut(attr, "=")
					if key = strings.TrimSpace(key); !ok || key == "" {
						return fmt.Errorf("invalid --attr %q, expected key=value", attr)
					}
					metadataFilters[key] = value
				}
			}
			cfg := loadCfg()
			query := ""
			if len(args) == 1 {
				query = args[0]
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			res, err := application.KB.Search(ctx, core.KBSearchRequest{
				TenantID:        cfg.TenantID,
				Query:           query,
				SearchMode:      searchMode,
				CategorySlug:    searchCategory,
				Tags:            searchTags,
				Status:          searchStatus,
				ScopeDomain:     searchScope,
				MetadataFilters: metadataFilters,
				DeletedMode:     searchDeleted,
				IncludeBody:     searchIncludeBody,
				SortBy:          searchSort,
				Limit:           searchLimit,
				Offset:          searchOffset,
			})
			if err != nil {
				return err
			}
			if searchJSON {
				return printJSON(res)
			}
			fmt.Printf("KB Search (mode=%s total=%d latency=%dms degraded=%v):\n",
				res.SearchModeUsed, res.TotalCount, res.LatencyMS, res.DegradedSemantic)
			for _, hit := range res.Items {
				fmt.Printf("  - [%s] (%s/%s v%d) %s [score=%.4f src=%s]\n",
					hit.Record.RecordCode, hit.Record.CategorySlug, hit.Record.Status, hit.Record.CurrentVersion,
					hit.Record.Title, hit.Score, hit.MatchSource)
				if searchIncludeBody && hit.Record.BodyMarkdown != "" {
					fmt.Printf("\n%s\n\n", hit.Record.BodyMarkdown)
				}
			}
			return nil
		},
	}
	searchCmd.Flags().StringVar(&searchMode, "mode", "hybrid", "检索模式（hybrid|lexical|semantic|exact_code）")
	searchCmd.Flags().StringVar(&searchCategory, "category", "", "按分类 slug 过滤")
	searchCmd.Flags().StringSliceVar(&searchTags, "tag", nil, "按标签过滤（可多次指定）")
	searchCmd.Flags().StringVar(&searchStatus, "status", "", "按状态过滤（draft|active|archived|deprecated）")
	searchCmd.Flags().StringVar(&searchScope, "scope", "", "按作用域过滤")
	searchCmd.Flags().StringArrayVar(&searchAttrs, "attr", nil, "按元数据过滤（key=value，可多次指定）")
	searchCmd.Flags().BoolVar(&searchIncludeBody, "include-body", false, "同时输出 Markdown 正文")
	searchCmd.Flags().StringVar(&searchDeleted, "deleted", core.KBDeletedModeActive, "回收站筛选（active|only_deleted|all）")
	searchCmd.Flags().StringVar(&searchSort, "sort", "", "排序（relevance|updated_desc|created_desc|code_asc）")
	searchCmd.Flags().IntVar(&searchLimit, "limit", 20, "分页条数")
	searchCmd.Flags().IntVar(&searchOffset, "offset", 0, "分页偏移")
	searchCmd.Flags().BoolVar(&searchJSON, "json", false, "以 JSON 格式输出")

	var getVersions, getJSON bool
	getCmd := &cobra.Command{
		Use:   "get <code-or-id>",
		Short: "按档案编号或 UUID 读取完整档案卡片及关联",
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
			res, err := application.KB.GetRecord(ctx, core.KBGetRecordRequest{
				TenantID: cfg.TenantID, Ref: args[0], IncludeLinks: true, IncludeVersions: getVersions,
			})
			if err != nil {
				return err
			}
			if getJSON {
				return printJSON(res)
			}
			fmt.Printf("[%s] %s (category=%s status=%s v%d)\nTags: %s\n\n%s\n",
				res.Record.RecordCode, res.Record.Title, res.Record.CategorySlug, res.Record.Status,
				res.Record.CurrentVersion, strings.Join(res.Record.Tags, ", "), res.Record.BodyMarkdown)
			return nil
		},
	}
	getCmd.Flags().BoolVar(&getVersions, "versions", false, "同时输出历史版本摘要")
	getCmd.Flags().BoolVar(&getJSON, "json", false, "以 JSON 格式输出")

	var (
		createCode, createCat, createTitle, createSummary, createBody, createStatus, createScope, createNote string
		createTags, createRelated                                                                            []string
		createStdin, createJSON                                                                              bool
	)
	createCmd := &cobra.Command{
		Use:   "create",
		Short: "写入一条新知识档案（自动生成编号与 v1 快照）",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			if createStdin {
				raw, err := io.ReadAll(os.Stdin)
				if err != nil {
					return err
				}
				createBody = string(raw)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			res, err := application.KB.CreateRecord(ctx, core.KBCreateRecordInput{
				TenantID:     cfg.TenantID,
				RecordCode:   createCode,
				CategorySlug: createCat,
				Title:        createTitle,
				Summary:      createSummary,
				BodyMarkdown: createBody,
				Tags:         createTags,
				Status:       createStatus,
				ScopeDomain:  createScope,
				RelatedCodes: createRelated,
				ChangeNote:   createNote,
				EditorActor:  "cli",
				TrustTier:    core.TrustUserExplicit,
			})
			if err != nil {
				return err
			}
			if createJSON {
				return printJSON(res)
			}
			if res.PendingReview {
				fmt.Printf("Staged proposal %s for review.\n", res.StagedProposalID)
				return nil
			}
			fmt.Printf("Created %s (v%d, embedded=%v, redacted=%d)\n",
				res.Record.RecordCode, res.Record.CurrentVersion, res.Embedded, res.RedactedSecrets)
			return nil
		},
	}
	createCmd.Flags().StringVar(&createCode, "code", "", "自定义档案编号（留空按分类自动递增生成）")
	createCmd.Flags().StringVar(&createCat, "category", "notes", "分类 slug")
	createCmd.Flags().StringVar(&createTitle, "title", "", "档案标题")
	createCmd.Flags().StringVar(&createSummary, "summary", "", "一句话摘要")
	createCmd.Flags().StringVar(&createBody, "body", "", "Markdown 正文")
	createCmd.Flags().BoolVar(&createStdin, "stdin", false, "从标准输入读取 Markdown 正文")
	createCmd.Flags().StringSliceVar(&createTags, "tag", nil, "标签列表")
	createCmd.Flags().StringVar(&createStatus, "status", "active", "状态（draft|active|archived|deprecated）")
	createCmd.Flags().StringVar(&createScope, "scope", "knowledge", "作用域")
	createCmd.Flags().StringSliceVar(&createRelated, "related", nil, "关联档案编号列表")
	createCmd.Flags().StringVar(&createNote, "note", "CLI 创建", "变更备注")
	createCmd.Flags().BoolVar(&createJSON, "json", false, "以 JSON 格式输出")

	var (
		updCat, updTitle, updSummary, updBody, updStatus, updScope, updNote, updMeta string
		updTags                                                                      []string
		updExpectedVer                                                               int32
		updJSON                                                                      bool
	)
	updateCmd := &cobra.Command{
		Use:   "update <code-or-id>",
		Short: "更新已有知识档案并生成新版本快照",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg()
			in := core.KBUpdateRecordInput{
				TenantID:    cfg.TenantID,
				RecordCode:  args[0],
				ChangeNote:  updNote,
				EditorActor: "cli",
				TrustTier:   core.TrustUserExplicit,
			}
			if cmd.Flags().Changed("category") {
				in.CategorySlug = &updCat
			}
			if cmd.Flags().Changed("title") {
				in.Title = &updTitle
			}
			if cmd.Flags().Changed("summary") {
				in.Summary = &updSummary
			}
			if cmd.Flags().Changed("body") {
				in.BodyMarkdown = &updBody
			}
			if cmd.Flags().Changed("tag") {
				in.Tags = &updTags
			}
			if cmd.Flags().Changed("status") {
				in.Status = &updStatus
			}
			if cmd.Flags().Changed("scope") {
				in.ScopeDomain = &updScope
			}
			if cmd.Flags().Changed("metadata") {
				raw := json.RawMessage(updMeta)
				in.Metadata = &raw
			}
			if cmd.Flags().Changed("expected-version") {
				in.ExpectedVersion = &updExpectedVer
			}
			in.TrustTier = core.TrustUserExplicit

			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			res, err := application.KB.UpdateRecord(ctx, in)
			if err != nil {
				return err
			}
			if updJSON {
				return printJSON(res)
			}
			if res.PendingReview {
				fmt.Printf("Staged proposal %s for review.\n", res.StagedProposalID)
				return nil
			}
			fmt.Printf("Updated %s -> v%d (embedded=%v, redacted=%d)\n",
				res.Record.RecordCode, res.Record.CurrentVersion, res.Embedded, res.RedactedSecrets)
			return nil
		},
	}
	updateCmd.Flags().StringVar(&updCat, "category", "", "新分类 slug")
	updateCmd.Flags().StringVar(&updTitle, "title", "", "新标题")
	updateCmd.Flags().StringVar(&updSummary, "summary", "", "新摘要")
	updateCmd.Flags().StringVar(&updBody, "body", "", "新 Markdown 正文")
	updateCmd.Flags().StringSliceVar(&updTags, "tag", nil, "新标签列表（覆盖）")
	updateCmd.Flags().StringVar(&updStatus, "status", "", "新状态")
	updateCmd.Flags().StringVar(&updScope, "scope", "", "新作用域")
	updateCmd.Flags().StringVar(&updMeta, "metadata", "", "新 JSON 元数据")
	updateCmd.Flags().StringVar(&updNote, "note", "CLI 更新", "变更备注")
	updateCmd.Flags().Int32Var(&updExpectedVer, "expected-version", 0, "乐观锁期望版本号")
	updateCmd.Flags().BoolVar(&updJSON, "json", false, "以 JSON 格式输出")

	var (
		histFrom, histTo int32
		histJSON         bool
	)
	historyCmd := &cobra.Command{
		Use:   "history <code-or-id>",
		Short: "查看版本历史并计算 Unified Diff",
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
			res, err := application.KB.RecordHistory(ctx, core.KBRecordHistoryRequest{
				TenantID:           cfg.TenantID,
				RecordCode:         args[0],
				CompareFromVersion: histFrom,
				CompareToVersion:   histTo,
			})
			if err != nil {
				return err
			}
			if histJSON {
				return printJSON(res)
			}
			fmt.Printf("%s history (current v%d, versions=%d):\n", res.RecordCode, res.CurrentVersion, len(res.Versions))
			for _, v := range res.Versions {
				fmt.Printf("  - v%d [%s] by=%s note=%q\n", v.VersionNo, v.CreatedAt.Format(time.RFC3339), v.EditorActor, v.ChangeNote)
			}
			if res.UnifiedDiff != "" {
				fmt.Printf("\n%s\n", res.UnifiedDiff)
			}
			return nil
		},
	}
	historyCmd.Flags().Int32Var(&histFrom, "from", 0, "起始对比版本号")
	historyCmd.Flags().Int32Var(&histTo, "to", 0, "目标对比版本号")
	historyCmd.Flags().BoolVar(&histJSON, "json", false, "以 JSON 格式输出")

	var (
		rbReason string
		rbJSON   bool
	)
	rollbackCmd := &cobra.Command{
		Use:   "rollback <code-or-id> <target-version>",
		Short: "无损回滚知识档案至指定历史版本（生成版本 N+1）",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ver, err := strconv.ParseInt(args[1], 10, 32)
			if err != nil || ver < 1 {
				return fmt.Errorf("invalid target-version %q", args[1])
			}
			cfg := loadCfg()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			application, err := app.New(ctx, cfg, app.Options{})
			if err != nil {
				return err
			}
			defer application.Close()
			res, err := application.KB.RollbackRecord(ctx, core.KBRollbackInput{
				TenantID:      cfg.TenantID,
				RecordCode:    args[0],
				TargetVersion: int32(ver),
				Reason:        rbReason,
				EditorActor:   "cli",
				TrustTier:     core.TrustUserExplicit,
			})
			if err != nil {
				return err
			}
			if rbJSON {
				return printJSON(res)
			}
			fmt.Printf("Rolled back %s to v%d -> current v%d\n", res.Record.RecordCode, ver, res.Record.CurrentVersion)
			return nil
		},
	}
	rollbackCmd.Flags().StringVar(&rbReason, "reason", "", "回滚原因")
	rollbackCmd.Flags().BoolVar(&rbJSON, "json", false, "以 JSON 格式输出")

	var (
		linkAction, linkRel, linkNote string
		linkJSON                      bool
	)
	linkCmd := &cobra.Command{
		Use:   "link <src-code> <dst-code>",
		Short: "添加或移除两条知识档案之间的关联",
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
			res, err := application.KB.ManageLink(ctx, core.KBLinkInput{
				TenantID:     cfg.TenantID,
				Action:       linkAction,
				SrcCode:      args[0],
				DstCode:      args[1],
				RelationType: linkRel,
				Note:         linkNote,
				TrustTier:    core.TrustUserExplicit,
			})
			if err != nil {
				return err
			}
			if linkJSON {
				return printJSON(res)
			}
			fmt.Printf("Link %s: %s -> %s (%s, affected=%d)\n", res.Action, res.SrcCode, res.DstCode, res.RelationType, res.Affected)
			return nil
		},
	}
	linkCmd.Flags().StringVar(&linkAction, "action", "add", "操作（add|remove）")
	linkCmd.Flags().StringVar(&linkRel, "relation", "related", "关系类型（related|references|depends_on|supersedes|part_of）")
	linkCmd.Flags().StringVar(&linkNote, "note", "", "关联备注")
	linkCmd.Flags().BoolVar(&linkJSON, "json", false, "以 JSON 格式输出")

	kbCmd.AddCommand(categoriesCmd, searchCmd, getCmd, createCmd, updateCmd, historyCmd, rollbackCmd, linkCmd)
	addKBV2Commands(kbCmd, loadCfg)
	return kbCmd
}

func addKBV2Commands(kbCmd *cobra.Command, loadCfg func() config.Config) {
	// Share app wiring and JSON output across commands that return KB results.
	run := func(f func(*cobra.Command, []string, string, core.KnowledgeBaseService) (any, error)) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, args []string) error {
			return withKB(cmd.Context(), loadCfg(), func(tenant string, kb core.KnowledgeBaseService) error {
				result, err := f(cmd, args, tenant, kb)
				if err != nil {
					return err
				}
				return writeKBJSON(cmd.OutOrStdout(), result)
			})
		}
	}

	var category core.KBCategoryUpsertInput
	var fieldSchema string
	upsertCategory := &cobra.Command{
		Use:   "upsert-category <slug>",
		Short: "创建或更新分类、元数据字段模板和 Agent 写入策略",
		Args:  cobra.ExactArgs(1),
		PreRunE: func(cmd *cobra.Command, _ []string) error {
			category.FieldSchema = nil
			if cmd.Flags().Changed("field-schema") {
				if err := json.Unmarshal([]byte(fieldSchema), &category.FieldSchema); err != nil {
					return fmt.Errorf("invalid --field-schema JSON: %w", err)
				}
				if category.FieldSchema == nil {
					return fmt.Errorf("--field-schema must be a JSON array")
				}
			}
			return nil
		},
		RunE: run(func(cmd *cobra.Command, args []string, tenant string, kb core.KnowledgeBaseService) (any, error) {
			in := category
			in.TenantID, in.Slug = tenant, args[0]
			in.TrustTier = core.TrustUserExplicit
			return kb.UpsertCategory(cmd.Context(), in)
		}),
	}
	upsertCategory.Flags().StringVar(&category.Name, "name", "", "分类名称")
	upsertCategory.Flags().StringVar(&category.CodePrefix, "prefix", "", "档案编号前缀")
	upsertCategory.Flags().StringVar(&category.CodePrefix, "code-prefix", "", "档案编号前缀")
	_ = upsertCategory.Flags().MarkHidden("code-prefix")
	upsertCategory.Flags().StringVar(&category.Description, "description", "", "分类说明")
	upsertCategory.Flags().StringVar(&fieldSchema, "field-schema", "", "元数据字段模板（JSON 数组）")
	upsertCategory.Flags().StringVar(&category.AgentWritePolicy, "write-policy", "", "Agent 写入策略（direct|pending_review）")

	var appendKind, appendText string
	appendCmd := &cobra.Command{
		Use:   "append <code-or-id>",
		Short: "向档案追加一条时间线记录",
		Args:  cobra.ExactArgs(1),
		RunE: run(func(cmd *cobra.Command, args []string, tenant string, kb core.KnowledgeBaseService) (any, error) {
			id, code := kbRecordIDOrCode(args[0])
			return kb.AppendEntry(cmd.Context(), core.KBAppendEntryInput{
				TenantID: tenant, RecordID: id, RecordCode: code, EntryKind: appendKind, EntryText: appendText,
				AuthorActor: "cli", TrustTier: core.TrustUserExplicit,
			})
		}),
	}
	appendCmd.Flags().StringVar(&appendKind, "kind", core.KBEntryLog, "条目类型（log|note|milestone|incident）")
	appendCmd.Flags().StringVar(&appendText, "text", "", "条目正文")
	_ = appendCmd.MarkFlagRequired("text")

	var hardDelete bool
	deleteCmd := &cobra.Command{
		Use:   "delete <code-or-id>",
		Short: "将档案移入回收站",
		Args:  cobra.ExactArgs(1),
		RunE: run(func(cmd *cobra.Command, args []string, tenant string, kb core.KnowledgeBaseService) (any, error) {
			id, code := kbRecordIDOrCode(args[0])
			return kb.DeleteRecord(cmd.Context(), core.KBDeleteRecordInput{
				TenantID: tenant, RecordID: id, RecordCode: code, HardDelete: hardDelete, TrustTier: core.TrustUserExplicit,
			})
		}),
	}
	deleteCmd.Flags().BoolVar(&hardDelete, "hard", false, "永久删除档案")

	restoreCmd := &cobra.Command{
		Use:   "restore <code-or-id>",
		Short: "从回收站恢复档案",
		Args:  cobra.ExactArgs(1),
		RunE: run(func(cmd *cobra.Command, args []string, tenant string, kb core.KnowledgeBaseService) (any, error) {
			id, code := kbRecordIDOrCode(args[0])
			return kb.RestoreRecord(cmd.Context(), core.KBRestoreRecordInput{TenantID: tenant, RecordID: id, RecordCode: code, TrustTier: core.TrustUserExplicit})
		}),
	}

	var proposalStatus string
	listProposals := run(func(cmd *cobra.Command, _ []string, tenant string, kb core.KnowledgeBaseService) (any, error) {
		return kb.ListProposals(cmd.Context(), core.KBListProposalsRequest{TenantID: tenant, Status: proposalStatus})
	})
	proposalsCmd := &cobra.Command{
		Use: "proposals", Short: "列出或审阅档案写入提案", Args: cobra.NoArgs, RunE: listProposals,
	}
	proposalsCmd.PersistentFlags().StringVar(&proposalStatus, "status", "", "提案状态（pending|approved|rejected）")
	proposalsCmd.AddCommand(&cobra.Command{
		Use: "list", Short: "列出档案写入提案", Args: cobra.NoArgs, RunE: listProposals,
	})
	for _, action := range []string{"approve", "reject"} {
		var note string
		review := &cobra.Command{
			Use: action + " <id>", Short: "审阅档案写入提案", Args: cobra.ExactArgs(1),
			RunE: run(func(cmd *cobra.Command, args []string, tenant string, kb core.KnowledgeBaseService) (any, error) {
				return kb.ReviewProposal(cmd.Context(), core.KBReviewProposalInput{
					TenantID: tenant, ProposalID: args[0], Action: action, ReviewNote: note, TrustTier: core.TrustUserExplicit,
				})
			}),
		}
		review.Flags().StringVar(&note, "note", "", "审阅备注")
		proposalsCmd.AddCommand(review)
	}

	var target string
	var renumber bool
	deleteCategory := &cobra.Command{
		Use:   "delete-category <slug>",
		Short: "删除分类，可选迁移分类下的档案",
		Args:  cobra.ExactArgs(1),
		RunE: run(func(cmd *cobra.Command, args []string, tenant string, kb core.KnowledgeBaseService) (any, error) {
			return kb.DeleteCategory(cmd.Context(), core.KBDeleteCategoryInput{
				TenantID: tenant, Slug: args[0], TargetSlug: target, Renumber: renumber, TrustTier: core.TrustUserExplicit,
			})
		}),
	}
	deleteCategory.Flags().StringVar(&target, "target", "", "接收档案的目标分类 slug")
	deleteCategory.Flags().BoolVar(&renumber, "renumber", false, "按目标分类前缀重新编号")

	var graph core.KBGraphRequest
	graphCmd := &cobra.Command{
		Use:   "graph",
		Short: "查看档案关联图谱",
		Args:  cobra.NoArgs,
		RunE: run(func(cmd *cobra.Command, _ []string, tenant string, kb core.KnowledgeBaseService) (any, error) {
			req := graph
			req.TenantID = tenant
			return kb.GetLinkGraph(cmd.Context(), req)
		}),
	}
	graphCmd.Flags().StringVar(&graph.CenterCode, "center", "", "中心档案编号")
	graphCmd.Flags().StringVar(&graph.CategorySlug, "category", "", "分类 slug")
	graphCmd.Flags().IntVar(&graph.MaxNodes, "max-nodes", 0, "节点数量上限")

	kbCmd.AddCommand(upsertCategory, appendCmd, deleteCmd, restoreCmd, proposalsCmd, deleteCategory, graphCmd, newKBExportCmd(loadCfg), newKBImportCmd(loadCfg))
}

func withKB(ctx context.Context, cfg config.Config, f func(string, core.KnowledgeBaseService) error) error {
	application, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		return err
	}
	defer application.Close()
	return f(application.Cfg.TenantID, application.KB)
}

func kbRecordIDOrCode(ref string) (id, code string) {
	ref = strings.TrimSpace(ref)
	if parsed, err := uuid.Parse(ref); err == nil {
		return parsed.String(), ""
	}
	return "", ref
}

func writeKBJSON(w io.Writer, result any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}

func newKBExportCmd(loadCfg func() config.Config) *cobra.Command {
	var request core.KBExportRequest
	var out string
	cmd := &cobra.Command{
		Use:   "export",
		Short: "导出知识档案为 JSON 包或 Markdown 文档",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if request.Format != "json" && request.Format != "markdown" {
				return fmt.Errorf("invalid --format %q, expected json or markdown", request.Format)
			}
			return withKB(cmd.Context(), loadCfg(), func(tenant string, kb core.KnowledgeBaseService) error {
				req := request
				req.TenantID = tenant
				bundle, err := kb.ExportBundle(cmd.Context(), req)
				if err != nil {
					return err
				}
				return writeKBExport(cmd.OutOrStdout(), out, req.Format, bundle)
			})
		},
	}
	cmd.Flags().StringVar(&request.Format, "format", "json", "导出格式（json|markdown）")
	cmd.Flags().StringVar(&out, "out", "", "输出路径（JSON 文件、Markdown 文件或目录，留空则输出至标准输出）")
	cmd.Flags().StringVar(&request.CategorySlug, "category", "", "按分类 slug 筛选")
	cmd.Flags().StringVar(&request.Status, "status", "", "按档案状态筛选")
	cmd.Flags().BoolVar(&request.IncludeDeleted, "include-deleted", false, "包含回收站中的档案")
	return cmd
}

func writeKBExport(stdout io.Writer, out, format string, bundle core.KBExportBundle) error {
	if format == "json" {
		if out == "" || out == "-" {
			return writeKBJSON(stdout, bundle)
		}
		data, err := json.MarshalIndent(bundle, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(out, append(data, '\n'), 0o600)
	}
	if out == "" || out == "-" {
		return writeKBMarkdownBundle(stdout, bundle.Records)
	}
	if isKBMarkdown(out) {
		var document strings.Builder
		if err := writeKBMarkdownBundle(&document, bundle.Records); err != nil {
			return err
		}
		return os.WriteFile(out, []byte(document.String()), 0o600)
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	dir, err := os.OpenRoot(out)
	if err != nil {
		return err
	}
	defer dir.Close()
	for _, record := range bundle.Records {
		code := record.Record.RecordCode
		name := code + ".md"
		if code == "" || !filepath.IsLocal(name) || strings.ContainsAny(code, "/\\") {
			return fmt.Errorf("invalid archive code for Markdown filename %q", code)
		}
		if err := dir.WriteFile(name, []byte(record.MarkdownFile), 0o600); err != nil {
			return err
		}
	}
	return nil
}

const kbMarkdownBundlePrefix = "<!-- vitacore-kb-markdown-bundle: "

func writeKBMarkdownBundle(w io.Writer, records []core.KBExportRecord) error {
	if len(records) == 0 {
		return nil
	}
	documents := make([]string, 0, len(records))
	for _, record := range records {
		documents = append(documents, strings.TrimSpace(record.MarkdownFile))
	}
	if len(documents) == 1 {
		_, err := fmt.Fprintln(w, documents[0])
		return err
	}
	for i := 0; ; i++ {
		marker := "vc-" + strconv.Itoa(i)
		separator := "<!-- " + marker + " -->"
		if slices.ContainsFunc(documents, func(document string) bool { return strings.Contains(document, separator) }) {
			continue
		}
		_, err := fmt.Fprintf(w, "%s%s -->\n\n%s\n", kbMarkdownBundlePrefix, marker, strings.Join(documents, "\n\n"+separator+"\n\n"))
		return err
	}
}

func newKBImportCmd(loadCfg func() config.Config) *cobra.Command {
	var onConflict string
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "import <file-or-dir>",
		Short: "导入 JSON 档案包、Markdown 文件或目录",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch onConflict {
			case "skip", "update", "new_code":
			default:
				return fmt.Errorf("invalid --on-conflict %q, expected skip, update, or new_code", onConflict)
			}
			req, err := readKBImport(args[0])
			if err != nil {
				return err
			}
			if len(req.Items) == 0 && len(req.Categories) == 0 {
				return fmt.Errorf("no archive records or categories found in %q", args[0])
			}
			req.OnConflict, req.DryRun = onConflict, dryRun
			req.Actor, req.TrustTier = "cli", core.TrustUserExplicit
			return withKB(cmd.Context(), loadCfg(), func(tenant string, kb core.KnowledgeBaseService) error {
				req.TenantID = tenant
				result, err := kb.ImportBundle(cmd.Context(), req)
				if err != nil {
					return err
				}
				return writeKBJSON(cmd.OutOrStdout(), result)
			})
		},
	}
	cmd.Flags().StringVar(&onConflict, "on-conflict", "skip", "编号冲突处理方式（skip|update|new_code）")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "预览导入结果")
	return cmd
}

func readKBImport(path string) (core.KBImportRequest, error) {
	info, err := os.Stat(path)
	if err != nil {
		return core.KBImportRequest{}, err
	}
	if info.IsDir() {
		var req core.KBImportRequest
		path, err := filepath.EvalSymlinks(path)
		if err != nil {
			return core.KBImportRequest{}, err
		}
		err = filepath.WalkDir(path, func(file string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.Type().IsRegular() || !isKBMarkdown(file) {
				return nil
			}
			items, err := readKBMarkdown(file)
			if err != nil {
				return err
			}
			req.Items = append(req.Items, items...)
			return nil
		})
		if err != nil {
			return core.KBImportRequest{}, err
		}
		if len(req.Items) == 0 {
			return core.KBImportRequest{}, fmt.Errorf("no Markdown files found in %q", path)
		}
		return req, nil
	}
	if !info.Mode().IsRegular() {
		return core.KBImportRequest{}, fmt.Errorf("expected a regular file or directory at %q", path)
	}
	if isKBMarkdown(path) {
		items, err := readKBMarkdown(path)
		return core.KBImportRequest{Items: items}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return core.KBImportRequest{}, err
	}
	req, err := decodeKBImport(data)
	if err != nil {
		return core.KBImportRequest{}, fmt.Errorf("read %q: %w", path, err)
	}
	return req, nil
}

func isKBMarkdown(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".md" || ext == ".markdown"
}

func readKBMarkdown(path string) ([]core.KBImportItemInput, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	content := strings.TrimPrefix(string(data), "\ufeff")
	header, body, _ := strings.Cut(strings.TrimLeft(content, " \t\r\n"), "\n")
	marker, isBundle := strings.CutPrefix(strings.TrimSuffix(header, "\r"), kbMarkdownBundlePrefix)
	documents := []string{content}
	if isBundle {
		marker, valid := strings.CutSuffix(marker, " -->")
		_, err := strconv.Atoi(strings.TrimPrefix(marker, "vc-"))
		if !valid || !strings.HasPrefix(marker, "vc-") || err != nil {
			return nil, fmt.Errorf("invalid Markdown bundle header in %q", path)
		}
		documents = strings.Split(body, "<!-- "+marker+" -->")
	}
	items := make([]core.KBImportItemInput, 0, len(documents))
	for _, doc := range documents {
		doc = strings.TrimLeft(doc, "\r\n")
		if strings.TrimSpace(doc) == "" {
			continue
		}
		item := core.KBImportItemInput{MarkdownContent: doc}
		firstLine, _, _ := strings.Cut(doc, "\n")
		switch line := strings.TrimSpace(firstLine); {
		case line == "---":
			// The KB service reads the title from frontmatter.
		case strings.HasPrefix(line, "# "):
			item.Title = strings.TrimSpace(line[2:])
		default:
			item.Title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		}
		items = append(items, item)
	}
	return items, nil
}

func decodeKBImport(data []byte) (core.KBImportRequest, error) {
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	var req core.KBImportRequest
	if len(data) > 0 && data[0] == '[' {
		err := json.Unmarshal(data, &req.Items)
		return req, err
	}
	// Accept both the import request shape and the bundle produced by export.
	var document struct {
		Items      json.RawMessage `json:"items"`
		Records    json.RawMessage `json:"records"`
		Categories json.RawMessage `json:"categories"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return core.KBImportRequest{}, err
	}
	if document.Categories != nil {
		if err := json.Unmarshal(document.Categories, &req.Categories); err != nil {
			return core.KBImportRequest{}, err
		}
	}
	if document.Items != nil {
		if err := json.Unmarshal(document.Items, &req.Items); err != nil {
			return core.KBImportRequest{}, err
		}
		return req, nil
	}
	if document.Records == nil {
		return core.KBImportRequest{}, fmt.Errorf("expected a JSON archive bundle with records or items")
	}
	var records []core.KBExportRecord
	if err := json.Unmarshal(document.Records, &records); err != nil {
		return core.KBImportRequest{}, err
	}
	req.Items = make([]core.KBImportItemInput, 0, len(records))
	for _, exported := range records {
		r := exported.Record
		item := core.KBImportItemInput{
			RecordCode: r.RecordCode, CategorySlug: r.CategorySlug, Title: r.Title, Summary: r.Summary,
			BodyMarkdown: r.BodyMarkdown, Tags: r.Tags, Status: r.Status, ScopeDomain: r.ScopeDomain,
			Metadata: r.Metadata,
		}
		if r.BodyMarkdown == "" && exported.MarkdownFile != "" {
			item.MarkdownContent = exported.MarkdownFile
		}
		for _, link := range exported.OutgoingLinks {
			if link.PeerRecordCode != "" && !slices.Contains(item.RelatedCodes, link.PeerRecordCode) {
				item.RelatedCodes = append(item.RelatedCodes, link.PeerRecordCode)
			}
		}
		req.Items = append(req.Items, item)
	}
	return req, nil
}

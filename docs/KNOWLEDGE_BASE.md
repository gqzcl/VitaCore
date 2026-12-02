# VitaCore (`pavo`) 个人与 Agent 共享知识档案库 (`kb`) 规格与使用指南

## 1. 定位与与 L0–L3 记忆层的边界

**知识档案库 (`kb`)** 是 VitaCore 在既有 L0–L3 自动记忆体系之外提供的**显式分类档案子系统**。它面向“人与 Agent 共同维护、长期复用、按分类检索与版本追溯”的结构化/长文知识，采用“人机同源、单一底座”设计：Web 管理台、CLI 与外部 Agent 共用同一套 PostgreSQL 18 表结构、安全防线与 MCP 接口。

| 维度 | L0–L3 记忆系统 | 知识档案库 (`kb`) |
| :--- | :--- | :--- |
| **定位** | 不可变人格底座（L0）与从对话中自动抽取/做梦蒸馏的记忆（L1–L3） | 人与 Agent 显式录入、分类整理、持续修订的个人知识档案库 |
| **主要数据形态** | 双时态三元组边、情景摘要、心智模型、死胡同墓地 | 混合档案卡片（固定元数据 + 分类动态 `field_schema` + Markdown 正文 + 时间线追加日志 + 双向关联） |
| **编号与分类** | 按 `scope_domain` 与实体/slug 组织 | 独立分类目录 + 原子递增科幻档案编号（如 `TECH-0001`），分类合并重编号后保留旧编号别名重定向 |
| **遗忘与演进** | L2 受加权艾宾浩斯遗忘衰减调制；L3 由做梦引擎离线提炼审阅 | 显式状态流转（`draft` / `active` / `deprecated` / `archived`）、软删除回收站、全量不可变版本历史 + Diff + 无损回滚 |
| **共用基础设施** | PostgreSQL 18（`uuidv7()`、`STORED` `tsvector`、`pg_trgm`、`halfvec`）、`bge-m3-int8` 1024d Embedding、Memory Defense、`MemDrift` 域隔离、MCP Streamable HTTP / stdio | 完全复用上述存储、检索、脱敏、域隔离与 MCP 鉴权通道 |

---

## 2. 数据模型与 PostgreSQL 18 索引

表结构定义于 [0005_knowledge_base.sql](file:///home/gqzcl/workspace/code/VitaCore/internal/store/migrations/0005_knowledge_base.sql) 与 [0006_kb_v2_enhancements.sql](file:///home/gqzcl/workspace/code/VitaCore/internal/store/migrations/0006_kb_v2_enhancements.sql)，全部数据库访问语句定义于 [knowledge_base.sql](file:///home/gqzcl/workspace/code/VitaCore/internal/store/queries/knowledge_base.sql) 并由 `sqlc` 生成至 [knowledge_base.sql.go](file:///home/gqzcl/workspace/code/VitaCore/internal/store/sqlcgen/knowledge_base.sql.go)。

### 2.1 七张核心表

1. **`kb_categories`（分类目录、动态 Schema、安全阀与发号器）**
   - 关键列：`category_id (uuidv7)`、`tenant_id`、`slug`（校验 `^[a-z0-9][a-z0-9_-]{0,31}$`）、`code_prefix`（校验 `^[A-Z0-9]{2,8}$`）、`name`、`description`、`field_schema JSONB`（定义 `key`/`label`/`type`=`text|enum|url|date|number`/`options`/`required`/`placeholder`）、`agent_write_policy`（`'direct'` | `'pending_review'`，默认 `'direct'`）、`next_seq`（初始为 `1`）。
   - 约束：`UNIQUE (tenant_id, slug)` 与 `UNIQUE (tenant_id, code_prefix)`。`next_seq = 1` 时允许调整 `code_prefix`。
   - **默认预置 6 个分类**（迁移时为 `default` 租户预置含默认 `field_schema` 的 6 大分类；任意新租户首次调用 `ListTaxonomy` 或 `CreateRecord` 时自动初始化）：
     - `tech` (`TECH`) — 技术资料（`component` / `environment` / `severity` / `conclusion`）
     - `projects` (`PROJ`) — 项目档案（`stage` / `owner` / `repo_url`）
     - `sop` (`SOP`) — 操作规程（`target_system` / `risk_level` / `verify_cmd`）
     - `events` (`EVNT`) — 事件记录（`occurred_date` / `participants` / `outcome`）
     - `people` (`PERS`) — 人物档案（`role` / `relationship` / `contact`）
     - `notes` (`NOTE`) — 通用笔记

2. **`kb_records`（混合档案卡片主表）**
   - 关键列：`record_id (uuidv7)`、`tenant_id`、`record_code`（留空时由 `AllocateKBCategorySeq` 原子生成 `<PREFIX>-<04d>`）、`category_slug`（`ON UPDATE CASCADE`）、`title`、`summary`、`body_markdown`、`tags TEXT[]`、`status`（`draft` / `active` / `archived` / `deprecated`）、`scope_domain`（默认 `knowledge`）、`source_actor`、`source_trust_tier`、`current_version`、`metadata JSONB`、`deleted_at TIMESTAMPTZ`（软删除时间戳）。
   - 检索列与 PG18 索引：
     - `fts_tsv TSVECTOR GENERATED ALWAYS AS (to_tsvector('simple', record_code || ' ' || title || ' ' || summary || ' ' || body_markdown)) STORED`（`idx_kb_records_fts_gin`）
     - `pg_trgm` GIN 索引：`idx_kb_records_title_trgm`、`idx_kb_records_body_trgm`
     - 标签与 JSONB 属性 GIN 索引：`idx_kb_records_tags_gin`、`idx_kb_records_metadata_gin`（`jsonb_path_ops` 支持 `@>` 属性精准过滤）
     - 软删除部分索引：`idx_kb_records_deleted`（`WHERE deleted_at IS NOT NULL`）
     - 向量列 `embedding halfvec` + `bge-m3` / `bge-m3-int8`（1024 维、`status <> 'archived'`）部分 HNSW 索引

3. **`kb_record_versions`（全量不可变版本快照）**
   - 记录每次创建、更新、回滚的完整快照（含 `change_note`、`editor_actor`、`source_trust_tier`、`rolled_back_from_version`）。

4. **`kb_record_entries`（时间线追加日志）**
   - 关键列：`entry_id (uuidv7)`、`tenant_id`、`record_id`、`entry_kind`（`log` / `note` / `milestone` / `incident`）、`entry_text`、`author_actor`、`source_trust_tier`、`created_at`。
   - 支持在不重写整篇 `body_markdown` 与版本的前提下持续追加进度与现场记录，并同步刷新主记录 `updated_at`。

5. **`kb_record_links`（有向/双向档案关联）**
   - 关键列：`link_id (uuidv7)`、`src_record_id`、`dst_record_id`、`relation_type`（`related` / `references` / `depends_on` / `supersedes` / `part_of`）、`note`；禁止自环，双向建索引，已软删除条目自动从关联列表与图谱过滤。

6. **`kb_write_proposals`（Agent 写入安全阀待审队列）**
   - 关键列：`proposal_id (uuidv7)`、`tenant_id`、`action_type`（`create` / `update` / `append`）、`target_record_id`、`target_record_code`、`category_slug`、`proposed_payload JSONB`、`change_note`、`proposer_actor`、`source_trust_tier`、`status`（`pending` / `approved` / `rejected`）、`review_note`、`created_at`、`decided_at`。

7. **`kb_code_aliases`（旧编号重定向别名表）**
   - 关键列：`(tenant_id, old_code)` PK、`record_id`、`created_at`。
   - 分类合并并启用 `renumber: true` 时记录 `old_code -> record_id`，通过 `kb_get_record`、`kb://records/{code}` 或 `pavo kb get` 访问旧编号时透明解析到新档案并标注 `redirected_from`。

---

## 3. 多模式检索、渐进式披露与过滤机制

检索入口为 [search.go](file:///home/gqzcl/workspace/code/VitaCore/internal/kb/search.go) 中的 `Service.Search`，均在只读事务 `store.WithReadOnlyIterativeScanTx`（内设 `SET LOCAL hnsw.iterative_scan = relaxed_order; SET LOCAL hnsw.max_scan_tuples = 20000;`）内执行。

### 3.1 渐进式披露（节省 Agent 上下文）

- `kb_search` 默认 `include_body = false`：命中卡片先在服务端计算约 180 字符上下文 `snippet`，随后将返回列表中的 `body_markdown` 置空（JSON 序列化时通过 `omitempty` 省略），仅返回编号、分类、标题、`summary`、标签、状态、`metadata`、版本号、`score`、`match_source` 与 `snippet`。
- Agent 判断相关性后，再按编号调用 `kb_get_record` 或读取 `kb://records/{code}` 获取完整正文、时间线日志与关联脉络；如确实需要批量携带正文，可显式传 `include_body: true`。

### 3.2 五种检索模式

| 模式 (`search_mode`) | 触发条件与行为 | 排序与降级策略 |
| :--- | :--- | :--- |
| **`browse`** | `query` 为空字符串时自动进入 | 走 `BrowseKBRecords` + `COUNT(*) OVER()` 返回精确总数与分页；支持 `deleted_mode`（`active` / `only_deleted` / `all`） |
| **`exact_code`** | 显式指定 `search_mode = "exact_code"` | 大小写不敏感匹配 `upper(record_code)`，支持 `kb_code_aliases` 别名回退与多维过滤 |
| **`lexical`** | 指定 `lexical` 或向量服务不可用降级 | 综合 `fts_tsv`、`pg_trgm`、`ILIKE` 中文子串与 `tags` 匹配（单路限 60 条），仅检索未软删除 (`deleted_at IS NULL`) 档案 |
| **`semantic`** | 指定 `semantic` | 计算查询文本 1024 维向量（250ms 超时）检索非 `archived` 且未软删除档案（单路限 60 条）；Embedding 失败时设 `degraded_semantic = true` 自动回退 `lexical` |
| **`hybrid`（默认）** | 非空 `query` 且未指定其他模式 | RRF 融合：编号精确命中（`+1.0`）、语义排名 `0.55 / (60 + rank)`、词法排名 `0.45 / (60 + rank)`；Embedding 超时或未配置时自动降级词法 |

### 3.3 多维过滤、属性匹配与 MemDrift 隐私隔离

- **过滤字段**：`category_slug`、`status`、`scope_domain`、`tags`（`tags @> filter_tags`）、`metadata_filters`（`metadata @> metadata_filter::jsonb`，按 `field_schema` 结构化字段精确过滤）、`deleted_mode`、`updated_after` / `updated_before`。
- **排序与分页**：`sort_by` 支持 `relevance`、`updated_desc`、`created_desc`、`code_asc`；`limit` 默认 `20`（最大 `100`）。
- **MemDrift 隔离与隐身模态**：`has_work_tools = true` 或 `active_mode` 为 `work_*` 时强制排除 `personal_life` 域；`incognito` 模态返回空结果集（含图谱查询 `kb_link_graph`）。

---

## 4. 写路径安全、写入安全阀与版本回滚

实现位于 [service.go](file:///home/gqzcl/workspace/code/VitaCore/internal/kb/service.go)、[entries_proposals.go](file:///home/gqzcl/workspace/code/VitaCore/internal/kb/entries_proposals.go)、[lifecycle.go](file:///home/gqzcl/workspace/code/VitaCore/internal/kb/lifecycle.go)、[portability.go](file:///home/gqzcl/workspace/code/VitaCore/internal/kb/portability.go) 与 [diff.go](file:///home/gqzcl/workspace/code/VitaCore/internal/kb/diff.go)：

1. **Memory Defense 写前清洗**：通过 `memory.Defense.CleanText` 对标题、摘要、正文、标签、变更备注、追加日志文本及 `metadata` JSON 内部字符串递归执行隐形字符剥离、密钥正则/熵值脱敏（`[REDACTED_SECRET]`）与 NFC 规范化。
2. **锁外计算向量（Lock Hygiene）**：创建、更新、回滚、提案批准及导入均在 PostgreSQL 事务外计算 `halfvec`（2s 超时；失败不影响落盘，可由 `pavo reembed --tables kb_records --apply` 补算）。
3. **写入安全阀（`agent_write_policy`）**：
   - 分类配置 `agent_write_policy = 'pending_review'` 时，凡来源信任层级非 `user_explicit`（如远程 HTTP MCP 调用）的 `CreateRecord`、`UpdateRecord`、`AppendEntry` 会自动拦截并写入 `kb_write_proposals (status = 'pending')`，返回 `pending_review: true` 与 `staged_proposal_id`。
   - 管理员审核通过（`kb_review_proposal` / `pavo kb proposals approve`）后以 `user_explicit` 权限单事务落地生效（更新类提案会校验 `expected_version`）；`reject` 则仅标记驳回不修改档案。
4. **乐观锁与版本回滚**：`UpdateRecord` 支持 `expected_version`；`RecordHistory` 计算标准 LCS Unified Diff；`RollbackRecord` 以版本 `N+1` 非破坏性恢复目标历史快照并记录 `rolled_back_from_version`。
5. **软删除回收站与分类合并迁移**：
   - `DeleteRecord` 默认写入 `deleted_at` 移入回收站（对常规检索与图谱不可见），支持 `RestoreRecord` 恢复或 `hard_delete: true` 彻底清除；
   - `DeleteCategory` 支持删除空分类，或迁移合并至 `target_slug`（开启 `renumber: true` 时自动按目标前缀重新发号并在 `kb_code_aliases` 记录旧编号映射）。

---

## 5. Agent 接入：18 个 MCP 工具与 2 个只读资源

所有工具与资源均同时暴露在 `POST /mcp`、`POST /mcp/legacy` 与 `pavo mcp-stdio`（全站共 32 个工具、6 个资源/模板，其中知识档案库占 18 工具 + 2 资源）。

### 5.1 MCP 工具清单 ([kb_tools.go](file:///home/gqzcl/workspace/code/VitaCore/internal/mcp/kb_tools.go))

| 工具名 | 权限注解 | 核心参数 | 说明与返回值 |
| :--- | :--- | :--- | :--- |
| `kb_list_categories` | `ReadOnly` | `tenant_id`, `tag_limit` | 列出所有分类（含 `field_schema`、`agent_write_policy`、`next_seq`、`record_count`）及高频标签 |
| `kb_upsert_category` | 写入（非破坏） | `slug`, `code_prefix`, `name`, `description`, `field_schema`, `agent_write_policy` | 新增或更新分类目录、动态属性模板与写入策略 |
| `kb_delete_category` | 写入（`DestructiveHint: true`） | `slug`, `target_slug`, `renumber` | 删除空分类，或将记录迁移合并至目标分类并可选重编号+建别名 |
| `kb_search` | `ReadOnly` | `query`, `search_mode`, `category_slug`, `tags`, `status`, `scope_domain`, `metadata_filters`, `deleted_mode`, `include_body`, `mode`, `has_work_tools`, `sort_by`, `limit`, `offset` | 渐进式多模式检索（默认仅返回轻量索引卡与 `snippet`） |
| `kb_get_record` | `ReadOnly` | `record_code` / `record_id`, `include_links`, `include_versions` | 读取完整档案、双向关联、时间线日志 `entries`、别名与可选版本历史（支持旧编号重定向） |
| `kb_create_record` | 写入（非破坏） | `category_slug`, `record_code`, `title`, `summary`, `body_markdown`, `tags`, `status`, `scope_domain`, `metadata`, `related_codes`, `change_note`, `editor_actor` | 创建档案与 `v1` 快照；受分类 `pending_review` 安全阀约束 |
| `kb_update_record` | 写入（非破坏） | `record_code` / `record_id`, 可选字段 + `metadata`, `change_note`, `editor_actor`, `expected_version` | 更新档案并生成 `v(N+1)` 快照；受乐观锁与 `pending_review` 约束 |
| `kb_append_entry` | 写入（非破坏） | `record_code` / `record_id`, `entry_kind`, `entry_text`, `author_actor` | 向已有档案底部追加时间戳日志；受 `pending_review` 约束 |
| `kb_delete_record` | 写入（`DestructiveHint: true`） | `record_code` / `record_id`, `hard_delete` | 移入回收站（软删除）或彻底物理清除 |
| `kb_restore_record` | 写入（非破坏） | `record_code` / `record_id` | 从回收站恢复软删除档案 |
| `kb_list_proposals` | `ReadOnly` | `status`, `limit` | 查询待审或已决的写入提案队列 |
| `kb_review_proposal` | 写入（非破坏） | `proposal_id`, `action` (`approve`/`reject`), `review_note` | 批准并执行暂存的建档/更新/追加提案，或驳回提案 |
| `kb_record_history` | `ReadOnly` | `record_code` / `record_id`, `compare_from_version`, `compare_to_version` | 返回版本时间线与任意两版间 `unified_diff` |
| `kb_rollback_record` | 写入（`DestructiveHint: true`） | `record_code` / `record_id`, `target_version`, `reason`, `editor_actor` | 无损恢复历史版本为 `v(N+1)` |
| `kb_manage_links` | 写入（非破坏） | `action` (`add`/`remove`), `src_code`, `dst_code`, `relation_type`, `note` | 添加或移除两条档案之间的有向关联 |
| `kb_link_graph` | `ReadOnly` | `center_code`, `category_slug`, `mode`, `has_work_tools`, `max_nodes` | 查询档案关联网络节点与边（支持按中心编号取 1–2 跳子图与 MemDrift 过滤） |
| `kb_export_bundle` | `ReadOnly` | `category_slug`, `status`, `format` (`json`/`markdown`), `include_deleted` | 批量导出分类、档案、时间线日志与关联数据包 |
| `kb_import_bundle` | 写入（非破坏） | `categories`, `items`, `on_conflict` (`skip`/`update`/`new_code`), `dry_run`, `actor` | 批量导入 JSON 或 Markdown+Frontmatter 档案包，支持 `dry_run` 预检 |

### 5.2 MCP 只读资源 ([resources.go](file:///home/gqzcl/workspace/code/VitaCore/internal/mcp/resources.go))

| 资源 URI / 模板 | MIME 类型 | 内容说明 |
| :--- | :--- | :--- |
| `kb://categories` | `application/json` | 返回默认租户分类清单（含 `field_schema` 与 `agent_write_policy`）及 Top 50 标签统计 |
| `kb://records/{code}` | `text/markdown` | 支持旧编号别名重定向，输出 Frontmatter、`metadata`、`body_markdown`、`## Timeline Log` 与 `## Related Archives` |

---

## 6. CLI (`pavo kb`) 与 Web 管理台使用速查

### 6.1 终端 CLI ([cmd/pavo/kb.go](file:///home/gqzcl/workspace/code/VitaCore/cmd/pavo/kb.go))

```bash
# 分类目录与删除/合并
./bin/pavo kb categories
./bin/pavo kb upsert-category runbooks --prefix RUN --name "排障手册" --write-policy pending_review \
  --field-schema '[{"key":"component","label":"组件","type":"text"}]'
./bin/pavo kb delete-category runbooks --target tech --renumber

# 写入、追加时间线日志、检索（支持 --attr 与 --include-body / --deleted）
./bin/pavo kb create --category tech --title "PG18 索引规范" --tag pg18 --metadata '{"component":"pgvector"}' --body "# 要点\n必须显式 STORED"
./bin/pavo kb append TECH-0001 --kind milestone --text "已在生产库验证生效"
./bin/pavo kb search "STORED" --attr component=pgvector --include-body
./bin/pavo kb search --deleted only_deleted

# 提案审阅、软删除恢复、图谱与批量导入导出
./bin/pavo kb proposals list --status pending
./bin/pavo kb proposals approve <proposal-id> --note "批准"
./bin/pavo kb delete TECH-0001
./bin/pavo kb restore TECH-0001
./bin/pavo kb graph --center TECH-0001 --json
./bin/pavo kb export --format markdown --out ./kb-backup/
./bin/pavo kb import ./kb-backup/ --on-conflict skip --dry-run
./bin/pavo reembed --tables kb_records --apply
```

### 6.2 Web 管理台「知识档案库」页面 ([KnowledgeBasePage.tsx](file:///home/gqzcl/workspace/code/VitaCore/web/src/pages/KnowledgeBasePage.tsx))

访问 `http://127.0.0.1:8080/admin/` 并切换至「**知识档案库**」：
- **全局 `Cmd/Ctrl + K` 指令面板 & 暗色科幻终端主题**：顶栏支持一键切换「日间清晰 / 暗色终端（`[data-theme="sci-fi-dark"]`）」与唤起指令面板；支持直接输入档案编号跳转或组合语法（`cat:tech status:active tag:pg18 attr:env=prod 关键词`）。
- **分类动态表单与策略管理**：选定分类后自动渲染对应结构化属性输入与筛选器；「分类管理」支持编辑 `field_schema`、切换 `direct` / `pending_review` 写入策略，以及带 `ConfirmDialog` 保护的分类合并重编号。
- **工作区四视图**：支持切换「**列表索引**」「**关联网络图谱**（纯 React+SVG 交互式节点点击跳转）」「**待审提案**（逐条查看载荷并批准/驳回）」与「**回收站**（恢复或二次确认彻底清除）」。
- **档案详情、时间线与导入导出**：详情页支持 `[[TECH-0001]]` 引用直跳、旧编号重定向提示、正文底部快捷追加时间线日志、Unified Diff 版本对比与回滚，以及一键 JSON/Markdown 批量导入导出弹窗（先 `dry-run` 预览后正式写入）。

---

## 7. 后续演进参考

暂未包含在当前版本中的 P2/P3 与扩展能力（如长文档切片向量化、AI 速记自动归档、与 L1/L3/DreamEngine 联动、代理热路径自动召回及附件托管），已统一整理在 [KB_ROADMAP.md](KB_ROADMAP.md) 中供后续迭代评估。

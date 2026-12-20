# VitaCore (`pavo`) 个人与 Agent 共享知识档案库 (`kb`) 规格与使用指南

## 1. 定位与 L0–L3 记忆层的边界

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

表结构定义于 [0005_knowledge_base.sql](../internal/store/migrations/0005_knowledge_base.sql)、[0006_kb_v2_enhancements.sql](../internal/store/migrations/0006_kb_v2_enhancements.sql) 与 [0007_kb_hardening.sql](../internal/store/migrations/0007_kb_hardening.sql)，全部数据库访问语句定义于 [knowledge_base.sql](../internal/store/queries/knowledge_base.sql) 并由 `sqlc` 生成至 [knowledge_base.sql.go](../internal/store/sqlcgen/knowledge_base.sql.go)。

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
   - 关键列：`record_id (uuidv7)`、`tenant_id`、`record_code`（强制大写 `CHECK (record_code = upper(record_code))`，留空时由 `AllocateKBCategorySeq` 原子生成 `<PREFIX>-<04d>`）、`category_slug`（`ON UPDATE CASCADE`）、`title`、`summary`、`body_markdown`、`tags TEXT[]`、`status`（`draft` / `active` / `archived` / `deprecated`）、`scope_domain`（默认 `knowledge`）、`source_actor`、`source_trust_tier`、`current_version`、`metadata JSONB`、`deleted_at TIMESTAMPTZ`（软删除时间戳）。
   - 检索列与 PG18 索引：
     - 唯一编码与别名主键直接等值命中 `UNIQUE(tenant_id, record_code)` 与 `kb_code_aliases` PK（查询参数在 Go 层统一 `strings.ToUpper`，SQL 列不包 `upper()`）
     - `fts_tsv TSVECTOR GENERATED ALWAYS AS (to_tsvector('simple', record_code || ' ' || title || ' ' || summary || ' ' || body_markdown)) STORED`（`idx_kb_records_fts_gin`）
     - `pg_trgm` GIN 索引：`idx_kb_records_title_trgm`、`idx_kb_records_summary_trgm`、`idx_kb_records_body_trgm`
     - 标签与 JSONB 属性 GIN 索引：`idx_kb_records_tags_gin`、`idx_kb_records_metadata_gin`（`jsonb_path_ops`）
     - 软删除部分索引：`idx_kb_records_deleted`（`WHERE deleted_at IS NOT NULL`）
     - 向量列 `embedding halfvec` + `bge-m3` / `bge-m3-int8`（1024 维、`status <> 'archived'`）部分 HNSW 索引

3. **`kb_record_versions`（全量不可变版本快照）**
   - 记录每次创建、更新、回滚的完整快照（含 `change_note`、`editor_actor`、`source_trust_tier`、`rolled_back_from_version`）。

4. **`kb_record_entries`（时间线追加日志）**
   - 关键列：`entry_id (uuidv7)`、`tenant_id`、`record_id`、`entry_kind`（`log` / `note` / `milestone` / `incident`）、`entry_text`、`author_actor`、`source_trust_tier`、`created_at`。
   - 支持在不重写整篇 `body_markdown` 与版本的前提下持续追加进度与现场记录，并同步刷新主记录 `updated_at`。

5. **`kb_record_links`（有向/双向档案关联）**
   - 关键列：`link_id (uuidv7)`、`src_record_id`、`dst_record_id`、`relation_type`（`related` / `references` / `depends_on` / `supersedes` / `part_of`）、`note`；禁止自环，含 `(tenant_id, dst_record_id)` 反向索引 `idx_kb_links_dst` 支撑数据库 `WITH RECURSIVE` 1–2 跳有界邻域图谱，已软删除及工作态隔离作用域条目自动从关联列表与图谱过滤。

6. **`kb_write_proposals`（Agent 写入安全阀待审队列）**
   - 关键列：`proposal_id (uuidv7)`、`tenant_id`、`action_type`（`create` / `update` / `append` / `rollback` / `delete` / `link`）、`target_record_id`、`target_record_code`、`category_slug`、`proposed_payload JSONB`、`change_note`、`proposer_actor`、`source_trust_tier`、`status`（`pending` / `approved` / `rejected`）、`review_note`、`created_at`、`decided_at`。

7. **`kb_code_aliases`（旧编号重定向别名表）**
   - 关键列：`(tenant_id, old_code)` PK（强制大写）、`record_id`、`created_at`。
   - 分类合并并启用 `renumber: true` 时记录 `old_code -> record_id`，通过 `kb_get_record`、`kb://records/{code}` 或 `pavo kb get` 访问旧编号时透明解析到新档案并标注 `redirected_from`。

---

## 3. 多模式检索、渐进式披露与过滤机制

检索入口为 [search.go](../internal/kb/search.go) 中的 `Service.Search`，均在只读事务 `store.WithReadOnlyIterativeScanTx` / `withLexicalReadTx`（内设 `SET LOCAL hnsw.iterative_scan = relaxed_order; SET LOCAL hnsw.max_scan_tuples = 20000;` 及 `SET LOCAL pg_trgm.word_similarity_threshold = 0.25;`）内执行。

### 3.1 渐进式披露（节省 Agent 上下文）

- `kb_search` 默认 `include_body = false`：命中卡片先在服务端计算约 180 字符上下文 `snippet`，随后将返回列表中的 `body_markdown` 置空（JSON 序列化时通过 `omitempty` 省略），仅返回编号、分类、标题、`summary`、标签、状态、`metadata`、版本号、`score`、`match_source` 与 `snippet`。
- Agent 判断相关性后，再按编号调用 `kb_get_record` 或读取 `kb://records/{code}` 获取完整正文、时间线日志与关联脉络；如确实需要批量携带正文，可显式传 `include_body: true`。

### 3.2 五种检索模式

| 模式 (`search_mode`) | 触发条件与行为 | 排序、候选窗与降级策略 |
| :--- | :--- | :--- |
| **`browse`** | `query` 为空字符串时自动进入 | 走 `BrowseKBRecords` + `COUNT(*) OVER()` 返回精确总数（`total_is_exact = true`）与分页 `has_more`；支持 `deleted_mode`（`active` / `only_deleted` / `all`） |
| **`exact_code`** | 显式指定 `search_mode = "exact_code"` | 直接索引匹配大写 `record_code`，支持 `kb_code_aliases` 别名回退、多维过滤与 `deleted_mode`（`total_is_exact = true`） |
| **`lexical`** | 指定 `lexical` 或向量服务不可用降级 | 综合 `fts_tsv`、`pg_trgm` 可走索引的 `<%`、标签 GIN `@> ARRAY[q_lower]` 与中文子串兜底；支持 `deleted_mode`（`active` / `only_deleted` / `all`）与动态候选窗（60–500） |
| **`semantic`** | 指定 `semantic` | 计算查询文本 1024 维向量（250ms 超时）检索非 `archived` 且按 `deleted_mode` 过滤的档案；Embedding 失败时设 `degraded_semantic = true` 自动回退 `lexical` |
| **`hybrid`（默认）** | 非空 `query` 且未指定其他模式 | RRF 融合：编号精确命中（`+1.0`）、语义排名 `0.55 / (60 + rank)`、词法排名 `0.45 / (60 + rank)`；按候选窗返回 `total_is_exact` 与 `has_more` |

### 3.3 多维过滤、属性匹配与 MemDrift 隐私隔离

- **过滤字段**：`category_slug`、`status`、`scope_domain`、`tags`（`tags @> filter_tags`）、`metadata_filters`（SQL 侧与 Go 侧统一按 JSON 标量 `string` / `number` / `boolean` 精确匹配，拒绝 `null`/对象/数组）、`deleted_mode`、`updated_after` / `updated_before`。
- **排序与分页**：`sort_by` 支持 `relevance`、`updated_desc`、`created_desc`、`code_asc`；`limit` 默认 `20`（最大 `100`）；结果附带 `total_count`、`total_is_exact` 与 `has_more`。
- **全读路径 MemDrift 隔离与隐身模态**：不仅 `kb_search` 与 `kb_link_graph` 生效，**`kb_get_record`、`kb_record_history`、`kb_export_bundle`、`kb_list_proposals` 与 `kb://records/{code}` 全部强制校验模态**：`has_work_tools = true`、`mode`（或兼容别名 `active_mode`）为 `work_*`，或服务端开启 `PAVO_FORCE_WORK_MODE=true` / `X-Pavo-Force-Work-Mode: true`（调用方不可降级）时强制屏蔽 `personal_life` 档案、关联边与待审提案；`incognito` 模态直接拦截单条读取/历史/导出并清空搜索/图谱/提案列表。

---

## 4. 写路径安全、管理员边界与写入安全阀

实现位于 [service.go](../internal/kb/service.go)、[entries_proposals.go](../internal/kb/entries_proposals.go)、[lifecycle.go](../internal/kb/lifecycle.go)、[portability.go](../internal/kb/portability.go)、[graph.go](../internal/kb/graph.go) 与 [diff.go](../internal/kb/diff.go)：

1. **人类管理员 vs Agent 凭据边界（`PAVO_ADMIN_API_KEY` / `PAVO_MEMORY_API_KEY`）**：
   - 本机 CLI（`pavo kb`）拥有 `user_explicit` 人类管理员信任等级；`pavo mcp-stdio` 默认以 `--trust agent`（`assistant_derived`）运行（仅显式传 `--trust admin` 时授管理员权限）；HTTP MCP（`/mcp`、`/mcp/legacy`）与 `/internal/*` 默认仅授予 `assistant_derived` Agent 等级（即使开发期未配 Key 也绝不隐式升权），**只有匹配 `PAVO_ADMIN_API_KEY` 时才提升为 `user_explicit`**。
   - **禁止 Agent 调用的高危/管理动作**：`kb_review_proposal`、`kb_upsert_category`、`kb_delete_category`、`kb_delete_record(hard_delete: true)`、`kb_import_bundle`、`dream_decide` 均强制校验 `user_explicit`，Agent 无法自批自己的提案或将 `pending_review` 分类降级为 `direct`。
   - **非管理员租户锁定**：HTTP MCP / `/internal/recall` 仅允许人类管理员显式覆写 `tenant_id`，Agent 请求一律锁定服务端 `PAVO_TENANT_ID`。
2. **Memory Defense 写前清洗**：通过 `memory.Defense.CleanText` 对标题、摘要、正文、标签、变更备注、追加日志文本及 `metadata` JSON 内部字符串递归执行隐形字符剥离、高置信度密钥正则脱敏（`[REDACTED_SECRET]`，不做通用高熵或宽泛键值匹配）与 NFC 规范化。
3. **锁外计算向量（Lock Hygiene）**：创建、更新、回滚、提案批准及导入均在 PostgreSQL 事务外计算 `halfvec`（2s 超时；失败不影响落盘，可由 `pavo reembed --tables kb_records --apply` 补算）。
4. **全 8 条写路径安全阀（`agent_write_policy`）**：
   - 分类配置 `agent_write_policy = 'pending_review'` 时，凡来源信任层级非 `user_explicit` 的 **`CreateRecord`、`UpdateRecord`（跨分类迁移同时校验原/目标双分类）、`AppendEntry`、`RollbackRecord`、`DeleteRecord`（软删）、`ManageLink`（源/目标任一分类受控即拦截）** 会全部拦截并写入 `kb_write_proposals (status = 'pending')`，返回 `pending_review: true` 与 `staged_proposal_id`；`RestoreRecord` 对受保护分类直接拒绝 Agent 恢复。
   - 人类管理员审核通过（`kb_review_proposal` / `pavo kb proposals approve`）后以 `user_explicit` 权限单事务落地生效（含 `create` / `update` / `append` / `rollback` / `delete` / `link`）；`reject` 则仅标记驳回不修改档案。
5. **乐观锁与版本回滚**：`UpdateRecord` 支持 `expected_version`；`RecordHistory` 计算标准 LCS Unified Diff；`RollbackRecord` 以版本 `N+1` 非破坏性恢复目标历史快照并记录 `rolled_back_from_version`。
6. **软删除回收站与分类合并迁移**：
   - `DeleteRecord` 默认写入 `deleted_at` 移入回收站（对常规检索与图谱不可见），支持管理员或未受控分类的 `RestoreRecord` 恢复，以及管理员专属 `hard_delete: true` 彻底清除；
   - `DeleteCategory`（仅限人类管理员）支持删除空分类，或迁移合并至 `target_slug`（开启 `renumber: true` 时自动按目标前缀重新发号并在 `kb_code_aliases` 记录旧编号映射）。

---

## 5. Agent 接入：18 个 MCP 工具与 2 个只读资源

下表列出完整目录中的 18 个档案操作。普通 Agent 默认直接使用 `kb_search`、`kb_get_record`，其余授权操作经 `vitacore_read`、`vitacore_write`、`vitacore_manage` 调用。用 `vitacore_guide` 获取参数与预检示例。分组创建要求 `category_slug`，分组更新要求 `expected_version`。详见 [Agent 接入指南](MCP_AGENT.md)。

### 5.1 MCP 工具清单 ([kb_tools.go](../internal/mcp/kb_tools.go))

| 工具名 | 权限注解 / 边界 | 核心参数 | 说明与返回值 |
| :--- | :--- | :--- | :--- |
| `kb_list_categories` | `ReadOnly` | `tenant_id`, `tag_limit` | 列出所有分类（含 `field_schema`、`agent_write_policy`、`next_seq`、`record_count`）及高频标签 |
| `kb_upsert_category` | 仅人类管理员 (`user_explicit`) | `slug`, `code_prefix`, `name`, `description`, `field_schema`, `agent_write_policy` | 新增或更新分类目录、动态属性模板与写入策略 |
| `kb_delete_category` | 仅人类管理员 (`DestructiveHint: true`) | `slug`, `target_slug`, `renumber` | 删除空分类，或将记录迁移合并至目标分类并可选重编号+建别名 |
| `kb_search` | `ReadOnly` | `query`, `search_mode`, `category_slug`, `tags`, `status`, `scope_domain`, `metadata_filters`, `deleted_mode`, `include_body`, `mode`, `has_work_tools`, `sort_by`, `limit`, `offset` | 渐进式多模式检索（默认仅返回轻量索引卡与 `snippet`，附带 `total_is_exact` / `has_more`） |
| `kb_get_record` | `ReadOnly` | `record_code` / `record_id`, `include_links`, `include_versions`, `mode`, `has_work_tools` | 读取完整档案、双向关联、时间线日志 `entries`、别名与可选版本历史（支持旧编号重定向与工作/隐身隔离） |
| `kb_create_record` | 写入（非破坏） | `category_slug`, `record_code`, `title`, `summary`, `body_markdown`, `tags`, `status`, `scope_domain`, `metadata`, `related_codes`, `change_note`, `editor_actor` | 创建档案与 `v1` 快照；受分类 `pending_review` 安全阀约束 |
| `kb_update_record` | 写入（非破坏） | `record_code` / `record_id`, 可选字段 + `metadata`, `change_note`, `editor_actor`, `expected_version` | 更新档案并生成 `v(N+1)` 快照；受乐观锁与 `pending_review`（含原/目标双分类）约束 |
| `kb_append_entry` | 写入（非破坏） | `record_code` / `record_id`, `entry_kind`, `entry_text`, `author_actor` | 向已有档案底部追加时间戳日志；受 `pending_review` 约束 |
| `kb_delete_record` | 软删受策略 / 硬删仅人类管理员 (`DestructiveHint: true`) | `record_code` / `record_id`, `hard_delete` | 移入回收站（受保护分类入提案）或彻底物理清除（仅限管理员） |
| `kb_restore_record` | 写入（受保护分类仅管理员） | `record_code` / `record_id` | 从回收站恢复软删除档案 |
| `kb_list_proposals` | `ReadOnly` | `status`, `limit`, `mode`（兼容 `active_mode`）, `has_work_tools` | 查询待审或已决的写入提案队列（按模态隔离） |
| `kb_review_proposal` | 仅人类管理员 (`user_explicit`) | `proposal_id`, `action` (`approve`/`reject`), `review_note` | 批准并执行暂存的 `create`/`update`/`append`/`rollback`/`delete`/`link` 提案，或驳回提案 |
| `kb_record_history` | `ReadOnly` | `record_code` / `record_id`, `compare_from_version`, `compare_to_version`, `mode`, `has_work_tools` | 返回版本时间线与任意两版间 `unified_diff`（受工作/隐身隔离） |
| `kb_rollback_record` | 写入（受安全阀、`DestructiveHint: true`） | `record_code` / `record_id`, `target_version`, `reason`, `editor_actor` | 无损恢复历史版本为 `v(N+1)`；受保护分类自动进入待审提案 |
| `kb_manage_links` | 写入（受双端安全阀） | `action` (`add`/`remove`), `src_code`, `dst_code`, `relation_type`（默认 `related`）, `note` | 添加或移除两条档案之间的有向关联；任一端属受保护分类时进入待审提案 |
| `kb_link_graph` | `ReadOnly` | `center_code`, `category_slug`, `mode`（兼容 `active_mode`）, `has_work_tools`, `max_nodes` | 查询档案关联网络节点与边（数据库递归 1–2 跳有界子图与 MemDrift 过滤） |
| `kb_export_bundle` | `ReadOnly` | `category_slug`, `status`, `format` (`json`/`markdown`), `include_deleted`, `mode`（兼容 `active_mode`）, `has_work_tools` | 批量导出分类、档案、时间线日志与关联数据包（受工作/隐身隔离） |
| `kb_import_bundle` | 仅人类管理员 (`user_explicit`) | `categories`, `items`, `on_conflict` (`skip`/`update`/`new_code`), `dry_run`, `actor` | 批量导入 JSON 或 Markdown+Frontmatter 档案包，支持 `dry_run` 预检 |

### 5.2 MCP 只读资源 ([resources.go](../internal/mcp/resources.go))

| 资源 URI / 模板 | MIME 类型 | 内容说明 |
| :--- | :--- | :--- |
| `kb://categories` | `application/json` | 返回默认租户分类清单（含 `field_schema` 与 `agent_write_policy`）及 Top 50 标签统计 |
| `kb://records/{code}` | `text/markdown` | 支持旧编号别名重定向（受 `PAVO_FORCE_WORK_MODE` 与 `X-Pavo-Force-Work-Mode` 隔离），输出 Frontmatter、`metadata`、`body_markdown`、`## Timeline Log` 与 `## Related Archives` |

---

## 6. CLI (`pavo kb`) 与 Web 管理台使用速查

### 6.1 终端 CLI ([cmd/pavo/kb.go](../cmd/pavo/kb.go))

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

### 6.2 Web 管理台「06 档案」工作台 ([ArchiveRoom.tsx](../web/src/rooms/ArchiveRoom.tsx))

访问 `http://127.0.0.1:8080/admin/#/archive`，通过顶栏右侧「未连接 pavo / 连接状态」抽屉输入 `PAVO_ADMIN_API_KEY` 以解锁审批、分类管理、硬删除与正式导入；工作台支持：
- **全局 `Cmd/Ctrl + K` 指令面板 & 昼/夜双主题**：支持切换日间（`day`）/ 午夜梦墨（`dream`）主题与快速检索，支持输入档案编号直达或组合筛选语法（`cat:tech status:active tag:pg18 attr:env=prod 关键词`）。
- **分类动态表单与策略管理**：选定分类后自动渲染对应结构化属性输入与筛选器；「分类管理」支持编辑 `field_schema`、切换 `direct` / `pending_review` 写入策略，以及带 `ConfirmDialog` 二次确认的分类合并重编号。
- **四视图工作区**：支持切换「**列表索引**」「**关联网络图谱**（SVG 交互节点直跳）」「**待审提案**（逐条核对载荷并批准/驳回）」与「**回收站**（恢复或二次确认硬删除）」。
- **档案详情、时间线与导入导出**：详情页支持 `[[TECH-0001]]` 引用直跳、旧编号重定向提示、正文底部快捷追加时间线日志、Unified Diff 版本对比与回滚，以及一键 JSON/Markdown 批量导入导出弹窗（先 `dry-run` 预览后正式写入）。

## 从一次回忆找到共同成果

例如调用 `recall_memory({"query":"蓝月"})`。可提及内容按原有排序保留，逐条标明经历、经验、事实等。明确记录的经验在结构化结果中仍为 `kind=episode`，另有 `is_lesson=true`。相关档案单列在 `archives`，可按 `record_code` 调用 `kb_get_record` 读取最新正文。标题只提示相关性，引用前核对版本、适用条件与证据。只有向量命中时会标出“语义相近”。需要检索正文或全面查找近义表达时继续用 `kb_search`。

- 默认只提示当前租户和有效域内未删除的 active 档案，优先匹配编号、标题、查询中出现的标签和摘要，最多补入一条语义线索，合计最多三条。传 `include_archives=false` 关闭。显式或自动识别的历史时段不附当前档案。
- 回顾经过时可用 `vitacore_read({"action":"memory_timeline","params":{"query":"蓝月","events_only":true}})`。也可指定 `time_window`（含起点，不含终点）。选最近的匹配项，再从早到晚展示。默认选取 30 个起点，最多 60 个。省略 `events_only` 可查看关联节点及方向。发生时间不明时按记录时间定位，不能据此推断确切时间或因果。
- 整理成果时，先读已有主题，按 `expected_version` 修订正文。重要进展再追加带日期的日志。保留当时的经历和经验证据，已经失效的做法要写明适用时期与替代方案。

## 整理档案和修正经验

启动简报和主题简报按需生成 `archive_reviews`，最多三份。无主题时只看允许主动提起的记忆。指定主题时，还能匹配同域内与主题明确相关的经历与经验。提示包含档案编号、版本、相关会话数、是否含经验和一个来源 ID。主题简报的 `review_degraded=true` 表示整理查询未完成，此时不能推断没有待整理材料。

带主题的 `memory_briefing` 在每份档案的 `archive_reviews[].sources` 下提供最多三条去重样本。标题下的会话总数是所有匹配来源的会话数，样本只供初筛。同一来源命中多份档案时，文字版只展示一次节选，用材料编号交叉引用。每份档案独立判断是否为补录，结构化结果保留完整对应关系。每条样本包含来源 ID、类型、时间依据、发生与记录时间和摘要节选。标为“早于本版，后补录”的材料发生在档案改版之前，要按当时的条件判断。时间未知时按记录时间定位。启动简报和无主题简报不展开样本。

1. 例如通过 `vitacore_read({"action":"memory_briefing","params":{"topic":"蓝月"}})` 查看哪些档案有新材料。会话数按材料记录时间与当前档案更新时间比较，补录的旧事也可能触发提示。
2. 用相同主题查看 `memory_timeline`，可加 `anchor_id` 定位来源。请保留原来的查询主题和域，以便按原提及条件读取完整内容。查看单个可见节点时也会按摘要中的标签建议同域档案。指定时间窗或只看经历时关闭这个建议。
3. 阅读档案正文，按发生日期区分当时的结论和今天的判断。确认确有新信息后，用当前版本号修订正文。下一次简报会重新计算提示。提示不会自动写回正文、删除来源或提升可信度。
4. 新验证推翻旧经验时，先写清新经验的条件与结果，再用 `vitacore_write({"action":"link_memory","params":{"from":"新经验 UUID","to":"旧经验 UUID","relation":"corrects"}})` 明确方向。普通主题查询会标注已有可见修正的旧经验，自动注入会避开它。历史时间窗保留当时的内容。相似、重复或先后出现都不能证明修正关系。

### 无主题时轮换复核

无主题简报保留优先级最高的两份待整理档案，第三个位置按服务本地日期轮换其余候选，避免同一批高频档案长期占满提示。带主题查询仍按原排序展示前三份。候选继续受可见性、近期材料范围、去重和版本约束。设置 `curation` 习惯后，启动简报会提醒在合适时挑一份核对。没有增量就保留原版。轮换发生在读取简报时，无后台定时改写。

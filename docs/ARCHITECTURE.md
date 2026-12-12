# VitaCore (`pavo`) 系统总体架构与详细功能设计

## 1. 设计目标与五条工程铁律

**VitaCore** 的核心架构命题是反转传统对话系统的主从关系：**长期记忆、双时态关系图谱、避坑经验与不可变人格宪法是 Agent 的本体；底层大语言模型（Claude、GPT、Gemini、DeepSeek、Qwen 及本地模型）仅是可热插拔的无状态推理引擎（CPU）。**

在这个模型本体中，系统进一步确立**「记忆归属于模型（Agent-Owned Memory），L0 人格宪法归属于人类（Human-Owned L0）」**的权责分工：
- **L0 人格与不可变铁律归属人类**：托管于只读 Git 仓库（`persona-repo/`），任何模型、MCP 工具与后台 Worker 均无写权限。
- **L1/L2 记忆归属模型自主维护**：尽量减少人工事前审批打扰。模型写入的无冲突记忆默认直接生效（`verified`）并在后续对话中立即可召回；当用户在对话中改变偏好或纠正过时事实时（如从“喜欢喝咖啡”变为“不喜欢喝咖啡”），模型可通过 `update_memory` 直接自纠更新或以双时态方式非破坏性取代旧事实（不写阻塞性墓碑）。仅当被动写入触发**排他事实冲突**或来源属于**不可信外部工具/运行时**（`external_tool_untrusted` / `system_runtime`）时，才进入 `candidate` / `quarantined` 缓冲区。Web 管理台提供「记忆流水」与「待审队列」作为事后观察、快速改删与冲突裁决面板。

全系统确立五条不可妥协的工程铁律：
1. **证据优先于信念（Evidence Before Belief）与范围优先于排序（Scope Before Ranking）**：原始对话证据以不可变日志落盘；所有召回必须在向量/词法打分前完成租户、隐私域、信任态与时间点白名单过滤。
2. **身份与经验解耦（防记忆-身份悖论）**：L0 核心人格与用户不可变铁律托管于只读挂载的 Git 仓库（`persona-repo/`），任何运行期 Agent、MCP 工具与后台 Worker 均无写权限。
3. **前缀稳定优先（Split-Prefix KV-Cache 友好）**：工具定义、静态编译人格与基底语料锚点锁定在 Prompt 缓存断点之前；所有动态召回记忆、动态 Few-shot 与 A-Anchor 统一附着在最新用户消息尾部（Ephemeral Tail），并在下一轮历史归一化时剥离。
4. **热路径零阻塞与 200ms 熔断**：默认读路径零外部 LLM 调用，记忆召回总耗时设置 200ms 硬熔断（故障时自动降级透传静态 L0 壳，绝不吞掉对话）；写路径只在单次短事务内落盘与入队，所有抽取、消歧与做梦全部异步解耦。
5. **下行治理重于上行检索**：通过双时态非破坏性失效、事实级/会话级双墓碑、离线三阶段“做梦”只读 Diff 审阅与死胡同墓地，系统拦截记忆投毒、跟踪狂效应、MemDrift 工具偏置、长会话漂移与跨模型风格割裂。

---

## 2. L0–L3 四层状态模型

| 层级 | 核心职责 | 权威介质 | 写入权限 | 时态与遗忘策略 | 上下文注入槽位 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **L0 核心人格层** | 数据驱动 Persona IR（自定义章节）、人类不可变铁律、1..N 情境策略（`full` / `work_isolated` / `incognito`）、可选锚点 | Git 仓库 + PG 只读投影快照 | 仅人类 Git Commit/PR 或人类专属 `/admin/api/persona`（Agent/MCP/Worker 零写权限） | Git SHA 版本化，永不衰减（权重恒为 1.0） | 静态前缀区（Bucket 2 + 3，强 KV 缓存） |
| **L1 双时态图谱与心智模型** | 规范实体、别名、共现矩阵、双时态事实边、活体 Markdown 心智模型页 | PostgreSQL 18（`kg_*` + `mental_models`） | 无排他冲突事实自动 `verified`，排他冲突写 `candidate`；模型可通过 `update_memory` 主动自纠取代 | 双时态（`valid_period` + `system_period`，开放上界为 `NULL`）；有效期内不衰减 | 静态心智模型（Bucket 3）+ 动态事实（Bucket 5） |
| **L2 情景记忆流** | 不可变原始对话证据 + 主题化自包含情景摘要 | PostgreSQL 18（`conversation_turns` + `memory_episodes`） | 网关短事务落盘原始轮次；`record_insight` 与异步 Worker 无冲突直接 `verified`（仅不可信工具隔离为 `quarantined`） | 单时态发生时间 + 加权艾宾浩斯遗忘（四态生命周期） | 动态尾部（Bucket 5 `<explicit_facts>` / `<subconscious_context>`） |
| **L3 经验规则与死胡同墓地** | Trigger → Judgment 规则（含行动边界）与 Dead-End Graveyard 四元组 | PostgreSQL 18（`experience_rules`） | 仅离线做梦（跨 ≥3 会话复现）或用户显式 `/bless` 经 Diff 批准入库 | 长期常青，支持 `superseded_by_id` 演化链 | 动态尾部优先装填（Bucket 5 顶部） |

### 2.1 加权艾宾浩斯遗忘与双阈值降级（L2）
复合记忆强度 S（单位：天）综合间隔重复、重要度、情绪唤起度与纠偏折减：
- `S = S_0 * (1 + alpha * ln(1 + recall_count) + beta * importance + gamma * arousal) * (0.5 ^ contradiction_cnt)`
- 默认参数：`S_0 = 7` 天、`alpha = 1.5`、`beta = 2.5`、`gamma = 1.0`。
- 留存度 `R(dt) = exp(-dt / S)`：
  - `R < 0.25`：转入 `deprioritised`，退出默认热召回；
  - `R < 0.08` 且 `is_pinned = false`：转入 `archived`，移出热 HNSW 部分索引（仍完整保留历史行供审计）。

---

## 3. PostgreSQL 18 单库存储与检索引擎

1. **核心内核特性**：原生 `uuidv7()` 时间递增主键；`STORED` 生成列全文索引；`btree_gist` 二维部分排他约束杜绝并发写入冲突事实；`RETURNING OLD, NEW` 简化审计；`io_method = worker/io_uring`。
2. **向量与迭代扫描**：全部采用无固定维度的 `halfvec` 列（FP16 内存减半），按 `(embedding_model, embedding_dim)` 建部分表达式 HNSW 索引（默认推荐本地 `bge-m3` 1024 维，支持无停机 `reembed` 双写切换）。所有带过滤条件的检索事务内强制启用 `SET LOCAL hnsw.iterative_scan = relaxed_order; SET LOCAL hnsw.max_scan_tuples = 20000;`。
3. **可插拔中文词法后端**：默认基线采用原生 `tsvector('simple')` + `pg_trgm`（零外部扩展、x86_64/ARM64 全兼容）；生产中文深度检索推荐切换 `PGroonga` Profile；若强需严格 Okapi BM25 且接受 AGPL-3.0 可选 ParadeDB `pg_search` Profile（严禁同库混装 `pg_search` 与 `vchord_bm25`）。
4. **原生有界递归 CTE 图扩散**：统一用 `WITH RECURSIVE`（`depth <= 2`，数组判环）在 `valid_period @> $as_of AND upper_inf(system_period)` 活跃切片上执行 1–2 跳子图扩散，避开 Apache AGE 的无界环路阶乘爆炸与跨大版本维护债。
5. **四路融合排序**：语义向量（0.35）+ 词法/BM25（0.20）+ 2 跳双时态图扩散（0.25）+ L1 事实向量（0.20）在单条 SQL 内执行 RRF（`K0 = 60`）并叠加加权艾宾浩斯衰减调制。
6. **原生事务队列**：`memory_jobs` 采用 `FOR UPDATE SKIP LOCKED` + `LISTEN/NOTIFY` 唤醒 + `fencing_token` 租约围栏 + 独立 Reaper 超时回收，确保 `conversation_turns` 落盘与入队在同一 ACID 事务内原子完成。

---

## 4. 双轨统一接入层

### 4.1 轨道 A：MCP Server（无状态 2026-07-28 + 向下兼容）
- **端点**：`POST /mcp`（MCP 2026-07-28 无状态 Streamable HTTP）、`/mcp/legacy`（2025-11-25 有状态兼容）、`pavo mcp-stdio`（本地终端工具直连，默认 `--trust agent` 且支持 `--mode`/`--force-work-mode` 由服务端锁定工作隔离）。
- **Agent 易用性、模式绑定与安全**：
  - `ServerOptions.Instructions` 内置触发指南（支持通过 `/admin/api/mcp-tools` 覆盖为 PG18 `mcp_tool_overrides` 持久化文案并在新 `initialize`/`tools/list` 热生效），`tool_docs.go` 为全部 32 个工具提供人类可读中文功能说明与权限边界标注；工具通过单个 `content` 文本块呈现结果，供模型阅读。档案批量导出使用完整 JSON，其他工具使用 Markdown 或操作回执。客户端可继续通过 `structuredContent` 读取原有数据结构。
  - **服务端主导默认情境 + 客户端绑定**：工具 Schema 中 `mode`/`active_mode` 为可选自由字段（不锁死 4 值枚举），模型默认无需传参；未传 `mode` 时服务端按「`X-Pavo-Mode` 请求头 / `/mcp?mode=<id>` 参数 → `runtime_settings` 持久化服务端默认情境（`PUT /admin/api/runtime-mode`） → CLI `--mode` → `modes.yaml` `default_mode`」解析，同时若情境为 `work_isolated` 则强制触发 `HasWorkTools` 防 MemDrift 隔离。
  - `bootstrap_session` 是会话初始化工具，默认返回当前情境的人格指令、同情境的示例与作用域内的记忆简报。原始编译壳可通过 `persona://l0/{mode}` 查看。`tools/list` 按调用身份向非管理员隐藏 `adminOnlyTools`（27 vs 32），同时保留后端 `requireAdmin` 二道防线。
  - `Origin` 头白名单校验防 DNS 重绑定（403）；路由头与 JSON-RPC Body 一致性校验（400 / `-32020`）；`/mcp/legacy` 会话绑定首次建连主体并通过 `AddReceivingMiddleware` 逐包重算鉴权等级与 `X-Pavo-Force-Work-Mode`；`commit_memory`/`record_insight`/`update_memory` 的 L0 防护仅作用于目标字段（不误伤正文讨论 “L0 cache”）。
- **工具与资源集（零 L0 写权限，共 32 工具 + 6 资源/模板）**：
  - 记忆与人格只读工具：`bootstrap_session`、`memory_briefing`、`recall_memory`、`query_graph`、`check_dead_ends`、`dream_inspect`（强工作模式下屏蔽）
  - 记忆受控写/自纠/任务工具：`commit_memory`、`record_insight`（无排他冲突默认直接 `verified` 生效，排他冲突自动暂存为 `candidate` 并返回冲突边提示）、`update_memory`（模型在对话中直接修改情景或非破坏性双时态取代 L1 事实边，不产生阻断墓碑）、`propose_memory_edit`、`memory_forget`（同步写墓碑并级联清理 Dream/心智模型）、`dream_trigger`（异步 Task）、`dream_decide`（需 `PAVO_ADMIN_API_KEY`）、`reflect_synthesis`（显式低配额慢反思）
  - 知识档案库工具（18 个）：`kb_list_categories`、`kb_upsert_category`、`kb_delete_category`、`kb_search`、`kb_get_record`、`kb_create_record`、`kb_update_record`、`kb_append_entry`、`kb_delete_record`、`kb_restore_record`、`kb_list_proposals`、`kb_review_proposal`、`kb_record_history`、`kb_rollback_record`、`kb_manage_links`、`kb_link_graph`、`kb_export_bundle`、`kb_import_bundle`
  - 只读资源：`persona://l0/{mode}`、`memory://mental-models/{slug}`、`memory://dreams/latest-diary`、`memory://graveyard/active`、`kb://categories`、`kb://records/{code}`

### 4.2 轨道 B：多协议透明反向代理网关
- **协议入口**：`POST /v1/chat/completions`、`POST /v1/responses`（默认注入 `store: false`，带 `previous_response_id` 时每轮重发 `instructions`）、`POST /anthropic/v1/messages`（均强制 `Origin` 白名单与 16 MiB 请求体上限）。
- **关键控制头**：`Authorization`（上游 Key，由 `credentialRedactor` 脱敏且严禁落盘，保留 `Anthropic-Version`/`Anthropic-Beta` 等公开版本头）、`X-Memory-Api-Key`、`X-Memory-Scope`、`X-Persona-Mode`、`X-Pavo-Force-Work-Mode`、`X-Memory-Bypass: true`（一键无痕零读零写，持久化脱敏指纹并在响应超 2 MiB 截断或中断时置入保底哨兵防后续重放泄露）、`X-Memory-Diagnostics: true`。
- **增量尾段去重、分支感知与工具循环稳定**：剥离自身注入的 `<vitacore_ephemeral>` 块后，基于 NFC 规范化完整 UTF-8 计算链式 SHA-256 哈希；`sessionChain` 沿历史树 `turn_chain_hash` 前缀走查分支起点（兼容滑窗后缀）。`conversation.clean()` 将 Anthropic 纯 `tool_result`、OpenAI `role: "tool"` 与 Responses `function_call_output` 识别为工具回传而非新人类提问，配合按 `(tenant, session, prompt, mode, scopes, workTools, model, turnCount)` 分片的 1,024 条 / 10 分钟 LRU `tailCache`，确保多步工具调用循环中记忆注入逐字节一致且不重复触发召回。
- **零缓冲 SSE TeeStream**：设 `X-Accel-Buffering: no`，逐包即时 Flush 至客户端，响应正文（SSE 与非 SSE 均限 2 MiB 有界采集）在完整闭合后单事务落盘并入队。

---

## 5. 跨模型人格编译器（Cross-Model Persona Compiler）

编译器将 Git 托管的数据驱动 L0 Persona IR（`persona-repo/`，支持任意自定义章节与 1..N 个情境配置）编译为适配五大模型家族（Claude、OpenAI、Gemini、DeepSeek、Qwen）的稳定请求载荷：
1. **6 桶硬性 Token 预算与 Split-Prefix 拓扑**：
   - Bucket 1（Tools，按名称 ASCII 排序不增删）→ Bucket 2（静态 L0 壳 + 纠偏补丁，日期粒度到日）→ Bucket 3（可选静态基底锚点 + 锁定心智模型）→ **Cache Boundary** → Bucket 4（净化历史）→ Bucket 5（本轮瞬态记忆 `<explicit_facts>` / `<subconscious_context>` + 动态 Few-shot + A-Anchor，上限 1,200–1,800 Token）→ Bucket 6（输出预留 ≥ 4,096 Token）。
2. **滞回锁定切档**：显式控制立即切档；自动切档要求新模态置信度连续 2 轮 > 0.78 或强工具边界，防止频繁击穿前缀缓存。
3. **跨模型历史净化器**：切换模型家族时，保留全部 user 消息与最近 1–2 轮 assistant 回复，将更早异构模型长回复替换为 `one_sentence_sum` 中立单句摘要，彻底剥离 `reasoning_content`，并在尾部注入 ~100 Token A-Anchor。
4. **周期性 A-Anchor 防漂移**：每 12–15 轮、每次上下文压缩后首轮、或跨模型切换时单发重锚定。

---

## 6. 记忆生命周期治理与安全防线

1. **异步摄入流水线**：事务脱敏入队 → `SKIP LOCKED` 认领与回环剥离 → **A-MAC <65ms 两级准入过滤**（跳过低熵寒暄）→ 单次联合抽取（代词消解 + ISO-8601 时间锚定 + `one_sentence_sum` + `(importance, arousal)`）→ **墓碑拦截**（哈希 + 向量近义拦截防复活）→ **双时态冲突消解**（无冲突情景与非排他/首次排他事实直接 `verified` 生效，排他事实冲突落入 `candidate + conflict_flag` 待审，不可信工具/运行时来源强制隔离为 `quarantined`）。
2. **夜间三阶段“做梦”（Light → REM → Deep）**：
   - **Light**：扫描交互会话（排除 `cron`/`heartbeat`/`subagent`），近邻去重与更新共现矩阵；
   - **REM**：主题聚类蒸馏 L3 规则/死胡同与心智模型草稿，逐条回查 `conversation_turns` 原文引证核验（无据丢弃）；
   - **Deep**：结构性污点门控硬剔除 `external_untrusted`/`system_runtime`；OpenClaw 六维加权门控（默认 `minScore >= 0.78, minRecall >= 3, minUniqueQueries >= 2`）；心智模型守卫（`maxPriorEntryLossFraction <= 0.25`，失败最多重写 3 次）；执行加权艾宾浩斯遗忘；输出 `DREAMS.md` 人类日记（严禁注入 LLM）与 Unified Diff 停驻 `dream_proposals` 等待人类 `accept / partial_accept / reject / rollback`。
3. **四大工程坑闭环**：
   - 防投毒（Memory Defense + 不可变 Provenance + 污点硬隔离）
   - 防跟踪狂与 MemDrift（`<explicit_facts>` / `<subconscious_context>` 双通道 + `work_*` 域硬剥离 `personal_life`）
   - 防漂移（Git 只读 L0 + 周期 A-Anchor + L3 复现门槛）
   - 防跨模型割裂（Persona IR + 五大家族补丁 + 历史净化器 + 风格指纹回归）

---

## 7. 个人与 Agent 共享知识档案库 (`kb`)

在 L0–L3 自动记忆之上，VitaCore 在同库内提供显式维护的**分类知识档案库 (`internal/kb/`)**，使人类管理员（通过 Web 管理台「知识档案库」页或 `pavo kb` CLI）与外部 Agent（通过 MCP 工具与资源）共享同一份可检索、可关联、可回滚的知识档案：
- **混合档案卡片、动态 Schema 与发号器**：`kb_categories` 预置 6 类默认前缀（`TECH`/`PROJ`/`SOP`/`EVNT`/`PERS`/`NOTE`）并支持自定义扩展、分类级 `field_schema` 表单模板与 `agent_write_policy`（`direct` / `pending_review`）；`kb_records` 同时承载状态/作用域/标签/JSONB 元数据、Markdown 正文与 `kb_record_entries` 时间线追加日志。
- **渐进式多模式检索与域隔离**：`kb_search` 默认仅返回轻量索引卡与 `snippet`（节省 Agent 上下文），支持目录浏览、编号直达、词法（`STORED` `fts_tsv` + `pg_trgm` + 子串）、`halfvec(1024)` 语义检索、RRF 混合检索与 JSONB `@>` 属性过滤；向量不可用时自动降级词法，并继承 `MemDrift` 与 `Memory Defense` 密钥脱敏。
- **治理闭环与可移植性**：支持 `kb_write_proposals` 写入提案审阅、软删除回收站（`deleted_at`）恢复与清除、分类合并重编号及 `kb_code_aliases` 旧编号重定向、全量不可变版本 Unified Diff 与无损 `N+1` 回滚、`kb_record_links` 双向关联图谱，以及 JSON/Markdown 批量导入导出。
- 详细表结构、MCP 契约与 CLI/Web 用法见 [KNOWLEDGE_BASE.md](KNOWLEDGE_BASE.md)。

---

## 8. 完整系统清单与安全持久化设计（Schema `0001–0010`）

### 8.1 代码模块全景

| 模块路径 | 核心职责 |
| :--- | :--- |
| `cmd/pavo/` | 单 Go 二进制 CLI（15 个顶层子命令：`serve`、`worker`、`mcp-stdio`、`doctor`、`hook`、`sync`、`export-persona`、`recall`、`ingest`、`reembed`、`facts`、`graveyard`、`dream`、`forget`、`kb`） |
| `internal/core/` | 零外部依赖领域模型、契约接口、`ResolveEffectiveScopes` 域策略、模型家族识别与 Token 估算 |
| `internal/config/` & `internal/app/` | 多路径配置发现（`$PAVO_CONFIG` → `./.env` → `~/.config/pavo/env`）、依赖装配、`DegradedDB` 显式状态、`/healthz`、人类专属 `/admin/api/*` 与 `/admin/` 托管 |
| `internal/store/` | Goose 迁移（`0001–0010`，28 张 PG18 核心表）、`sqlc` 类型安全查询、事务与 `uuidv7()` 双时态约束 |
| `internal/persona/` | Git IR 同步（`os.OpenRoot`）、数据驱动自定义章节与 1..N 情境、人类编辑器写入+本地 Commit+热同步、`PersonaOverview` 动态摘要与 6 桶编译器 |
| `internal/proxy/` | OpenAI Chat/Responses + Anthropic Messages 透明代理、SSE TeeStream、历史净化、`bypassTracker` 与有界采集 |
| `internal/mcp/` | 无状态 `/mcp`、有状态 `/mcp/legacy`、32 个工具（含 `update_memory`、中文文档目录与热覆写）、6 个资源/模板、服务端默认情境/`X-Pavo-Mode` 解析与 `stdio` |
| `internal/internalapi/` | 受鉴权与 `Origin` 白名单保护的 `/internal/recall`（16 槽 + 200ms）与 `/internal/ingest`（并发槽 + 5s）轻量钩子端点 |
| `internal/memory/` | Memory Defense 密钥脱敏、A-MAC 过滤、四路混合 RRF 召回、L1 候选审阅、词法 Profile、`Reembed`、`forgetSession` 级联清理 |
| `internal/kb/` | 个人与 Agent 共享知识档案库：分类动态 Schema、发号器与重定向、渐进式检索、时间线日志、8 路径安全阀、图谱、diff/回滚与导入导出 |
| `internal/dream/` | Light → REM → Deep 三阶段离线做梦引擎、nil-pool 降级防护、结构性污点/OpenClaw 门控、单事务快照回滚与 `evidence_*` 血缘追踪 |
| `integrations/` & `web/` | Antigravity / Claude Code / Codex Hooks 与归档冷同步脚本；Vite + React 19 + TypeScript 7 房间个人管理台 |
| `internal/e2e/` | 端到端集成测试与仓库卫生门禁（`hygiene_test.go`） |

### 8.2 PostgreSQL 18 迁移与核心表组

1. **L0 人格投影与补丁（只读副本）**：`persona_revisions`、`style_anchors`、`model_calibration_patches`（`0001`）。
2. **对话、情景与跨模型代理状态**：`conversation_turns`、`memory_episodes`（`0001`, `0002`, `0004`）、`proxy_bypass_fingerprints`（`0008`，仅存 SHA-256 指纹与截断哨兵）。
3. **L1 双时态图谱与心智模型**：`kg_predicate_registry`、`kg_entities`、`kg_entity_aliases`、`kg_entity_cooccurrences`、`kg_edges`、`mental_models`（`0001–0004`, `0008` 补充 `evidence_session_ids` / `evidence_turn_ids`）。
4. **L3 规则、墓地、墓碑与遗忘**：`experience_rules`、`memory_tombstones`、`forgotten_sessions`、`memory_edit_proposals`（`0001`, `0003`）。
5. **异步队列、离线做梦与审计**：`memory_jobs`、`dream_runs`、`dream_proposals`（`0008` 补充直接血缘列）、`retrieval_audit_logs`（`0001`, `0003`, `0004`）。
6. **分类知识档案库 (`kb`)**：`kb_categories`、`kb_records`、`kb_record_versions`、`kb_record_entries`、`kb_write_proposals`、`kb_code_aliases`、`kb_record_links`（`0005–0007`）。
7. **人类管理员运行期配置**：`mcp_tool_overrides`（`0009`，MCP 工具描述与 `ServerOptions.Instructions` 覆盖）、`runtime_settings`（`0010`，服务端激活默认情境 `active_default_mode`）。

### 8.3 纵深安全边界设计

- **双级认证与监听保护**：非回环监听无 `PAVO_MEMORY_API_KEY` 启动即 `fail-closed`；`PAVO_ADMIN_API_KEY`（`user_explicit` 人类管理员）与 `PAVO_MEMORY_API_KEY`（`assistant_derived` Agent）严格分权。`/mcp/legacy` 在 HTTP 层绑定会话主体的同时，通过 `AddReceivingMiddleware` 每次分发从请求头实时重算权限等级与工作模式。
- **全链路 MemDrift 强工作模式隔离**：满足 `work_*` / `isolation_policy: work_isolated` 模态、工具声明检测、请求头 `X-Pavo-Force-Work-Mode: true` 或环境变量 `PAVO_FORCE_WORK_MODE=true` 之一时，调用方不可降级；强制屏蔽 `personal_life` / `diary` 域的记忆召回、MCP 心智模型与墓地资源、`dream_inspect`/`latest-diary` 入口，以及 KB 搜索、图谱、提案、全 7 类写回执与版本历史快照（按每版自身 `scope_domain` 在同一 `REPEATABLE READ` 快照内过滤）。
- **KB 8 路径安全阀**：`create`（含 `related_codes` 目标分类联动）、`update`、`append`、`rollback`、`delete`（含 `pending_review` 提案暂存）、`restore`、`manage_links`、`delete_category` 全部纳入权限与分类策略校验，受保护 `rollback` 暂存回执绝不泄露出目标正文。
- **信任定级、幻觉拦截与遗忘血缘闭环**：无排他冲突的 `assistant_derived` / Worker 抽取默认 `verified` 直接可用，排他事实冲突自动进入 `candidate`；模型可通过 `update_memory` 在对话中直接自纠 L1/L2 记忆；`external_tool_untrusted` / `system_runtime` 来源始终隔离为 `quarantined`；`forgetSession` 同事务删除受影响 `mental_models` 并脱敏/置空 `dream_proposals` 与 `dream_runs` 快照；降级无库启动（`AllowDegradedDB`）下 Dream 全入口返回明确不可用错误，绝不击穿代理进程。

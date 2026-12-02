# VitaCore (`pavo`) 系统总体架构与详细功能设计

## 1. 设计目标与五条工程铁律

**VitaCore** 的核心架构命题是反转传统对话系统的主从关系：**长期记忆、双时态关系图谱、避坑经验与不可变人格宪法是 Agent 的本体；底层大语言模型（Claude、GPT、Gemini、DeepSeek、Qwen 及本地模型）仅是可热插拔的无状态推理引擎（CPU）。**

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
| **L0 核心人格层** | 去人称 Persona IR、人类不可变铁律、情境切档配置、基底语料锚点 | Git 仓库 + PG 只读投影快照 | 仅人类 Git Commit/PR（容器 `:ro` 挂载） | Git SHA 版本化，永不衰减（权重恒为 1.0） | 静态前缀区（Bucket 2 + 3，强缓存） |
| **L1 双时态图谱与心智模型** | 规范实体、别名、共现矩阵、双时态事实边、活体 Markdown 心智模型页 | PostgreSQL 18（`kg_*` + `mental_models`） | 异步抽取写 `candidate`，高信任校验或做梦审阅晋升 `verified` | 双时态（`valid_period` + `system_period`，开放上界为 `NULL`）；有效期内不衰减 | 静态心智模型（Bucket 3）+ 动态事实（Bucket 5） |
| **L2 情景记忆流** | 不可变原始对话证据 + 主题化自包含情景摘要 | PostgreSQL 18（`conversation_turns` + `memory_episodes`） | 网关短事务落盘原始轮次；异步 Worker 经 A-MAC 过滤后提炼情景 | 单时态发生时间 + 加权艾宾浩斯遗忘（四态生命周期） | 动态尾部（Bucket 5 `<explicit_facts>` / `<subconscious_context>`） |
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
- **端点**：`POST /mcp`（MCP 2026-07-28 无状态 Streamable HTTP）、`/mcp/legacy`（2025-11-25 有状态兼容）、`pavo mcp-stdio`（本地终端工具直连）。
- **安全**：`Origin` 头校验防 DNS 重绑定（403）；路由头（`Mcp-Method`/`Mcp-Name`/`Mcp-Param-*`）与 JSON-RPC Body 一致性校验（400 / `-32020`）；个人记忆响应严禁 `cacheScope: "public"`；所有写入作者身份由服务端认证令牌强制签章。
- **工具与资源集（零 L0 写权限，共 32 工具 + 6 资源/模板）**：
  - 记忆与人格只读工具：`bootstrap_session`、`memory_briefing`、`recall_memory`、`query_graph`、`check_dead_ends`、`get_persona_context`、`dream_inspect`
  - 记忆受控写/任务工具：`commit_memory`、`record_insight`（默认 `agent_inferred`）、`propose_memory_edit`、`memory_forget`（同步写墓碑）、`dream_trigger`（异步 Task）、`dream_decide`（人工审阅）、`reflect_synthesis`（显式低配额慢反思）
  - 知识档案库工具（18 个）：`kb_list_categories`、`kb_upsert_category`、`kb_delete_category`、`kb_search`、`kb_get_record`、`kb_create_record`、`kb_update_record`、`kb_append_entry`、`kb_delete_record`、`kb_restore_record`、`kb_list_proposals`、`kb_review_proposal`、`kb_record_history`、`kb_rollback_record`、`kb_manage_links`、`kb_link_graph`、`kb_export_bundle`、`kb_import_bundle`
  - 只读资源：`persona://l0/{mode}`、`memory://mental-models/{slug}`、`memory://dreams/latest-diary`、`memory://graveyard/active`、`kb://categories`、`kb://records/{code}`

### 4.2 轨道 B：多协议透明反向代理网关
- **协议入口**：`POST /v1/chat/completions`、`POST /v1/responses`（默认注入 `store: false`，带 `previous_response_id` 时每轮重发 `instructions`）、`POST /anthropic/v1/messages`。
- **关键控制头**：`Authorization`（上游 Key，严禁落盘）、`X-Memory-Api-Key`、`X-Memory-Scope`、`X-Persona-Mode`、`X-Memory-Bypass: true`（一键无痕零读零写）、`X-Memory-Diagnostics: true`。
- **增量尾段去重**：剥离自身注入的 `<vitacore_ephemeral>` 块后，基于 NFC 规范化完整 UTF-8 计算链式 SHA-256 哈希，利用 `ON CONFLICT (tenant_id, turn_chain_hash) DO NOTHING` 仅摄入增量轮次。
- **零缓冲 SSE TeeStream**：设 `X-Accel-Buffering: no`，逐包即时 Flush 至客户端，内存旁路聚合完整正文后单事务落盘并入队。

---

## 5. 跨模型人格编译器（Cross-Model Persona Compiler）

编译器将 Git 托管的去人称 L0 Persona IR（`persona-repo/`）编译为适配五大模型家族（Claude、OpenAI、Gemini、DeepSeek、Qwen）的稳定请求载荷：
1. **6 桶硬性 Token 预算与 Split-Prefix 拓扑**：
   - Bucket 1（Tools，ASCII 排序不增删）→ Bucket 2（静态 L0 壳 + 纠偏补丁，日期粒度到日）→ Bucket 3（3 组静态基底 Voice-DNA 锚点 + 锁定心智模型）→ **Cache Boundary** → Bucket 4（净化历史）→ Bucket 5（本轮瞬态记忆 `<explicit_facts>` / `<subconscious_context>` + 动态 Few-shot + A-Anchor，上限 1,200–1,800 Token）→ Bucket 6（输出预留 ≥ 4,096 Token）。
2. **滞回锁定切档**：显式控制立即切档；自动切档要求新模态置信度连续 2 轮 > 0.78 或强工具边界，防止频繁击穿前缀缓存。
3. **跨模型历史净化器**：切换模型家族时，保留全部 user 消息与最近 1–2 轮 assistant 回复，将更早异构模型长回复替换为 `one_sentence_sum` 中立单句摘要，彻底剥离 `reasoning_content`，并在尾部注入 ~100 Token A-Anchor。
4. **周期性 A-Anchor 防漂移**：每 12–15 轮、每次上下文压缩后首轮、或跨模型切换时单发重锚定。

---

## 6. 记忆生命周期治理与安全防线

1. **异步摄入流水线**：事务脱敏入队 → `SKIP LOCKED` 认领与回环剥离 → **A-MAC <65ms 两级准入过滤**（跳过低熵寒暄）→ 单次联合抽取（代词消解 + ISO-8601 时间锚定 + `one_sentence_sum` + `(importance, arousal)`）→ **墓碑拦截**（哈希 + 向量近义拦截防复活）→ **双时态冲突消解**（高信任显式单调更新执行非破坏性截断，隐式冲突或低信任来源落入 `candidate + conflict_flag` 待审）。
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
- 详细表结构、MCP 契约与 CLI 用法见 [KNOWLEDGE_BASE.md](KNOWLEDGE_BASE.md)，后续 P2/P3 演进参考见 [KB_ROADMAP.md](KB_ROADMAP.md)。

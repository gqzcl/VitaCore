# VitaCore (`pavo`) 系统总体架构与详细功能设计

[假面管理](MASKS.md) 通过 runtime_settings 保存身份与绑定，mask_spaces 登记主人与来源假面，mask_lessons 记录额外提炼的审核结果。QQ 私聊沿用主租户的个人记忆、抽取和召回链路。mask_autobiography_sources 按来源会话匹配提炼素材，桌面个人记忆不会因共享而进入 QQ 提炼队列。

## 1. 设计目标与五条工程铁律

**VitaCore** 的核心架构命题是反转传统对话系统的主从关系：**长期记忆、双时态关系图谱、避坑经验与不可变人格宪法是 Agent 的本体；底层大语言模型（Claude、GPT、Gemini、DeepSeek、Qwen 及本地模型）仅是可热插拔的无状态推理引擎（CPU）。**

在这个模型本体中，系统进一步确立**「记忆归属于模型（Agent-Owned Memory），L0 人格宪法归属于人类（Human-Owned L0）」**的权责分工：
- **L0 人格与不可变铁律归属人类**：托管于只读 Git 仓库（`persona-repo/`），任何模型、MCP 工具与后台 Worker 均无写权限。
- **L1/L2 记忆归属模型自主维护**：尽量减少人工事前审批打扰。模型写入的无冲突记忆默认直接生效（`verified`）并在后续对话中立即可召回；当用户在对话中改变偏好或纠正过时事实时（如从“喜欢喝咖啡”变为“不喜欢喝咖啡”），模型可通过 `update_memory` 直接自纠更新或以双时态方式非破坏性取代旧事实（不写阻塞性墓碑）。仅当被动写入触发**排他事实冲突**或来源属于**不可信外部工具/运行时**（`external_tool_untrusted` / `system_runtime`）时，才进入 `candidate` / `quarantined` 缓冲区。Web 管理台提供「记忆流水」与「待审队列」作为事后观察、快速改删与冲突裁决面板。

全系统确立五条不可妥协的工程铁律：
1. **证据优先于信念（Evidence Before Belief）与范围优先于排序（Scope Before Ranking）**：原始对话证据以不可变日志落盘；所有召回必须在向量/词法打分前完成租户、情境标签、信任态与时间点白名单过滤。
2. **身份与经验解耦（防记忆-身份悖论）**：L0 核心人格与用户不可变铁律托管于只读挂载的 Git 仓库（`persona-repo/`），任何运行期 Agent、MCP 工具与后台 Worker 均无写权限。
3. **前缀稳定优先（Split-Prefix KV-Cache 友好）**：工具定义、静态编译人格与基底语料锚点锁定在 Prompt 缓存断点之前；所有动态召回记忆、动态 Few-shot 与 A-Anchor 统一附着在最新用户消息尾部（Ephemeral Tail），并在下一轮历史归一化时剥离。
4. **热路径零阻塞与 200ms 熔断**：默认读路径零外部 LLM 调用，记忆召回总耗时设置 200ms 硬熔断（故障时自动降级透传静态 L0 壳，绝不吞掉对话）；写路径只在单次短事务内落盘与入队，所有抽取、消歧与做梦全部异步解耦。
5. **下行治理重于上行检索**：通过双时态非破坏性失效、事实级/会话级双墓碑、离线三阶段“做梦”只读 Diff 审阅与死胡同墓地，系统拦截记忆投毒、跟踪狂效应、MemDrift 工具偏置、长会话漂移与跨模型风格割裂。

---

## 2. L0–L3 四层状态模型

| 层级 | 核心职责 | 权威介质 | 写入权限 | 时态与遗忘策略 | 上下文注入槽位 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **L0 核心人格层** | 数据驱动 Persona IR（自定义章节）、人类不可变铁律、统一表达风格、可选锚点 | Git 仓库 + PG 只读投影快照 | 仅人类 Git Commit/PR 或人类专属 `/admin/api/persona`（Agent/MCP/Worker 零写权限） | Git SHA 版本化，永不衰减（权重恒为 1.0） | 静态前缀区（Bucket 2 + 3，强 KV 缓存） |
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
4. **有界图扩散**：记忆召回只读 `upper_inf(system_period)` 切片。递归 CTE 最多两跳，`UNION` 去重，第二跳不返回原点，按边 ID 取最短距离后排名。默认检索当下有效的事实；回溯时两跳都必须与指定窗口重叠。
5. **多路融合排序**：借鉴 [Hindsight 的分路排名与信号合并](https://github.com/hindsightai/hindsight/blob/fe2a6ddba4b05af7a0acced50cc207bcc97ec001/hindsight-api-slim/hindsight_api/engine/search/fusion.py)，在同一个 PG 只读可重复读快照内分路取候选，按 `(kind, id)` 合并，每路只取最佳名次。情景记忆词法、情景记忆向量各取 30，事实词法、事实向量、图谱各取 20。Go 计算 `Σ weight/(60+rank)`，再调制、取前 60、按披露策略和预算打包。向量可用时上述各路权重依次为 0.20、0.35、0.20、0.20、0.25；无向量时事件词法、事实词法、图谱为 0.45、0.25、0.30。分数用于排序，不是事实可信度。BGE-M3 向量通道仅接纳余弦相似度至少 0.45 的候选，词法及图谱路径独立。普通主题检索先装入评分后的情景记忆和事实，时间窗口优先经历。潜意识通道最多 3 条，包含策略降级的显式记忆。流水筛选使用持久化的存储通道。
6. **原生事务队列**：`memory_jobs` 采用 `FOR UPDATE SKIP LOCKED` + `LISTEN/NOTIFY` 唤醒 + `fencing_token` 租约围栏 + 独立 Reaper 超时回收，确保 `conversation_turns` 落盘与入队在同一 ACID 事务内原子完成。
7. **按时间回溯**：参考 [Hindsight 的显式窗口优先与相对时间锚点](https://github.com/hindsightai/hindsight/blob/fe2a6ddba4b05af7a0acced50cc207bcc97ec001/hindsight-api-slim/hindsight_api/engine/search/retrieval.py)。先按租户、域、信任、生命周期与时间过滤，再做各路排名。L2 用 `occurred_at`（对话源轮时间或手动写入时间），L1 用 `valid_period` 相交，不把写入时间当事实有效期。主题回溯保留重要性调制，取消以当前访问时间计算的遗忘衰减；无主题时间线只取最近 30 条事件，按发生时间倒序。两者都不混入无日期的规则与心智模型；主题查询可另取当前死胡同警告。不是数据库历史快照，已遗忘、失信或被系统修正撤销的内容不会因时间回溯而恢复。

---

## 4. 统一接入层

### 4.1 MCP Server（无状态 2026-07-28 + 向下兼容）
- [MCP 审计日志](MCP_AUDIT.md)在鉴权后的 `tools/call` 中间件捕获请求、分组路由、耗时及实际结果。HTTP 与 stdio 共用 `internal/mcpaudit` 异步写入器，独立私有 JSONL 按大小轮转，默认关闭。日志没有记忆召回入口。
- **端点**：`POST /mcp`（MCP 2026-07-28 无状态 Streamable HTTP）、`/mcp/legacy`（2025-11-25 有状态兼容）、`pavo mcp-stdio`（本地终端工具直连，默认 `--trust agent` ）。
- **Agent 易用性与安全**：
  - `ServerOptions.Instructions` 内置触发指南（支持通过 `/admin/api/mcp-tools` 覆盖为 PG18 `mcp_tool_overrides` 持久化文案并在新 `initialize`、`server/discover` 和 `tools/list` 请求热生效），`tool_docs.go` 为 50 个原工具及 4 个精简入口提供人类可读中文功能说明与权限边界标注；工具通过单个 `content` 文本块呈现结果，供模型阅读。档案批量导出使用完整 JSON，其他工具使用 Markdown 或操作回执。客户端可继续通过 `structuredContent` 读取原有数据结构。
  - 人格与记忆入口统一。管理员可用只读 `GET /admin/api/runtime-status` 检查召回遥测。
  - `bootstrap_session` 是会话初始化工具，默认返回当前人格的人格正文与作用域内的记忆简报，传入可选 `model_id` 时按家族校准。原始编译壳可通过 `persona://l0/current` 查看。简报和档案索引在 200 ms 共享预算内独立标记降级。
  - 见 [Agent 接入指南](MCP_AGENT.md)。`catalog.go` 从原工具的类型和显式白名单生成精简定义与预检规则。`workflows.go` 按任务组织操作、关联前置步骤和核验方式，路由仍以 `agentActions` 为准。`routing.go` 在鉴权后按目录返回定义，分组请求校验成功后复用 SDK 的原处理器。普通 Agent 默认 13 个直接工具（含 `memory_fs`）加指南和 3 个分组，共 17 个入口；完整目录 46 项，管理员 50 项。纯管理操作不进入分组，仍有 `requireAdmin` 校验。人类日记的资源和结构化正文均需管理员身份。
  - `Origin` 头白名单校验防 DNS 重绑定（403）；路由头与 JSON-RPC Body 一致性校验（400 / `-32020`）；`/mcp/legacy` 会话绑定首次建连主体并通过 `AddReceivingMiddleware` 逐包重算鉴权等级；`commit_memory`/`record_insight`/`update_memory` 的 L0 防护仅作用于目标字段（不误伤正文讨论 “L0 cache”）。
  - [Codex 远程采集](REMOTE_CAPTURE.md) 与普通模型写入共用 HTTPS `/mcp`。客户端在 `tools/call` 的 `params._meta` 设置 `io.vitacore/codex-capture`（值为 `work` 或 `personal_life`），先用 `bootstrap_session` 做无正文策略探测，同名结果元数据须为 true。投递前再次探测，`commit_memory` 处理时再校验 Agent 身份、域与角色配对。此标记只收紧限制，不能授予权限。无额外路由或数据库变更。
- **工具、资源与 Skills 扩展（零 L0 写权限，完整目录 48 工具 + 8 资源/模板 + `io.modelcontextprotocol/skills`）**：
  - 无采集器时由客户端模型在答复前主动选择写入。默认指令与启动正文都提供[写入规则](MCP_AGENT.md#网页和移动端没有采集器时)。启动返回随机 `fallback_session_id`，只作缺少宿主会话编号时的归组建议，不建服务端会话、不写记忆、不改静态人格。记忆默认跨标签检索。
  - 记忆与人格只读工具：`bootstrap_session`、`memory_briefing`、`recall_memory`、`memory_fs`、`query_graph`、`check_dead_ends`、`dream_list_pending`、`dream_inspect`、`maintenance_status`
  - 记忆受控写/自纠/任务工具：`commit_memory`、`record_insight`（无排他冲突默认直接 `verified` 生效，排他冲突自动暂存为 `candidate` 并返回冲突边提示）、`update_memory`（模型在对话中直接修改情景或非破坏性双时态取代 L1 事实边，不产生阻断墓碑）、`propose_memory_edit`、`memory_forget`（同步写墓碑并级联清理 Dream/心智模型）、`dream_trigger`（异步 Task）、`dream_decide`（普通 Agent 可审批本租户梦境，使用原事务与回滚快照）、`reflect_synthesis`（显式低配额慢反思）
  - 知识档案库工具（18 个）：`kb_list_categories`、`kb_upsert_category`、`kb_delete_category`、`kb_search`、`kb_get_record`、`kb_create_record`、`kb_update_record`、`kb_append_entry`、`kb_delete_record`、`kb_restore_record`、`kb_list_proposals`、`kb_review_proposal`、`kb_record_history`、`kb_rollback_record`、`kb_manage_links`、`kb_link_graph`、`kb_export_bundle`、`kb_import_bundle`
  - 只读资源与模板：`persona://l0/current`、`memory://mental-models/{slug}`、`memory://dreams/latest-diary`、`memory://graveyard/active`、`kb://categories`、`kb://records/{code}`、`skill://{+path}`、`vitacore://fs/{+path}`
  - **Skills over MCP（SEP-2640 Beta）**：`skills.go` 声明 `io.modelcontextprotocol/skills`（`directoryRead: true`），实现 `skills/list`、`skills/get` 与 `resources/directory/read`，内嵌 3 份 VitaCore 工作流技能（带完整 SHA-256 摘要清单与 `references/` 文档），并可选从人类只读目录 `PAVO_SKILLS_DIR` 安全加载并按元数据指纹自动热更新扩展技能。精简目录的 `vitacore_guide` 只从内嵌文件表读取技能正文和列出的 Markdown 参考文件。外部目录及同名覆盖仅走原生扩展与资源接口。

---

## 5. 跨模型人格编译器（Cross-Model Persona Compiler）

编译器将 Git 托管的数据驱动 L0 Persona IR（`persona-repo/`，支持任意自定义章节与 统一表达风格）编译为适配五大模型家族（Claude、OpenAI、Gemini、DeepSeek、Qwen）的稳定请求载荷：
1. **6 桶硬性 Token 预算与 Split-Prefix 拓扑**：
   - Bucket 1（Tools，按名称 ASCII 排序不增删）→ Bucket 2（静态 L0 壳 + 纠偏补丁，日期粒度到日）→ Bucket 3（可选静态基底锚点 + 锁定心智模型）→ **Cache Boundary** → Bucket 4（净化历史）→ Bucket 5（本轮瞬态记忆 `<explicit_facts>` / `<subconscious_context>` + 动态 Few-shot + A-Anchor，上限 1,200–1,800 Token）→ Bucket 6（输出预留 ≥ 4,096 Token）。
2. **统一表达**。所有连接读取同一份 L0。人类维护的 `modes.yaml` 中的默认条目仅提供静态语气和示例来源，标签不影响访问权限。
3. **跨模型历史净化器**：切换模型家族时，保留全部 user 消息与最近 1–2 轮 assistant 回复，将更早异构模型长回复替换为 `one_sentence_sum` 中立单句摘要，彻底剥离 `reasoning_content`，并在尾部附一条同情境提醒。
4. **周期性 A-Anchor 防漂移**：每 12 轮、每次上下文压缩后首轮或跨模型切换时，用当前人格的 `reminder` 提醒一次。旧版没有提醒字段时回退到当前人格的 `style_directive`。
5. **同一份人格正文** · 快照加载时生成完整、精简两份正文。MCP 和导出共用渲染函数。精简版保留身份、性格底色、关系、语感、本情境和全部规则，不插入对话示例。模型补丁按家族和大小写不敏感的模型名匹配，支持尾部 `%` 或 `*`。优先级数值越小越优先，同级优先精确名称，再选更长前缀。模型别名未命中时回退到该家族最宽的通配补丁。
6. **示例选择** · `style_anchors.yaml` 的 `static_limits` 可按模型家族指定 0 至 4 条静态示例。随附配置为 `{default: 0, gemini: 3}`。只选本情境示例，缺少时不借用其他情境。旧配置未指定时普通模型最多 1 条，Gemini 最多 3 条。另有非静态示例时，按主题选首条预算内的匹配项。

---

## 6. 记忆生命周期治理与安全防线

1. **异步摄入流水线**：事务脱敏入队 → `SKIP LOCKED` 认领与回环剥离 → **A-MAC <65ms 两级准入过滤**（跳过低熵寒暄）→ 联合抽取与按需复核（代词消解 + ISO-8601 时间锚定 + `one_sentence_sum` + `(importance, arousal)`）→ **墓碑拦截**（哈希 + 向量近义拦截防复活）→ **双时态冲突消解**（无冲突情景与非排他/首次排他事实直接 `verified` 生效，排他事实冲突落入 `candidate + conflict_flag` 待审，不可信工具/运行时来源强制隔离为 `quarantined`）。
   - 首轮判断整轮内容，用户简短同意后实际交付的结果也可成为经历。仅当规则初筛未放行或抽取模型明确跳过时，Worker 才检查 `work` / `project` 中一问一答的交互轮次。助手答复命中完成、提交或验证等信号后，启用的抽取模型最多再复核一次，限时 10 秒。
   - 复核的近期对话只取同租户、会话、域和渠道近两小时最多三条更早的用户提问，每条脱敏后最多 320 字，仅用于辨认主题。模型必须选择本轮助手答复中的候选证据。缺少证据、复核失败或模型关闭时沿用原跳过决定。
   - 复核结果按本轮两条来源记录保存为助手报告的经历，沿用墓碑拦截、事务和会话遗忘规则。不会从复核创建用户事实、偏好、档案或额外的记忆副本。不会自动重跑历史任务。
   - 检索工作和项目经历时，中文问句中的多词英文名称也可完整匹配原文，避免长摘要稀释整句相似度。仍按原问句检查是否提及该经历，并沿用域与时间过滤。
2. **夜间三阶段“做梦”（Light → REM → Deep）**：
   - **Light**：扫描交互会话（排除 `cron`/`heartbeat`/`subagent`），近邻去重与更新共现矩阵；
   - **REM**：动态复用管理页「记忆抽取」配置的 LLM（`runtime_settings` `extraction.v1`，不再读 `PAVO_DREAM_*` 环境变量）：事务外按域分批读取当天的干净输入（对话轮次、情景记忆、经历、事实边与已有模型索引）并脱敏后归纳生成精炼心智模型提案（支持审核时校验引用与遗忘级联擦除），同时保留 L3 规则/死胡同与 L1 候选边原文引证核验（未配置 LLM 时回退本地模板）；
   - **Deep**：结构性污点门控硬剔除 `external_untrusted`/`system_runtime`；OpenClaw 六维加权门控（默认 `minScore >= 0.78, minRecall >= 3, minUniqueQueries >= 2`）；心智模型守卫（`maxPriorEntryLossFraction <= 0.25`，失败最多重写 3 次）；执行加权艾宾浩斯遗忘；输出 `DREAMS.md` 人类日记（严禁注入 LLM）与 Unified Diff 停驻 `dream_proposals` 供管理员或受托 Agent 选择 `accept / partial_accept / reject`，回滚另走管理流程。
   - **管理员预览**由 `web/src/atlas/Dreams.tsx` 根据 `dream_inspect` 的结构化结果生成。心智模型展示 `after_state.title` 和 `markdown_content`，引文与旧版分列。已有经验规则验证时保留原文，事实和情景的正文取自 `before_state`。审阅只针对本轮 `pending` 项，`partial_accept` 将排除项标为 `rejected`。服务端仍在事务内重新校验证据与快照，界面预览不写入记忆。
   - **QQ 对话分组**按受信会话格式提取假面、插件与空间，去掉单次事件摘要。每组单独调用 REM，排除其他组和混合来源的已有页面。使用同组唯一的用户原话作为引文，保存对应轮次与上文血缘。新主题以来源摘要区分，同域各组轮流取提案，合计最多 3 条。无 LLM 时的观察、规则分组和独立摘要也区分来源。详见 [假面](MASKS.md)。
   - **心智模型管理**仅通过管理员通道 `/admin/api/mental-models` 访问。GET 支持 `tenant_id`、`mode`、`dream_run_id`，返回 `items`，含当前页面、`masks`、来源梦境和降序 `history`。PUT 接收 `model_page_id`、`expected_version` 以及要修改的 `title`、`markdown_content` 或 `is_pinned_briefing`。读写取当前与请求情境可见域的交集。版本过期或墓碑阻止写入时返回 409。迁移 0020 按仍存在的页面 ID 与实际采纳快照回填来源。审批、手动修改和回滚与版本表在同一事务内完成。来源遗忘删除页面时级联删除历史。
3. **四大工程坑闭环**：
   - 防投毒（Memory Defense + 不可变 Provenance + 污点硬隔离）
   - 按提及策略分配 `<explicit_facts>` 与 `<subconscious_context>` 双通道
   - 防漂移（Git 只读 L0 + 周期 A-Anchor + L3 复现门槛）
   - 防跨模型割裂（Persona IR + 五大家族补丁 + 历史净化器 + 风格指纹回归）

---

### 后台模型的只读上下文

抽取、成果复核、Dream REM 在调用已启用的模型前，通过进程内的 `BackgroundReader` 读取 VitaCore。网关和 Worker 可独立重启。每次读取都重新解析租户当前激活的 L0 版本。未同步人格时沿用启动时的仓库快照。后台没有修改 L0或裁决提案的工具。模型只收到业务文本，无法指定租户、域、工具名或凭据。

- Worker 根据来源限定单域。来源不允许的材料不能通过此入口发给模型。先校验范围再排序，沿用 MCP 的混合召回、显式披露、失效和纠正过滤。后台读取不会增加用户召回计数或改变遗忘权重。
- 静态前缀使用模型对应的精简人格与任务说明。用户消息尾部的 `<vitacore_ephemeral>` 最多约 1,500 token，包含脱敏后的显式记忆、经历、规则、失败经验及心智模型。静默线索、密匣、待审内容、梦境日记不作为背景。REM 排除当日输入中已选中的同 ID 记忆。QQ 假面批次只读取精简人格，不注入全域动态背景或允许二次检索。
- 首轮自动按主题检索。需要消歧时，模型可单独返回 `{"recall_query":"主题短语"}`。服务端仅使用查询文本，最多 160 字，重新校验权限，替换旧背景后再请求一次最终 JSON。补查允许取一份匹配同域和当前版本的档案摘要。每次读取限时 200 ms，召回失败可只带人格。权限无法确认时不发送该域的请求。测试抽取仍使用虚构数据，日记润色只发送分类计数。
- 旧背景只供理解和查重。事实仍须匹配本轮用户原文，复核须选本轮答复中的候选行。REM 的每个提案至少要有一条能在所引当日材料中逐字找到的引文。旧背景没有可引用的编号。自然语言归纳仍需人审。
- REM 在暂存和审批时都核验事实边。主动写入且没有来源轮次的边，须在提案已列明的同租户、同域、同会话中找到内容与信任来源一致、仍生效且可主动提及的独立情景记忆。带轮次的边仍逐一核验原始轮次。此路径仅适用于 LLM 归纳的心智模型，不能用来晋升图谱或规则。

### 6.1 跨会话观察、时间关系与显式反思

- `internal/insight` 是本地确定性分析器，不向推理服务发送原文。在线观察只用打包后的显式事件，按域和会话分组，识别重复句、不同情境下的相同做法和相同结果。最多四条，每条最多引用六个会话，计入剩余预算，动态尾部只保留证据仍可见的观察。没有额外的在线数据库读取。REM 对同主题且逐字核验的用户原话做相同归纳，提案中记录源轮 ID；仍须人类审批，支持原有回滚。
- `reflect_synthesis` 是独立的慢路径，限时两秒、最多三轮，每轮最多新增八条、原文共约 3000 估算 token。先找主题字面匹配，再以证据为锚点，沿同域图谱、同会话 24 小时邻域与因果短语扩展，最后找反例和同一主体谓词的历史版本。每轮只接纳显式、已验证或已佐证、符合提及策略的记录。候选冲突仅作待裁决提示，候选正文不进证据包。
- `before` 表示事件先后，`value_changed` 表示排他事实在不相交有效期内取值不同。`reported_cause` 与 `denied_cause` 是记录中的陈述，并非独立证实。中英文显式句式如「因为…，所以…」「…导致…」「… caused …」可形成按需关系；匹配中间节点得到的两段路径仅标为 `possible_chain`。不从共现推因果，不把推测链写进 L1。规则不覆盖任意改写，未检出冲突不等于证据完整。
- 只读反思使用可重复读快照，不增加召回计数。可写模式在租户写锁下执行，返回 `staged_proposal_id` 仅表示暂存。更新或遗忘所引用的事件、事实、会话时，同事务撤销并脱敏关联反思草稿。在线观察和因果关系随来源重新计算，不另外维护副本。

- 管理员在「记忆库 → 待审核」采纳复盘时，服务在同一租户写锁和事务内重新检索，核对证据 ID、顺序、分歧与综合原文。通过后仅新增独立的非置顶模型 `reflection-{proposal_id}`，不覆盖已有模型。更正、遗忘或在管理页撤回来源时，关联草稿脱敏，已采纳的对应模型也一并移除。操作入口见[管理页说明](../web/README.md#回忆与复盘)。

## 7. 个人与 Agent 共享知识档案库 (`kb`)

在 L0–L3 自动记忆之上，VitaCore 在同库内提供显式维护的**分类知识档案库 (`internal/kb/`)**，使人类管理员（通过 Web 管理台「知识档案库」页或 `pavo kb` CLI）与外部 Agent（通过 MCP 工具与资源）共享同一份可检索、可关联、可回滚的知识档案：
- **混合档案卡片、动态 Schema 与发号器**：`kb_categories` 预置 6 类默认前缀（`TECH`/`PROJ`/`SOP`/`EVNT`/`PERS`/`NOTE`）并支持自定义扩展、分类级 `field_schema` 表单模板与 `agent_write_policy`（`direct` / `pending_review`）；`kb_records` 同时承载状态/作用域/标签/JSONB 元数据、Markdown 正文与 `kb_record_entries` 时间线追加日志。
- **渐进式多模式检索与标签筛选**：`kb_search` 默认仅返回轻量索引卡与 `snippet`（节省 Agent 上下文），支持目录浏览、编号直达、词法（`STORED` `fts_tsv` + `pg_trgm` + 子串）、`halfvec(1024)` 语义检索、RRF 混合检索与 JSONB `@>` 属性过滤；向量不可用时自动降级词法，并继承标签筛选与 `Memory Defense` 密钥脱敏。
- **治理闭环与可移植性**：支持 `kb_write_proposals` 写入提案审阅、软删除回收站（`deleted_at`）恢复与清除、分类合并重编号及 `kb_code_aliases` 旧编号重定向、全量不可变版本 Unified Diff 与无损 `N+1` 回滚、`kb_record_links` 双向关联图谱，以及 JSON/Markdown 批量导入导出。
- 详细表结构、MCP 契约与 CLI/Web 用法见 [KNOWLEDGE_BASE.md](KNOWLEDGE_BASE.md)。

---

## 8. 完整系统清单与安全持久化设计（Schema `0001–0010`）

### 8.1 代码模块全景

| 模块路径 | 核心职责 |
| :--- | :--- |
| `cmd/pavo/` | 单 Go 二进制 CLI（16 个顶层子命令：`serve`、`oauth`、`worker`、`mcp-stdio`、`doctor`、`hook`、`sync`、`export-persona`、`recall`、`ingest`、`reembed`、`facts`、`graveyard`、`dream`、`forget`、`kb`、`fs`） |
| `internal/core/` | 零外部依赖领域模型、契约接口、`ResolveEffectiveScopes` 域策略、模型家族识别与 Token 估算 |
| `internal/config/` & `internal/app/` | 多路径配置发现（`$PAVO_CONFIG` → `./.env` → `~/.config/pavo/env`）、依赖装配、`DegradedDB` 显式状态、`/healthz`、人类专属 `/admin/api/*` 与 `/admin/` 托管 |
| `internal/store/` | Goose 迁移（`0001–0010`，28 张 PG18 核心表）、`sqlc` 类型安全查询、事务与 `uuidv7()` 双时态约束 |
| `internal/persona/` | Git IR 同步（`os.OpenRoot`）、数据驱动自定义章节与 统一表达风格、人类编辑器写入+本地 Commit+热同步、`PersonaOverview` 动态摘要与 6 桶编译器 |
| `internal/httpauth/` | HTTP `Origin` 白名单校验与 API Key 常量时间比对公共辅助（`mcp` 与 `internalapi` 复用） |
| `internal/vault/` | [密匣](VAULT.md) 独立网页与同源 API，PG18 vaults、vault_requests、vault_events 与记忆、档案、做梦和向量索引隔离 |
| `internal/codegraph/` | [可选代码图谱](CODEGRAPH.md)。CLI 按提交离线发布，可选 Go SCIP 与 AST 调用点核对。SQLite 按预算输出分页调用边，MCP 可仅返回文本。完整图谱服务或限单个项目主分支的指定 OAuth 客户端按需只读，SQLite 为可重建缓存，查询独立于记忆召回。 |
| `internal/library/` | [收藏室](LIBRARY.md) 仅通过显式 MCP 操作访问，乐观版本控制、按租户去重的文件快照，与记忆流水线隔离 |
| `internal/mcp/` | 无状态 `/mcp`、有状态 `/mcp/legacy`、17 个默认入口、50 个完整工具（含 4 个管理员工具与 `memory_fs`）、8 个资源/模板（含 `vitacore://fs/{+path}`）、`stdio` |
| `internal/vfs/` | 只读虚拟 Markdown 文件系统（`ls` / `read` 按行切片 / `grep` 字面与 RE2 正则），挂载 `/INDEX.md`、`/kb`、`/models`、`/memories`（`daily` / `lessons` / `impressions` / `facts` / `graveyard`）与脱敏交互 `/sessions`；单只读 `REPEATABLE READ` 事务 2s 超时，遵循标签筛选与披露策略 |
| `internal/internalapi/` | 受鉴权与 `Origin` 白名单保护的 `/internal/recall`（16 槽 + 200ms）与 `/internal/ingest`（并发槽 + 5s）轻量钩子端点 |
| `internal/memory/` | Memory Defense 密钥脱敏、A-MAC 过滤、混合 RRF 召回与时间回溯、L1 候选审阅、词法 Profile、`Reembed`、`forgetSession` 级联清理 |
| `internal/kb/` | 个人与 Agent 共享知识档案库：分类动态 Schema、发号器与重定向、渐进式检索、时间线日志、8 路径安全阀、图谱、diff/回滚与导入导出 |
| `internal/dream/` | Light → REM → Deep 三阶段离线做梦引擎、nil-pool 降级防护、结构性污点/OpenClaw 门控、单事务快照回滚与 `evidence_*` 血缘追踪 |
| `integrations/` & `web/` | Antigravity / Claude Code / Codex Hooks 与归档冷同步脚本；Vite + React 19 + TypeScript 个人管理台（按页面加载） |
| `internal/e2e/` | 端到端集成测试与仓库卫生门禁（`hygiene_test.go`） |

#### 管理台数据接口

`web/src/atlas/` 使用同源 `/admin/api/` 与 `/mcp`。以下接口共用网关的管理员鉴权与来源检查，租户由服务端决定。列表支持 `page`（从 1 起）和 `size`（默认 10，最多 50），返回 `items` 与 `has_more`。查询超时为 5 秒。

| 接口（相对 `/admin/api/`） | 用途与限制 |
| --- | --- |
| `GET overview` | 按 `minutes` 指定的当地时间相对 UTC 的分钟偏移计算 14 天每日新增量、总量和记忆情境分布。总览聚合不分页。 |
| `GET sessions` | `scope` 筛选情境，`q` 匹配正文，`id` 读取单个会话的消息。返回当前条件下的 `total`，列表统计会话数，详情统计消息数。列表、详情、总览共用披露范围，只读可见互动中的用户和助手清理后正文。排除已遗忘、擦除、外部工具和系统运行内容。 |
| `GET dreams` | `q` 检索日记、提案和引文，`filter` 筛选批次状态。`queue=review` 只看暂存批次，`queue=history` 排除暂存批次。不指定队列时兼容全量查询。给定 `id` 时查询该轮关系名称和去重保留内容。完整变更通过 `dream_inspect` 获取。 |
| `GET dreams?id=…` | 管理员批次详情包含逐项审核理由 `reason` 与首次驳回时间 `prior_rejection_at`。列表返回 Codex 已审、采纳数和复审标记，可搜索理由。迁移 0023 新增字段，理由经清洗后随裁决提交，遗忘和摘要更正时随提案清除。常规批量入口仍只处理待审批次。 |
| `POST dreams/review` | 仅管理员可提交 `run` 和同批的 1–6 个待审提案 `ids`。在调用已配置的提炼模型前后按租户校验提案，限时 40 秒。模型只读白名单中的文字字段和经清洗的引文，不能调用工具。返回逐条建议与理由，写入仍走 `dream_decide`。 |
| `POST dreams/review-all` | 管理员发送 `{"reviewer":"codex"}`，返回 202 和进度。按租户锁定本次要处理的全部暂存梦境 ID，网关进程内同时只运行一个任务，重复请求返回现有进度。后台按时间顺序逐批执行，关闭页面不影响任务。Codex CLI 使用临时只读会话，禁用工具和搜索，每组最多 6 项，每次调用限时 3 分钟，每批限时 30 分钟。网关按提案限定租户、情境和来源，只读加载相关对话、经历和心智模型。每项允许一次 `lookup`，由网关扩大关联资料范围并重新编号，仅对该子集复核。首次最多 16 条来源，每条 900 字。补查最多 32 条，每条 3000 字，可补充同会话同时刻紧邻提问的助手回复及共享原始对话的记忆和心智模型。降权复算保留值，实体共现核对会话与计数。整批收齐有效裁决后，在事务内加锁复核提案和送审材料，复用梦境裁决逻辑自动采纳或驳回，无需人工确认。空批次直接结束。失败只跳过当前批次。 |
| `GET dreams/review-all?page=1` | 管理员获取最近一次任务的 `running/started_at/total/completed/skipped`（进度按批次统计，已完成含跳过）、实际提交的提案数 `accepted/rejected` 及每页 6 批的 `results`（批次 ID、开始时间、采纳和驳回数、可选的未提交原因）。进度只保留在进程内，重启后需重新发起，已提交裁决随梦境持久化。详见[运行条件与发送范围](../web/README.md#审阅梦境)。 |
| `PUT dreams` | `rollback` 指定梦境批次。要求已配置管理员密钥，经 `RollbackForTenant` 校验所属租户、状态及快照。冲突返回 409。 |
| `GET activity` | `kind=jobs` 查后台任务，可按 `filter` 筛选状态。`tasks` 查梦境任务。`forgotten` 查遗忘时间、情境与类别，省略正文与防重标记。 |
| `GET experience` | 以 `scope`、`filter`、`q` 查询当前经验，按时间倒序返回。 |

`GET memories` 的 `view=episodes|edges|proposals|routing` 支持按视图查询、筛选、`offset` 和 `limit` 分页，未指定视图的调用保留兼容行为。情景记忆的 `last_accessed_at` 取自现有时间列，管理台的 `Retention.tsx` 按 `internal/dream/gates.go` 估算留存变化。读取管理页不会更新访问时间，曲线不触发生命周期变更。时间线支持按情境筛选。假面课业支持分批查询，档案提案通过 `kb_list_proposals` 的 `before_id` 继续翻页。操作入口与审核语义见[管理台指南](../web/README.md)。

管理台的情境、类型、状态和使用方式等枚举筛选用英文逗号分隔，空值表示不限。同一字段取并集，不同字段取交集。档案搜索、关联图和导出也支持多分类。筛选先于分页，不更改租户和原有披露范围。单条记录的编辑字段仍是单值。

「对话记录」与全局搜索共享「原文检索」弹窗。它调用 `memory_fs` 的 `grep`，按原有可见范围逐字检索并分页，前端按类型打开对应阅读页。截断提示沿用 `truncated`。星图仅使用记忆流水的分页记录，连线表示收录顺序。时间线中的修正轨迹只采用当前页完整、无环且没有分叉的 `corrects` 链。

### 8.2 PostgreSQL 18 迁移与核心表组

1. **L0 人格投影与补丁（只读副本）**：`persona_revisions`、`style_anchors`、`model_calibration_patches`（`0001`）。
2. **对话与情景状态**：`conversation_turns`、`memory_episodes`（`0001`, `0002`, `0004`）；迁移 `0008` 保留历史表 `proxy_bypass_fingerprints`（应用层已停止读写，仅保持迁移连续性）。
3. **L1 双时态图谱与心智模型**：`kg_predicate_registry`、`kg_entities`、`kg_entity_aliases`、`kg_entity_cooccurrences`、`kg_edges`、`mental_model_versions`（`0020`）、`mental_models`（`0001–0004`, `0008` 补充 `evidence_session_ids` / `evidence_turn_ids`）。
4. **L3 规则、墓地、墓碑与遗忘**：`experience_rules`、`memory_tombstones`、`forgotten_sessions`、`memory_edit_proposals`（`0001`, `0003`）。
5. **异步队列、离线做梦与审计**：`memory_jobs`、`dream_runs`、`dream_proposals`（`0008` 补充直接血缘列）、`retrieval_audit_logs`（`0001`, `0003`, `0004`）。
6. **分类知识档案库 (`kb`)**：`kb_categories`、`kb_records`、`kb_record_versions`、`kb_record_entries`、`kb_write_proposals`、`kb_code_aliases`、`kb_record_links`（`0005–0007`）。
7. **管理员配置**。工具文案覆盖保存在 `mcp_tool_overrides`。旧的 `active_default_mode` 值和召回历史列保留但不参与运行。

### 8.3 纵深安全边界设计

- **双级认证与监听保护**：非回环监听无 `PAVO_MEMORY_API_KEY` 启动即 `fail-closed`；`PAVO_ADMIN_API_KEY`（`user_explicit` 人类管理员）与 `PAVO_MEMORY_API_KEY`（`assistant_derived` Agent）严格分权。`/mcp/legacy` 在 HTTP 层绑定会话主体的同时，通过 `AddReceivingMiddleware` 每次分发从请求头实时重算权限等级。
- 工作和生活共享同一租户的普通记忆与档案。保留来源和情境标签，默认跨标签检索，显式筛选先于排序。提及策略、受众权限和人工日记仍单独校验。
- **KB 8 路径安全阀**：`create`（含 `related_codes` 目标分类联动）、`update`、`append`、`rollback`、`delete`（含 `pending_review` 提案暂存）、`restore`、`manage_links`、`delete_category` 全部纳入权限与分类策略校验，受保护 `rollback` 暂存回执绝不泄露出目标正文。
- **信任定级、幻觉拦截与遗忘血缘闭环**：无排他冲突的 `assistant_derived` / Worker 抽取默认 `verified` 直接可用，排他事实冲突自动进入 `candidate`；模型可通过 `update_memory` 在对话中直接自纠 L1/L2 记忆；`external_tool_untrusted` / `system_runtime` 来源始终隔离为 `quarantined`；`forgetSession` 同事务删除受影响 `mental_models` 并脱敏/置空 `dream_proposals` 与 `dream_runs` 快照；降级无库启动（`AllowDegradedDB`）下 Dream 全入口返回明确不可用错误，绝不击穿网关进程。

### 经历、经验与当前档案的召回边界

MCP 主动主题查询在时间解析和域过滤后，使用同一租户、有效域及清洗后的查询调用 `RecallArchiveRefs`。只取档案编号、标题、版本和域，不从静默线索扩展查询。档案查询占用原 200ms 内最多 20ms，剩余不足 30ms 时跳过，失败记入 `omitted_diagnostics.archives_unavailable`。引用条目至多占估算内容预算的六分之一。自动注入和历史查询不启用此路径。

经历保留独立的发生时间与记录时间。时间线先按关联深度选择有限节点，再按时间正序展示。仅看经历时关闭图扩展。经验沿用 episode 的检索、衰减和访问统计，通过 thematic_scope=lesson 标识。当前档案独立修订，不参与事实置信度或历史证据计算。

### 按需整理与经验演化

- 主题召回复用同一查询向量，不额外调用嵌入服务。同模型且维度为 1024 才计算余弦距离。仅第一名可通过语义补入，距离不超过 0.42，且领先下一名至少 0.04 或自身距离不超过 0.32。这是本地检索启发值，不能当作事实置信度。无向量仍可词法匹配。
- 普通召回只折叠同域、同经验与修正标记、正文完全相同的显式 episode。保留独立经历、原始记录、时间窗和 trace。有效经验之间的 corrects 从新指向旧，按同域和提及策略检查可见性。当前查询排除被修正的旧经验。若只召回旧节点，在同一只读事务内通过递归查询沿可见修正边寻找末端版本。时间窗和历史快照不跟随当前修正链。
- ArchiveReviewHints 在简报读取时用 25ms 子预算查看最近 160 个可见来源。主题和可见经验修正过滤均先于截取。匹配同域 active 档案及其标签。无主题时标签须出现在标题中，有主题时标签也须出现在查询中。修订后新增一条经验，或至少两个会话且有至少两段不同内容才提示。Codex 同一线程内的轮次合并计数。结果只携带线索，不另存原文副本，遗忘或修订后再计算。
- 模型抽取的摘要、经过、认知和一句话摘要均应独立写明主体与对象。对“已修复”“以后优先”等常见省略开头，Worker 优先用同条摘要、其次用经过补充上下文。一句话摘要可回退到完整叙述。两者都缺少明确线索时保留原文，不推断执行者。此检查不改事实引文、证据或历史记录。
- 用户分享具体日常片段时，规则抽取允许短句进入经历路径，模型抽取仍可判定跳过。没有独立认知或事实时只保留经历。


主题简报在同一条只读 SQL 内选择档案和材料，保证来源与统计使用同一个数据库快照。同档案、正文相同的材料只展示一次，优先经验，其次按记录时间倒序和稳定 ID 排列，最多展示三条。原始会话计数保留。摘要节选限原文前 180 个字符，参与者名称按可见域渲染。档案更新时间决定补录标记。显式遗忘、纠正或档案修订后重新查询即可更新，未引入新的持久副本。

### 会话习惯与实践反馈（迁移 0014）

`practice_settings` 按租户和方法保存提示档位与修订号。首次插入和带版本更新各使用单条原子 SQL。服务端从 `internal/memory/practice.go` 选择固定提示，随动态简报返回。用户控制的 L0、编译静态前缀、人格仓库和工具覆盖表均不参与写入。当前仅接入 MCP 简报。

### 只读虚拟 Markdown 文件系统（`internal/vfs`）

在 PostgreSQL 18 之上提供不改变存储底座、不新增表结构的只读探索层，与 200ms 热路径 `recall_memory` 解耦（单 `REPEATABLE READ` 只读事务 2s 超时）。通过 MCP `memory_fs`、`vitacore://fs/{+path}`、`resources/directory/read` 与 CLI `pavo fs` 暴露：
- 虚拟目录树：`/INDEX.md`（实时总览地图，主动要点仅含 `proactive_ok`）、`/kb/<category>/<CODE>.md`（支持旧编号重定向与相关档案路径）、`/models/<scope>/<slug>.md`、`/memories/{daily,lessons,impressions,facts,graveyard}`（本地时区安全分桶）与 `/sessions/<session_id>.md`（仅限未擦除、非遗忘会话的 `interactive` `user`/`assistant` 脱敏轮次，剥离瞬态 `<vitacore_ephemeral>` 块）。
- 严格安全与隐私隔离：全路径执行 `ResolveEffectiveScopes`（默认跨标签，不含人工日记）；排除 `subconscious`、`implicit_only`、`do_not_mention`、`never_cross_domain`、`candidate`、`quarantined`、`rejected`、`forgotten`、`external_tool_untrusted`、`system_runtime`、`cron`/`heartbeat`/`subagent`，不挂载密匣、`DREAMS.md` 或 L0 `persona-repo/`。
- 参与者渲染与检索沿用 `memory.Participants.Render` / `CanonicalQuery`。每层最多扫描 1000 条候选，每会话最多返回 3 个命中，超过时标记 `truncated`。对当前页的每个路径只渲染一次，在同一快照内按记录 ID 和匹配行片段定位，`line_hint` 对应文件行号。资源首屏最多 400 行，超过时附续读提示及 `_meta["vitacore/vfs"]`。
- 独立的 200ms 召回路径对中英混合问题提取连续英文短语。显式主题查询中，工作或项目域经历同时包含独立项目名和功能短语时，在选取 8 条候选前优先。带标识符的短英文查询也能识别被动词隔开的项目名与功能名。保留原域过滤、显式提及检查和预算，历史时间窗不按项目重排。

`memory_links` 支持跨标签关联，两个端点都必须是同租户、筛选范围内的有效节点。写入延续关系时在租户写锁内校验时间与环路。实践结果以部分唯一索引互斥，重复写同一结果幂等。显式非历史 MCP 召回只在预算内查已显示的节点，额外查询上限 15ms，保留总计 200ms 熔断。时间线按本次可见边统计，关系不会改变信任等级。回退 0014 会移除新增关系和习惯设置。

### 启动记忆与试用（迁移 0015）

`memory.Service.Briefing` 在启动总计 200ms 内给近期记忆、印象、试用读取共用 45ms 子预算。按租户与有效域过滤，限 `active`、`verified/corroborated`、`explicit`、`proactive_ok`，折叠同域重复摘要，排除同类可见修正指向的旧节点。关键事实查询同样限制主动披露。冷热按 `occurred_at` 读取时计算，不改访问时间、召回计数或原始内容。印象沿用 `memory_episodes` 的更正和遗忘路径，主题召回单独标注。启动不直接取仅限询问的经历。动态内容不进入 L0 静态前缀。

`practice_trials` 在租户写锁内按版本更新，触发语和方法使用服务端枚举组合。`practice_feedback` 仅保存关联 ID、轮次、结果和内容哈希。读取时重新校验可见性、同域、内容哈希和明确修正。到期状态在读取时计算，时长以 24 小时为一天。修改、撤回或遗忘依据不再计入结果。回退迁移会丢失试用状态和反馈关联，原始记忆不受影响。

## MCP OAuth 2.1

可选的单所有者授权服务由 `internal/oauth` 实现，挂载于网关无状态 MCP 前。PG18 迁移 0016 持久化客户端、一次性验证码摘要、授权和已轮换的刷新令牌摘要。签发来源与租户共同限定授权。0017 记录显式滚动续期同意及 Google 并行访问令牌摘要，随授权级联撤销。参见 [部署与 API](OAUTH.md)。

0018 增加可选的 OAuth 所有者账号，按租户和签发来源隔离。账号由回环管理端配置，浏览器通过同源表单提交密码或备用验证码。新授权默认滚动 90 天，访问令牌最长 2 小时。

### 外部 REM 委托

[操作与接口](DREAM_TASKS.md)使用独立的 dream_tasks 表，不与 worker 的 memory_jobs 抢占。创建时记录来源编号与清洗材料摘要，领取时通过条件 UPDATE 排他授予租约。提交事务锁定任务并重新检查来源，经 resolveModels、stageSynthesizedModels 和 persistProposals 生成一条 pending 提案，同时保存结果摘要与批次关联。事务失败不消费租约。推理期间不持有数据库事务。原生三阶段和外部 REM 共享提案持久化、来源血缘和审核逻辑。

启用每日领取后，服务端用租户级事务锁与 (tenant_id, daily_date) 唯一索引串行化选材和领取。仅外部日程触发 daily，原有 worker 定时作业保持独立。

外部 REM 的个人材料由 PAVO_PERSONAL_DREAM_TASKS 显式开启。选材按时间统一排序，授权与来源校验在领取及回交两端执行。服务端从原始发言推导提案范围和 QQ 假面上下文，禁止客户端指定归属。生活材料摘要包含范围与假面来源，既有工作租约摘要保持兼容。

### 接续记忆的读取边界

简报沿用 45ms 的近期记忆子预算。先按披露策略、修正关系和时间过滤，再按主题命中、近期来源会话及时间或重要度排序，每层最多取 12 个候选供名称渲染及同文去重。仅在读取时选择节选，不重写原文，不更新记忆强度。

项目进度问句允许中文紧邻带大小写或数字特征的英文项目名（至少五字符），在工作和项目经历中优先打包一条匹配经过。普通主题检索的关联仅查询已有边，沿用 15ms 子预算，按结果序号显示。自动提示、历史查询不附当前关系。所有查询仍受原召回总时限约束。

### REM 与跨会话时间线

`internal/insight.Thread` 按标签、QQ 来源流和事项分组。优先采用明确的“主题、事项、任务”标签，否则使用英文项目标识和受支持的功能关键词。同项目同功能仅用于筛选候选。REM 和实时投影共用 Clusters，要求新记录与组内每条记录分别匹配。多个组同时命中、独立任务提示、多工单、双方均有且不一致的同类实体集合都会阻止合并。建议持续使用明确事项名和工单号。日期采用材料自身的时间，引用对话时表示发言时间。

- 在规则 REM 和模型辅助 REM 中，仅从通过原文核验的用户引文生成提案的 timeline 字段。独立摘要路径在同一整理窗口内允许同事项跨日，每组最多八条，按现有内容指纹和证据 ID 复核，仍由人审批。没有额外的写入任务或独立总结行。
- 对同一批输入按日期、证据 ID、原文确定顺序，去除重复句。最早背景、最多三条经过及结果、经验、后续各自最新的摘录组成时间线，至少两次逻辑会话、两条不同来源。每批最多展示最近一组，缺失的要素不补写。历史计划只代表当时的打算。
- 启动使用可主动提及的近期候选，召回和 Hook 使用完成披露与预算筛选后的材料。按需重新整理，禁止直接注入待审提案或梦境日记。若引用被过滤，Hook 放弃整组。召回摘要计入请求预算，预算不足时沿用 observations 省略诊断。
- 当前修正链按照新记录指向旧记录存储。仅沿同租户、同域、有效且可披露的经验边反向查找。递归查询使用 UNION 去重，每个命中节点最多追溯两跳。第二跳仍有可见后继时省略该分支，不把中间版本当成最新建议。分叉时保留范围内的可见末端，纯环不提供建议。历史查询不会扩大披露范围。


归组分取组内最低配对分。明确同名事项（至少四字符）94，同工单 98，同任务对象 82，同文件 70，同模块 65，同命令 66。额外证据取较高分加 5，上限 99，同一路径推导的模块不重复计分。跨度超过 72 小时、7 天、21 天分别扣 5、10、20 分，取最高档。低于 75 分或超过 60 天就分开。分数是规则强度，不代表正确概率。相同宽泛事项名仍可能造成误归组，跨文件重构也可能拆分，抽检时同时记录这两类偏差。

### 认知与成长、总览简报

总览直接读取 `memory_briefing`。近期经历按读取时间滚动选取，热记忆为近七天最多三条，温记忆从前七到三十天补充最多一条，暂时印象单列。模型、关键事实和失败提醒仍按各自规则选择。管理台刷新不写回记忆，不新建后台任务。成长关联只在管理台查询，不进入 200 ms 召回路径、静态前缀或人格配置。

- `GET /admin/api/experience` 支持 `id` 定位详情，返回 `rule_id`。当 `rule_kind=lesson` 时该编号为原始 episode_id，仅展示有效、可信、可主动提及且未被有效纠正的实践经验。筛选先于分页。
- `GET /admin/api/experience?view=growth&source=model:<uuid>` 返回 `items` 和 `more`，默认只显示已关联和同源条目。加 `browse=1` 浏览候选，可传 `kind`、标题子串 `q` 和从 1 开始的 `page`，每页 20 条。`linked` 是已保存的双向关联，`shared` 是同情境下的非空来源会话交集。节点采用 `model:`、`lesson:`、`rule:`、`trial:` 加 UUID，或 `habit:` 加 continuity、evidence、curation。
- 同一路径与 source 用 PUT 提交 `{"target":"habit:evidence","linked":true}`，false 解除。既有管理员鉴权和租户边界不变。两端须为不同类型、当前租户仍可访问的条目。冲突或无效端点返回 409，重新查询。迁移 0025 使用外键和空值相等唯一约束，每对只存一次。来源删除级联清理，相应实践经验被隐藏、规则被替代或试用停用后不再返回相关连接。

### 整日复盘与近期简报（0026）

定时任务以 Worker 本地日历计算前一天的半开区间，使用 AddDate 跨越夏令时。按日的运行在原有 staged 事务内写入 dream_days，其他区间不更新简报索引。会话按逻辑线程计数。管理台 GET /admin/api/dreams?kind=daily 只返回最近一场有效整日复盘的 id、day、turns、sessions、episodes。普通列表附带覆盖统计和 supplemental 标识。

REM 复用现有调用。按情境、对话空间读取全天净化后的交互原文，保留匿名线程、角色和时间。按约 48000 字符分页，超长消息沿用原编号跨页，页间传递临时阅读笔记，最后一次统一提案。引文仍须命中原始材料。整日读取失败交给作业重试，任务超时 15 分钟，租约 16 分钟。模型可以单独返回本批记忆引用及分类，心境引用需额外匹配原文。每个情境最多选择三条，缺额用近期合格记录补足。索引只保存来源编号、正文摘要哈希和分类。简报在原 45ms 子预算内读取最近七天内最新的有效整日索引，重查租户、可见性、修正关系和正文哈希。主题匹配和会话多样性优先，其次是复盘后新发生的记录、夜间选材和时间。撤回或丢弃的运行不参与。不会把夜间生成的自由文本写入热记忆、静态前缀或 L0。固定身份展示复用参与者称呼，身份设定仍由人维护。

### 提及策略与离线查档（0027）

共同经历摘要、普通显式摘要和经验默认可在相关时自然接续。独立时间线事件也保存提及策略，重复的过程记录有派生摘要时仅让摘要进入热记忆。旧数据迁移保持原限制，按租户确认证据后单独回填。显式指定的限制、静默通道、临时印象、假面隔离和关系谓词保护继续生效。检索仍按相关性和预算选材。

夜间整理从当前生效的人格读取完整模型文本。非假面对话的模型在每个阅读步骤可以用 `{"kb_query":"关键词或编号"}` 查询一次同租户、同情境的可信有效档案，或用 `recall_query` 查询背景记忆。网关不给模型传入访问密钥，Worker 自行查询，最多取三份资料节选。模型不能指定权限、租户或情境。人格、笔记与档案都不能充当当天证据。每次整日复盘只产生一个待审批次，阅读分页不会创建额外梦境。

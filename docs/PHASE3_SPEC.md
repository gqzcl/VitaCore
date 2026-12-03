# VitaCore (`pavo`) Phase 3 开发规格与验收记录

本阶段实现 **Light → REM → Deep 离线三阶段只读暂存“做梦”引擎**（集成于提交 `d207f6f`）以及面向本机个人管理员的 **VitaCore 管理台前端**（集成于提交 `b7fec04`）。核心原则：**夜间高风险综合产物默认全部停驻待审 Diff 与人类只读日记，经人工审阅决策后才可单事务落地，且支持完整快照回滚；管理台绝不越权扩展后端契约或自动执行高危操作。**

---

## 数据库与契约基础

- **状态存储**：`dream_runs`（记录水位线窗口、状态 `running` / `staged` / `applied` / `partial_applied` / `discarded` / `rolled_back`、`narrative_diary`、`unified_diff_md`、`rollback_snapshot`）与 `dream_proposals`（记录 `phase`、`action_type`、`risk_level`、`target_table`、`target_id`、`before_state`、`after_state`、`evidence_quotes`、`decision`）。
- **sqlc 查询与共享接口**：
  - 查询文件：[internal/store/queries/dream.sql](../internal/store/queries/dream.sql)
  - 核心契约：[internal/core/contracts.go](../internal/core/contracts.go)（`DreamEngine`）与 [internal/core/phase23.go](../internal/core/phase23.go)（`DreamService`、`DreamInspectResult`、`DreamProposalView`、`DreamTriggerResult`）

---

## 模块 1：Light → REM → Deep 三阶段做梦引擎 (`internal/dream/`)

1. **Light 阶段 (`light.go`)**：
   - 严格过滤非交互会话（排除 `cron` / `heartbeat` / `subagent`）与已遗忘会话。
   - 对同域同通道同策略的活动情景做近邻词元去重，生成低风险 `dedup_episode`（建议降优先级为 `deprioritised`）提案，并更新实体共现矩阵（`update_cooccurrence`）。
2. **REM 阶段 (`rem.go`)**：
   - **引证核验（Quote Grounding）**：逐条回查 `conversation_turns` 原始对话血缘，无原文依据或跨混合受污染血缘的候选事实/抽象直接丢弃，不生成提案。
   - **晋升与综合提案**：为合格高频实体聚簇或事实生成 `promote_l1_edge`、心智模型修订草稿与 L3 经验规则 / 经验墓地（`graveyard`）高风险待审提案。
3. **Deep 阶段与门控 (`gates.go`, `stage.go`)**：
   - **结构性污点门控**：硬剔除来自 `external_tool_untrusted` 与 `system_runtime` 的提案。
   - **OpenClaw 晋升门控**：综合得分、最小召回次数、最小独立查询数达到门槛（引擎默认配置 `score >= 0.78`、`minRecall >= 3`、`minUniqueQueries >= 2`）才允许进入晋升提案队列。
   - **心智模型保留守卫**：校验新旧条目保留比例，防止归纳阶段意外丢失既有核心事实。
   - **加权艾宾浩斯遗忘计算**：输出应降档为 `deprioritised` / `archived` 的生命周期提案，连同人类只读 **`DREAMS.md`** 叙事日记与 **`Unified Diff`** 一同暂存至数据库（只读干跑不写主表）。当配置了 `PAVO_DREAM_BASE_URL` / `MODEL` / `API_KEY` 时，在暂存提交后可选对 `DREAMS.md` 做结构化计数润色，异常或未配置时回退确定性模板。

---

## 模块 2：审阅决策、单事务回滚与异步调度 (`internal/dream/review.go`, `engine.go`, `cmd/pavo/main.go`)

- **夜间调度 (`PAVO_DREAM_CRON` + `pavo worker`)**：`worker` 内置 5 段 cron 调度，按设定时间窗口幂等调用 `TriggerAsync` 入队干跑暂存，严禁跳过人工审阅自动 apply；同窗口此前若为 `discarded` 或 `rolled_back`，允许重新触发；REM 候选边扫描有界（上限 500 条）并限定在水位线范围内。
- **排他校验与规则向量**：`promote_l1_edge` 落地拦截 `conflict_flag = true` 边，并对排他重叠旧边执行安全截断且完整记录至 `rollback_snapshot`；`create_l3_rule` 使用当前配置向量空间（不再硬编码 `bge-m3`）并在写入锁外计算向量。
- **多租户与日记隔离**：`ApplyDecisionForTenant` / `RollbackForTenant` 与 MCP `dream_decide`、CLI `--tenant` 严格对齐；`dream_inspect` 默认不回吐 `narrative_diary`（需人类管理台显式传 `include_human_diary: true`），`memory://dreams/latest-diary` 标注 MCP `Audience: ["user"]`。

- **CLI 入口 (`pavo dream`)**：
  - `pavo dream [--dry-run] [--from RFC3339] [--to RFC3339] [--json]`：暂存离线做梦运行并输出 Diff；直接关闭 `--dry-run` 时由程序阻断并强制要求先审阅提案。
  - `pavo dream --async [--from] [--to]`：向 `memory_jobs` 入队 `dream_run` 幂等任务，由 `pavo worker` 异步消费执行。
  - `pavo dream inspect [run-id] [--json]`：查看指定或最近一次做梦运行与提案详情。
  - `pavo dream diary`：读取人类审阅专用的 `DREAMS.md`（严禁注入对话上下文）。
  - `pavo dream accept <run-id>`：单事务应用全部暂存提案并留存 `rollback_snapshot`。
  - `pavo dream partial-accept <run-id> --exclude <id1,id2>`：按排除列表部分应用，排除项记为 `rejected`，其余应用，运行状态置为 `partial_applied`。
  - `pavo dream reject <run-id>`：整批拒绝，主库零修改，运行状态置为 `discarded`。
  - `pavo dream rollback <run-id>`：按 `rollback_snapshot` 在单事务内可审计地回滚已应用变更，并将状态标记为 `rolled_back`。
- **MCP 入口**：
  - 工具：`dream_inspect`（只读）、`dream_trigger`（异步入队）、`dream_decide`（`accept` / `partial_accept` / `reject`）。
  - 只读资源：`memory://dreams/latest-diary`。

---

## 模块 3：本机个人管理员前端控制台 (`web/`)

- **定位与架构边界**：
  - 面向本机个人管理员，基于 Vite + React 19 + TypeScript（[web/README.md](../web/README.md)）：支持开发态 `127.0.0.1:5173` 同源代理，以及通过 `make build-with-web`（`embedweb`）或 `./web/dist` / `PAVO_WEB_DIST_DIR` 由 Go `pavo serve` 直接同源托管在 `/admin/`（附带 CSP、`X-Frame-Options: DENY` 与 `nosniff` 安全头）。
  - **密钥安全**：运行期 `X-Memory-Api-Key` 仅保存在浏览器内存态（不写入源码、构建产物、`localStorage`、`sessionStorage`、Cookie 或日志），页面刷新即清空。
  - **操作与只读铁律**：L0 人格视图严格物理只读；请求具备 15 秒 `AbortController` 超时、数值空防御与 `ErrorBoundary`；所有受控写入与破坏性操作均通过支持 `Escape` 取消的确认模态框展示具体影响范围后再执行；绝不自动执行遗忘、回滚、批量重嵌入或历史回填。
- **已实现视图（随 KB 演进持续扩展）**：
  1. **健康与连接 ([HealthPage.tsx](../web/src/pages/HealthPage.tsx))**：`/healthz` 状态探活、`/mcp` 握手、全站 32 个 MCP 工具（含 18 个 KB 工具）与 6 个只读资源/模板清单、`/mcp/legacy` 会话探测、401/403/断连错误处理与能力边界表。
  2. **记忆与图谱 ([MemoryGraphPage.tsx](../web/src/pages/MemoryGraphPage.tsx))**：`recall_memory`（双通道与 `200ms` 熔断降级提示）、`memory_briefing`、`query_graph`（`as_of` 时间切片、独立展示有效时间 `valid_period` 与系统记录时间 `system_from` 及逐字 `source_quotes`）、候选事实 CLI 边界提示及受控写表单。
  3. **离线做梦 ([DreamPage.tsx](../web/src/pages/DreamPage.tsx))**：`dream_inspect` 运行概览与状态徽章、各阶段提案清单与 Before/After JSON 对比、行高亮 `Unified Diff`、`DREAMS.md` 安全隔离警示视图、勾选排除项执行 `partial_accept` 与 `dream_trigger` 入队。
  4. **人格与墓地 ([PersonaGraveyardPage.tsx](../web/src/pages/PersonaGraveyardPage.tsx))**：`get_persona_context` 与 `persona://l0/{mode}` 只读切换、`check_dead_ends` 与 `memory://graveyard/active` 四元组展示、`memory_briefing` 与 `memory://mental-models/{slug}` Markdown 查阅。
  5. **知识档案库 ([KnowledgeBasePage.tsx](../web/src/pages/KnowledgeBasePage.tsx))**：详见 [KNOWLEDGE_BASE.md](KNOWLEDGE_BASE.md)。
- **前端明确标注的未暴露契约（仅 CLI 可用）**：候选事实审核与别名（`pavo facts pending|approve|reject|alias`）、记忆修订提案列表审批、做梦历史分页列表与做梦回滚（`pavo dream rollback`）、向量重嵌入（`pavo reembed`）及 L0 Git 同步（`pavo sync`）。

---

## 自动化验收与浏览器验证结果

| 验收范围 | 对应测试与验证方式 | 结果 |
| --- | --- | --- |
| 三阶段算法、门控与 PG18 回滚集成 | `internal/dream/dream_test.go`（`TestEbbinghaus`、`TestPromotionGate`、`TestMentalModelRetention`、`TestREMQuoteGrounding`、`TestREMMixedLineage`、`TestDreamPG18StageApplyRollback`、`TestDreamPG18QueueAndReject`） | **已通过（`-race`）** |
| CLI 做梦全生命周期 E2E | `internal/e2e/phase23_e2e_test.go`（`TestP23_DreamLifecycleCLIEndToEnd`） | **已通过（`-race`）** |
| 知识档案库全链路与安全收口 E2E | `internal/e2e/kb_e2e_test.go`（`TestKBArchiveE2E`、`TestKBArchiveV2E2E`、`TestKBSecurityHardeningE2E`）+ `internal/e2e/hygiene_test.go` | **已通过（`-race`）** |
| 全栈安全、隔离与血缘审计回归 | `internal/mcp`（`/mcp/legacy` 会话绑定/逐包鉴权、资源与 Dream 强工作模式拦截）、`internal/kb`（8 路径安全阀/版本快照/链接审批）、`internal/memory`（`assistant_derived` 降级 `candidate`、对话分支去重、会话遗忘级联 Dream 脱敏、独立 summary grounding）、`internal/dream`（nil-pool 防护、血缘持久化）、`internal/proxy`（持久化 bypass 指纹与截断保底） | **已通过（PG18 + `-race`）** |
| 前端单测、类型检查与构建 | `cd web && npm run typecheck && npm run test`（7 个测试文件、40 项用例全部通过）+ `npm run build` | **已通过** |
| 真实浏览器隔离联调验收（Phase 3 基线） | 隔离合成租户 `test_ui_admin` + `pavo serve` + Vite 代理：验证 401/运行期内存鉴权、当时 12 工具 / 4 资源基线、`/mcp/legacy`、`recall_memory` 防 MemDrift、`query_graph` 双时态与引证、`dream_inspect` + `Unified Diff` + `DREAMS.md` + `Escape` 取消确认框 + `partial_accept` 实际更新、L0 只读/墓地/心智模型、`1280x800` 与 `390x844` 无溢出、`0` 条 JS 错误（验收后已清空测试租户） | **已通过（历史基线）** |
| 真实外部 LLM 与第三方客户端联调 | — | **按计划暂缓** |

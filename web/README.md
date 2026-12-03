# VitaCore (`pavo`) 管理台前端 (`web/`)

本目录为 VitaCore 的本机个人管理员前端控制台（Vite + React + TypeScript），完全通过 Go 后端实际挂载的 `/healthz` 与 `/mcp`（及可选探测 `/mcp/legacy`）接入，未扩展额外管理 REST API，严格保留 L0 人格物理只读边界与运行期内存凭据策略。

## 本地开发

在仓库根目录启动已构建的后端，并确保 PostgreSQL 18 正在运行。

```bash
./bin/pavo serve
```

另开终端，从仓库根目录启动 Vite。

```bash
cd web
npm ci
npm run dev
```

访问 `http://127.0.0.1:5173/`。Vite 将 `/healthz` 和 `/mcp`（含 `/mcp/legacy`）代理至 `http://127.0.0.1:8080`，可通过 `VITACORE_BACKEND_URL` 调整目标。开发时修改代码后手动刷新页面，以兼容管理台的 CSP。

## Go 同源托管

使用提供 `build-with-web` 目标的 Go 集成版本，在仓库根目录执行：

```bash
make build-with-web
./bin/pavo serve
```

访问 `http://127.0.0.1:8080/admin/`。管理台通过同源根路径访问 `/healthz` 和 `/mcp`。后端启用 `PAVO_ADMIN_API_KEY`（解锁人工审批、分类管理、硬删除、正式批量导入与做梦决策）或 `PAVO_MEMORY_API_KEY` 时，在顶栏输入对应的运行期 Key 并点击“应用 Key”。

## 验证前端

```bash
cd web
npm run test
npm run build
```

构建产物位于 `web/dist/`。

## 安全与凭据约束

- 运行期 `X-Memory-Api-Key` **仅保存在浏览器内存**（`VitaCoreMcpClient` 实例字段），页面刷新后自动清空。
- 源码、构建产物、`localStorage`、`sessionStorage`、Cookie 与 URL 查询参数均**不保存**任何凭据。
- 所有破坏性、管理员审批及高风险写入操作（`record_insight`、`propose_memory_edit`、`reflect_synthesis`、`memory_forget`、`dream_trigger`、`dream_decide`、`kb_rollback_record`、`kb_delete_record(hard_delete)`、`kb_delete_category`、`kb_review_proposal`、`kb_import_bundle(dry_run: false)`）均通过 `ConfirmDialog` 确认框展示具体影响范围，由操作者手动确认后才会发起调用；常规档案编辑/追加表单（`kb_create_record`、`kb_update_record`、`kb_append_entry`、`kb_manage_links`、`kb_upsert_category`、`kb_restore_record`、`kb_delete_record(soft)`）由用户在表单提交按钮显式触发，不会后台自动执行遗忘、回滚、彻底删除、批量重嵌入或历史回填。

## 接口对照与能力边界

### 已接入 HTTP / MCP 接口

| 前端模块 | 后端端点 / MCP 方法 / 资源 URI | 权限与用途 |
| --- | --- | --- |
| 顶栏与“健康与连接”页 | `GET /healthz` | 进程存活探测，返回 `{"status":"ok"}` 与延迟 |
| 顶栏与“健康与连接”页 | `POST /mcp` (`initialize`, `tools/list`, `resources/list`, `resources/templates/list`) | 无状态 MCP Streamable HTTP 握手与能力清单拉取 |
| “健康与连接”页 | `POST /mcp/legacy` (`initialize`) | 可选探测有状态 MCP 会话兼容端点（`Mcp-Session-Id`） |
| “知识档案库”页 | `kb_list_categories`、`kb_search`、`kb_get_record`、`kb_record_history`、`kb_list_proposals`、`kb_link_graph`、`kb_export_bundle`（只读）；资源 `kb://categories`、`kb://records/{code}` | 渐进式多维/属性检索、`Cmd/Ctrl+K` 指令面板、SVG 关联图谱、暗色终端主题切换、只读快照与批量导出 |
| “知识档案库”页 | `kb_upsert_category`、`kb_delete_category`、`kb_create_record`、`kb_update_record`、`kb_append_entry`、`kb_delete_record`、`kb_restore_record`、`kb_review_proposal`、`kb_manage_links`、`kb_rollback_record`、`kb_import_bundle` | 分类动态 Schema 与安全阀、时间线追加日志、提案审批、回收站恢复与清除、版本回滚、批量导入 |
| “记忆与图谱”页 | `recall_memory`（只读） | 四路混合检索、双通道显式/潜意识输出、200ms 熔断降级状态 |
| “记忆与图谱”页 | `memory_briefing`（只读） | 当前作用域主题简报（心智模型、关键事实、避坑） |
| “记忆与图谱”页 | `query_graph`（只读） | 1-2 跳双时态图谱检索，区分 `valid_period` 与 `system_from` 及 `source_quotes` |
| “记忆与图谱”页 | `record_insight` / `propose_memory_edit` / `reflect_synthesis` / `memory_forget` | 受控写入、修订提案暂存、主题反思综合与高危遗忘（均需二次确认） |
| “离线做梦”页 | `dream_inspect`（只读）、`memory://dreams/latest-diary`（只读资源） | 查看运行摘要、提案与原文引证、Unified Diff、`DREAMS.md` 叙事日记 |
| “离线做梦”页 | `dream_trigger`、`dream_decide` | 入队异步做梦任务；提交 `accept` / `partial_accept` / `reject` 审批决策 |
| “人格与墓地”页 | `get_persona_context`（只读）、`persona://l0/{mode}`（只读资源） | L0 四模态人格只读检查（零编辑入口） |
| “人格与墓地”页 | `check_dead_ends`（只读）、`memory://graveyard/active`（只读资源） | 活跃经验墓地四元组检索与只读浏览 |
| “人格与墓地”页 | `memory://mental-models/{slug}`（只读资源） | 按 `topic_slug` 读取 L1 心智模型 Markdown 原文 |

### 当前接口暂缺的能力（页面明确展示边界）

| 能力 | 缺失契约说明 | 本机 CLI / 替代途径 |
| --- | --- | --- |
| 候选事实人工审阅队列与直接晋升/拒绝 | `GovernanceService.ListCandidateFacts` / `ReviewCandidateFact` 未暴露为 MCP 工具或 HTTP API；`query_graph` 仅返回 `verified`/`corroborated` 边 | `pavo facts pending --include-quarantined`、`pavo facts approve <id>`、`pavo facts reject <id>`；或通过“离线做梦”页审阅 `promote_l1_edge` 提案 |
| 实体别名消歧注册 | `GovernanceService.RegisterAlias` 未暴露为 MCP 工具或 HTTP API | `pavo facts alias --canonical <名> --alias <别名>` |
| 记忆修订提案列表与审批 | `propose_memory_edit` 可写入提案，但查询与决策未暴露 MCP 工具 | 仅暂存至数据库待审队列 |
| 做梦历史运行列表与可审计回滚 | 无 `dream_list` 接口；`DreamEngine.Rollback` 未暴露 MCP 工具 | 查询需已知 `dream_run_id`；回滚需本机执行 `pavo dream rollback <dream-run-id>` |
| 受控向量回填与重嵌入切换 | `GovernanceService.Reembed` 未暴露 MCP 工具或 HTTP API | `pavo reembed --dry-run` / `--apply` |
| L0 Git 人格同步 | L0 物理只读，`SyncFromGit` 仅限本机 CLI | 修改 `persona-repo/` 提交 Git 后执行 `pavo sync` |
| 资源工具租户限制 | `resources/read` 以及 `record_insight`、`memory_forget` 在服务端固定使用 `PAVO_TENANT_ID` 默认租户 | 切换目标租户需重启对应配置的 `pavo serve` |

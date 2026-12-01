# VitaCore (`pavo`) 管理台前端 (`web/`)

本目录为 VitaCore 的本机个人管理员前端控制台（Vite + React + TypeScript），完全通过 Go 后端实际挂载的 `/healthz` 与 `/mcp`（及可选探测 `/mcp/legacy`）接入，未扩展额外管理 REST API，严格保留 L0 人格物理只读边界与运行期内存凭据策略。

## 本地启动命令

### 1. 启动后端服务 (`pavo serve`)

在仓库根目录确认已编译 `bin/pavo` 且 PostgreSQL 18 处于运行状态后：

```bash
# 如需指定隔离测试租户、监听端口或运行期 API Key，通过环境变量传入（切勿提交真实密钥）
PAVO_LISTEN_ADDR=127.0.0.1:8080 \
PAVO_MEMORY_API_KEY=<runtime-secret> \
./bin/pavo serve
```

> 若未设置 `PAVO_LISTEN_ADDR`，默认监听 `127.0.0.1:8080`。若设置了 `PAVO_MEMORY_API_KEY`，请在前端顶栏运行期输入框中填写同一 Key 并点击“应用 Key”。

### 2. 启动前端开发服务器 (`web/`)

```bash
cd /home/gqzcl/workspace/code/VitaCore/web
npm install
# 默认代理目标为 http://127.0.0.1:8080；若后端在其他本机端口运行，可设置 VITACORE_BACKEND_URL
VITACORE_BACKEND_URL=http://127.0.0.1:8080 npm run dev
```

打开浏览器访问 `http://127.0.0.1:5173`。

### 3. 测试与生产构建

```bash
cd /home/gqzcl/workspace/code/VitaCore/web
npm run test       # 运行 Vitest 单元测试
npm run build      # 运行 tsc --noEmit 类型检查与 Vite 打包（输出至 web/dist/）
```

## 安全与凭据约束

- 运行期 `X-Memory-Api-Key` **仅保存在浏览器内存**（`VitaCoreMcpClient` 实例字段），页面刷新后自动清空。
- 源码、构建产物、`localStorage`、`sessionStorage`、Cookie 与 URL 查询参数均**不保存**任何凭据。
- 所有写工具与高危操作（`record_insight`、`propose_memory_edit`、`reflect_synthesis`、`memory_forget`、`dream_trigger`、`dream_decide`）均通过确认框展示具体影响范围，由操作者手动确认后才会发起调用；不会自动触发遗忘、回滚、批量重嵌入或历史回填。

## 接口对照与能力边界

### 已接入 HTTP / MCP 接口

| 前端模块 | 后端端点 / MCP 方法 / 资源 URI | 权限与用途 |
| --- | --- | --- |
| 顶栏与“健康与连接”页 | `GET /healthz` | 进程存活探测，返回 `{"status":"ok"}` 与延迟 |
| 顶栏与“健康与连接”页 | `POST /mcp` (`initialize`, `tools/list`, `resources/list`, `resources/templates/list`) | 无状态 MCP Streamable HTTP 握手与能力清单拉取 |
| “健康与连接”页 | `POST /mcp/legacy` (`initialize`) | 可选探测有状态 MCP 会话兼容端点（`Mcp-Session-Id`） |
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

# VitaCore (`pavo`) 前端界面 (`web/`)

本目录为 VitaCore 的个人记忆、人格与共享知识档案库界面（Vite + React + TypeScript），完全通过 Go 后端实际挂载的 `/healthz` 与 `/mcp`（及 `/mcp/legacy`）接入，未扩展额外管理 REST API。未连接真实后端前以明确标注的「样本记忆」演示全部交互；输入运行期 Key 后可无缝切换至本机 `pavo` 实时数据。

## 七个房间与诊断抽屉

| 路径 | 房间 | 对应能力与 MCP 接口 |
| --- | --- | --- |
| `#/core` | **00 核** | L0–L3 四层同心核心画布、四大情境切档与 MemDrift 屏蔽、五大家族引擎热插拔演示、`/healthz` 200ms 熔断仪表、艾宾浩斯遗忘潮汐、`record_insight` 快捷写入 |
| `#/recall` | **01 回忆** | `recall_memory` 四路召回、Split-Prefix 6 桶缓存拓扑、`<explicit_facts>` / `<subconscious_context>` / `<graveyard_warnings>` 三栏与 `<vitacore_ephemeral data_only="true">` 预览、遗忘曲线实验台 |
| `#/time` | **02 时间** | `query_graph` 与 `memory_briefing` 双时态演化泳道、`as_of` 时间切片游标、1–2 跳关系星座、`source_quotes` 证据抽屉、L1 心智模型（含 `memory://mental-models/{slug}`）及治理动作（完整 `record_insight`、`propose_memory_edit`、`reflect_synthesis`、`memory_forget`） |
| `#/dream` | **03 梦** | 自动切入午夜梦墨主题；`dream_inspect`（支持按 `dream_run_id` 查询与 `memory://dreams/latest-diary`）、Light/REM/Deep 提案筛选与 Unified Diff、`dream_trigger` 与需管理员二次确认的 `dream_decide` |
| `#/graveyard` | **04 墓园** | `check_dead_ends` 死胡同四元组陈列、关键词预检与 `memory://graveyard/active` 资源查看 |
| `#/canon` | **05 宪法** | `get_persona_context` 与 `persona://l0/{mode}` 只读展示（`IR-001`–`IR-005`、三层心理结构、四大情境矩阵、五大家族补丁、Voice-DNA 锚点与编译 `static_shell`） |
| `#/archive` | **06 档案** | 全部 18 个 `kb_*` 工具与 `kb://categories` / `kb://records/{code}`：分类动态 `field_schema`、安全阀 (`pending_review`) 与合并重编号、组合语法检索、`Cmd/Ctrl+K` 指令面板、关联图谱 SVG、`[[CODE]]` 双链 Markdown、时间线追加日志、Unified Diff 版本回滚、提案审批、回收站与 JSON/Markdown 批量导入导出 |
| 顶栏右侧 | **系统与连接** | `/healthz` 延迟探测、`/mcp` 握手与 27/32 工具权限态检查、`/mcp/legacy` 会话探测、管理员 `tenant_id` 覆写、`resources/read` 直读器与本机 CLI 能力边界说明 |

## 本地开发

在仓库根目录启动 PostgreSQL 18 与已构建的后端：

```bash
./bin/pavo serve
```

另开终端启动 Vite 开发服务器：

```bash
cd web
npm ci
npm run dev
```

访问 `http://127.0.0.1:5173/`（可通过 `VITACORE_BACKEND_URL` 调整代理目标）。页面启用严格 CSP，禁止内联脚本（`hmr: false`），修改源码后手动刷新即可。

## Go 同源托管

在仓库根目录执行：

```bash
make build-with-web
./bin/pavo serve
```

访问 `http://127.0.0.1:8080/admin/`。点击顶栏右侧「样本记忆」按钮，输入 `PAVO_ADMIN_API_KEY`（解锁管理员全部 32 个工具、提案审批、分类管理、硬删除、正式批量导入与做梦决策）或 `PAVO_MEMORY_API_KEY`。

## 验证前端

```bash
cd web
npm run test
npm run build
```

构建产物输出至 `web/dist/`。

## 安全与凭据边界

- **纯内存凭据**：运行期 `X-Memory-Api-Key` 仅保存在 `VitaCoreMcpClient` 实例内存字段中，页面刷新即清空；不读写 `localStorage`、`sessionStorage`、Cookie 或 URL 参数。
- **L0 物理只读**：前端零 L0 编辑入口；调整核心人格需通过人类修改 `persona-repo/` 并提交 Git PR 后执行 `pavo sync`。
- **高危写入确认**：`record_insight`（实时/精细写入）、`propose_memory_edit`、`reflect_synthesis`、`memory_forget`、`dream_decide`、`kb_review_proposal`、`kb_rollback_record`、`kb_delete_record(hard_delete)`、`kb_delete_category` 与 `kb_import_bundle(dry_run: false)` 均需 `ConfirmDialog` 二次确认后才会发出调用。

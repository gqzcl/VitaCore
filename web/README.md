# VitaCore (`pavo`) 前端界面 (`web/`)

本目录为 VitaCore 的个人记忆、人格与共享知识档案库界面（Vite + React + TypeScript），通过 Go 后端挂载的 `/healthz`、`/mcp`（及 `/mcp/legacy`）与人类管理员专属的 `/admin/api/*` 接入。未连接真实后端前以明确标注的「样本记忆」演示全部交互；输入运行期 Key 后可无缝切换至本机 `pavo` 实时数据。

## 七个房间与诊断抽屉

| 路径 | 房间 | 对应能力与 MCP 接口 |
| --- | --- | --- |
| `#/core` | **00 核** | L0–L3 四层同心核心画布、四大情境切档与 MemDrift 屏蔽、五大家族引擎热插拔演示、`/healthz` 200ms 熔断仪表、艾宾浩斯遗忘潮汐、`record_insight` 快捷写入 |
| `#/recall` | **01 回忆** | `recall_memory` 四路召回、Split-Prefix 6 桶缓存拓扑、`<explicit_facts>` / `<subconscious_context>` / `<graveyard_warnings>` 三栏与 `<vitacore_ephemeral data_only="true">` 预览、遗忘曲线实验台 |
| `#/time` | **02 时间** | `query_graph` 与 `memory_briefing` 双时态演化泳道、`as_of` 时间切片游标、1–2 跳关系星座、`source_quotes` 证据抽屉、L1 心智模型（含 `memory://mental-models/{slug}`）及治理动作（完整 `record_insight`、`propose_memory_edit`、`reflect_synthesis`、`memory_forget`） |
| `#/dream` | **03 梦** | 自动切入午夜梦墨主题；`dream_inspect`（支持按 `dream_run_id` 查询与 `memory://dreams/latest-diary`）、Light/REM/Deep 提案筛选与 Unified Diff、`dream_trigger` 与需管理员二次确认的 `dream_decide` |
| `#/graveyard` | **04 墓园** | `check_dead_ends` 死胡同四元组陈列、关键词预检与 `memory://graveyard/active` 资源查看 |
| `#/canon` | **05 宪法** | 总览（动态展示实时 `PersonaOverview` 自定义章节、宪法条款、1..N 情境矩阵与服务端默认情境/客户端绑定切换 `/admin/api/runtime-mode`）、**编辑人格与宪法**（人类管理员专属 `/admin/api/persona`，支持条款表单、`modes.yaml` 情境表单、通用轻量/示例预设模板切换、YAML 源码编辑与热同步并实时刷新全页面）、**MCP 工具描述**（人类管理员专属 `/admin/api/mcp-tools`，为全部 32 个工具与全局 `Instructions` 提供中文功能/场景/参数说明并支持在线覆写与一键还原） |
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

- **运行期凭据边界**：默认仅保存于 `VitaCoreMcpClient` 实例内存字段，不写入 `sessionStorage`、Cookie 或 URL 参数；当访问本机回环地址（`localhost` / `127.0.0.1` / `[::1]`）且用户显式勾选「记住凭据」时，才会写入本机 `localStorage`（非回环地址自动禁用持久化）。
- **L0 物理只读与人工治理通道**：Agent、MCP 工具与夜间做梦引擎对 L0 保持零写权限；`#/canon` 下的 L0 编辑、服务端默认情境切换与 MCP 工具描述覆写通过独立 `/admin/api/persona`、`/admin/api/runtime-mode` 与 `/admin/api/mcp-tools` 路由严格校验 `PAVO_ADMIN_API_KEY`（拒绝 `PAVO_MEMORY_API_KEY`），经编译验证写入 `persona-repo/` 并热同步后立即同步刷新管理页全局展示。
- **高危写入确认**：`record_insight`（实时/精细写入）、`propose_memory_edit`、`reflect_synthesis`、`memory_forget`、`dream_decide`、`kb_review_proposal`、`kb_rollback_record`、`kb_delete_record(hard_delete)`、`kb_delete_category`、`kb_import_bundle(dry_run: false)`、写入 L0 `persona-repo/` 与实盘覆写/恢复 MCP 工具文案均需 `ConfirmDialog` 二次确认后才会发出调用。

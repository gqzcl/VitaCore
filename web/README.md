# VitaCore (`pavo`) 前端界面 (`web/`)

本目录为 VitaCore 的个人记忆与人格界面（Vite + React + TypeScript），仅通过 Go 后端实际挂载的 `/healthz` 与 `/mcp` 端点接入，默认先以明确标注的「样本记忆」展示记忆核心与演化机制，填入运行期 Key 后即可切换至本机 `pavo` 实时数据。

## 六个房间

| 路径 | 房间 | 对应能力与 MCP 接口 |
| --- | --- | --- |
| `#/core` | **00 核** | L0–L3 四层同心核心画布、四大情境切档与 MemDrift 屏蔽、五大家族引擎热插拔演示、`/healthz` 200ms 熔断仪表、艾宾浩斯遗忘潮汐、`record_insight` 写入 |
| `#/recall` | **01 回忆** | `recall_memory` 四路召回、Split-Prefix 6 桶缓存拓扑、`<explicit_facts>` / `<subconscious_context>` / `<graveyard_warnings>` 三栏与 `<vitacore_ephemeral data_only="true">` 预览、遗忘曲线实验台 |
| `#/time` | **02 时间** | `query_graph` 与 `memory_briefing` 双时态演化泳道（`valid_period` 开放上界 `NULL` vs `system_from`）、`as_of` 时间切片游标、1–2 跳关系星座、`source_quotes` 证据抽屉与 L1 心智模型 |
| `#/dream` | **03 梦** | 自动切入午夜梦墨主题；`dream_inspect`（含 `DREAMS.md` 人类只读日记）、Light/REM/Deep 提案筛选与 Unified Diff、`dream_trigger` 与需管理员确认的 `dream_decide` |
| `#/graveyard` | **04 墓园** | `check_dead_ends` 死胡同四元组陈列与动工前关键词预检 |
| `#/canon` | **05 宪法** | `get_persona_context` L0 `:ro` 物理只读展示（`IR-001`–`IR-005`、三层心理结构、四大情境矩阵、五大家族补丁、Voice-DNA 锚点与编译后 `static_shell`） |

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

访问 `http://127.0.0.1:8080/admin/`。点击顶栏右侧「样本记忆」按钮，输入 `PAVO_ADMIN_API_KEY` 或 `PAVO_MEMORY_API_KEY` 即可连接本机 `pavo`。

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
- **受控写入确认**：实时写入 `record_insight`、入队 `dream_trigger` 与做梦决策 `dream_decide` 均需界面内二次确认后才会发出调用。

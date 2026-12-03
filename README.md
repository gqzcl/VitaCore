# VitaCore (`pavo`)

**VitaCore** 是一个以 **PostgreSQL 18** 为唯一存储核心、以 **Git 托管 Persona IR** 为不可变灵魂底座的跨模型个人 Agent 记忆与人格系统。终端 CLI 与守护进程统一编译为单个 Go 静态二进制 **`pavo`**，并附带基于 `/healthz` 与 `/mcp` 的本地个人管理台前端 (`web/`)。

核心目标：**换模型不换人**——在 Claude、GPT、Gemini、DeepSeek、Qwen 及本地模型间自由切换，始终保持同一份双时态记忆、同一套避坑经验（死胡同墓地）以及稳定鲜活的专属人格。

## 目录结构

```text
VitaCore/
├── AGENTS.md                        # Antigravity (agy) 与 Codex 共用的根目录开发契约
├── .agents/rules/                   # 模块级细分工程约束（PG18 / 代理编译 / 安全治理）
├── docs/
│   ├── ARCHITECTURE.md              # 统一架构与详细功能设计（融合两份报告与脱敏人格）
│   ├── KNOWLEDGE_BASE.md            # 个人与 Agent 共享分类知识档案库 (`kb`) 规格与使用指南
│   ├── KB_ROADMAP.md                # 知识档案库后续 P2/P3 演进路线图与待做参考
│   ├── SYNTHESIS_DIFF.md            # 两份研究报告取长补短与查漏补缺记录
│   ├── PHASE1_SPEC.md               # Phase 0 & Phase 1 任务清单、验收门禁与演进状态
│   ├── PHASE2_SPEC.md               # Phase 2 向量维护、L1 图谱治理、Anthropic/MCP 扩展与编译增强
│   ├── PHASE3_SPEC.md               # Phase 3 Light → REM → Deep 做梦引擎与管理台前端
│   ├── INTEGRATION_PITFALLS.md      # 跨平台接入（Antigravity/Claude/Codex/归档导入）避坑工程约束
│   └── VITA_PERSONA_GUIDE.md        # 脱敏人格设定与防 OOC 校验参考
├── persona-repo/                    # L0 Git 托管人格仓库（运行时只读挂载 :ro）
├── integrations/                    # 外部客户端 Hooks 脚本、配置模板（hooks/）与 ChatGPT/Claude 冷同步工具（cold-sync/）
├── deploy/docker-compose.yml        # PostgreSQL 18 + 可选 PGroonga/ParadeDB
├── internal/
│   ├── core/                        # 零依赖领域模型与接口契约（contracts.go / types.go / phase23.go）
│   ├── config/                      # 运行时配置加载（环境变量与 .env 回退）
│   ├── app/                         # 运行时依赖装配与 HTTP 路由接线（含 /admin/ 与 /internal/*）
│   ├── internalapi/                 # 轻量 /internal/recall 与 /internal/ingest 路由（严格白名单 CORS）
│   ├── store/                       # Goose SQL 迁移（0001–0007）、sqlc 查询与生成代码
│   ├── persona/                     # Git IR 同步、6 桶跨模型编译器、多目标导出（marker 合并）与语风回归矩阵
│   ├── proxy/                       # OpenAI Chat/Responses 与 Anthropic Messages 透明代理 + SSE TeeStream
│   ├── mcp/                         # 无状态 /mcp、有状态 /mcp/legacy、32 工具、6 资源/模板与 stdio
│   ├── memory/                      # 防御、A-MAC、四路混合召回、L1 图谱治理、词法 Profile 与 Reembed
│   ├── kb/                          # 分类知识档案库（编号档案、渐进式检索、动态 Schema、时间线、提案阀、图谱、导入导出与回滚）
│   ├── dream/                       # Light → REM → Deep 离线做梦引擎、门控、Diff/日记与回滚
│   └── e2e/                         # Phase 1、Phase 2/3 与知识档案库隔离 PG18 端到端验收测试
├── cmd/pavo/main.go                 # 单二进制 CLI 入口
└── web/                             # 本机个人管理员前端控制台（Vite + React + TypeScript，见 web/README.md）
```

## 快速启动

### 1. 准备本地配置

```bash
cd VitaCore
cp -n .env.example .env
```

### 2. 启动 PostgreSQL 18 并验证数据库迁移

```bash
# 启动默认 PG18 (pgvector/pgvector:pg18，兼容 x86_64 与 ARM64)
make up

# 执行数据库迁移（0001–0007）与 sqlc 代码生成检查
make migrate
make sqlc
```

### 3. 接入本机 Embedding 服务

`pavo` 在宿主机运行，默认向 `http://127.0.0.1:11435/v1/embeddings` 请求 `bge-m3-int8`，并把 1024 维向量存入 PostgreSQL。启动现有的本机 Embedding 服务后，可以用以下命令检查接口：

```bash
curl -fsS http://127.0.0.1:11435/v1/embeddings \
  -H 'Content-Type: application/json' \
  -d '{"model":"bge-m3-int8","input":"VitaCore 本地嵌入检查"}'
```

如需使用其他服务，请设置 `PAVO_EMBEDDING_PROVIDER`、`PAVO_EMBEDDING_BASE_URL` 和 `PAVO_EMBEDDING_MODEL`。也可以显式选择已有的独立 Ollama 服务。模型名同时是 PostgreSQL 的向量空间标识，不同的模型或量化版本应使用各自的标识。旧 `bge-m3` 向量保留原标签并继续支持词法召回，切换后不会自动全库改写；需要受控补算历史向量或切换模型空间时，可使用 `./bin/pavo reembed --dry-run` 预览并在确认后执行 `--apply`。服务超时时，召回会回退到词法检索。

### 4. 启动后端、CLI 与管理台前端

```bash
make build          # 构建后端与 CLI 二进制（若本地存在 ./web/dist 或设置 PAVO_WEB_DIST_DIR，/admin/ 自动托管）
# 或一步打包前端并内嵌进单二进制：
make build-with-web
./bin/pavo sync
./bin/pavo serve
```

- 安全与隔离默认策略：
  - 若 `pavo serve` 监听非回环地址（如 `0.0.0.0:8080`、`:8080`），必须设置 `PAVO_MEMORY_API_KEY`，否则 fail-closed 拒绝启动；
  - 建议配置独立的 `PAVO_ADMIN_API_KEY` 区分人类管理员（用于 Web 管理台审批 KB/Dream 提案、分类管理、硬删除、批量导入与租户覆写）与仅具备常规 Agent 权限的 `PAVO_MEMORY_API_KEY`；
  - 工作专用节点可开启 `PAVO_FORCE_WORK_MODE=true`（或请求头 `X-Pavo-Force-Work-Mode: true`），强制屏蔽 `personal_life` 域，调用方传参不可降级。
- 另开终端运行 `./bin/pavo worker` 处理异步抽取与 `dream_run` 队列（按 `PAVO_DREAM_CRON` 自动定时入队干跑，仅暂存待审），或通过 `./bin/pavo mcp-stdio` 接入本地 MCP 客户端。
- 常用治理命令：`pavo kb`（`categories`/`upsert-category`/`delete-category`/`search`/`get`/`create`/`update`/`append`/`delete`/`restore`/`proposals`/`history`/`rollback`/`link`/`graph`/`export`/`import`）、`pavo recall`（含 `--format ephemeral --timeout-ms 200`）、`pavo ingest`、`pavo export-persona`（`--replace-markers` 安全合并外部规则块）、`pavo facts pending|approve|reject|alias|graph`、`pavo graveyard`、`pavo dream`（`--dry-run` / `--async` / `inspect` / `diary` / `accept` / `partial-accept` / `reject` / `rollback`）、`pavo reembed`、`pavo forget`。
- 外部 Agent 接入与历史导入：`integrations/hooks/` 提供 Antigravity、Claude Code、Codex CLI 接入脚本与配置示例；`integrations/cold-sync/` 提供 ChatGPT/Claude 归档离线解析（默认 `--dry-run`）。接入红线见 [INTEGRATION_PITFALLS.md](docs/INTEGRATION_PITFALLS.md)。
- 启动开发期管理台（同源代理转发 `/healthz` 与 `/mcp`）或直接访问 `pavo serve` 托管的 `http://127.0.0.1:8080/admin/`，详见 [web/README.md](web/README.md)：

```bash
cd web
npm install
VITACORE_BACKEND_URL=http://127.0.0.1:8080 npm run dev
```

各阶段规格与验收记录见：
- [Phase 0 & Phase 1 规格与验收门禁](docs/PHASE1_SPEC.md)
- [Phase 2 规格与验收记录](docs/PHASE2_SPEC.md)
- [Phase 3 做梦引擎与管理台前端规格](docs/PHASE3_SPEC.md)
- [个人与 Agent 共享分类知识档案库 (`kb`) 规格与使用指南](docs/KNOWLEDGE_BASE.md)
- [知识档案库后续 P2/P3 演进路线图与待做参考](docs/KB_ROADMAP.md)

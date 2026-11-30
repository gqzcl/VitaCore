# VitaCore (`pavo`)

**VitaCore** 是一个以 **PostgreSQL 18** 为唯一存储核心、以 **Git 托管 Persona IR** 为不可变灵魂底座的跨模型个人 Agent 记忆与人格系统。终端 CLI 与守护进程统一编译为单个 Go 静态二进制 **`pavo`**。

核心目标：**换模型不换人**——在 Claude、GPT、Gemini、DeepSeek、Qwen 及本地模型间自由切换，始终保持同一份双时态记忆、同一套避坑经验（死胡同墓地）以及稳定鲜活的专属人格。

## 目录结构

```text
VitaCore/
├── AGENTS.md                        # Antigravity (agy) 与 Codex 共用的根目录开发契约
├── .agents/rules/                   # 模块级细分工程约束（PG18 / 代理编译 / 安全治理）
├── docs/
│   ├── ARCHITECTURE.md              # 统一架构与详细功能设计（融合两份报告与脱敏人格）
│   ├── SYNTHESIS_DIFF.md            # 两份研究报告取长补短与查漏补缺记录
│   ├── PHASE1_SPEC.md               # Phase 0 & Phase 1 任务清单与 SLO 验收门槛
│   └── VITA_PERSONA_GUIDE.md        # 脱敏人格设定与防 OOC 校验参考
├── persona-repo/                    # L0 Git 托管人格仓库（运行时只读挂载 :ro）
├── deploy/docker-compose.yml        # PostgreSQL 18 + 可选 PGroonga/ParadeDB/Ollama
├── internal/
│   ├── core/contracts.go            # 零依赖核心领域接口契约
│   └── store/                       # Goose SQL 迁移 + sqlc 查询
└── cmd/pavo/main.go                 # 单二进制 CLI 骨架
```

## 快速启动（对接 Google Antigravity `agy`）

### 1. 初始化本地 Git 仓库
```bash
cd VitaCore
cp .env.example .env
git init
git add .
git commit -m "chore: bootstrap VitaCore starter pack"
```

### 2. 启动 PostgreSQL 18 并验证数据库迁移
```bash
# 启动默认 PG18 (pgvector/pgvector:pg18，兼容 x86_64 与 ARM64)
make up

# 执行数据库迁移（需本机安装 goose 与 sqlc，或交给 agy 自动安装执行）
make migrate
make sqlc
```

> 可选中文检索扩展 Profile：
> - 推荐中英混合（零 AGPL 顾虑）：`docker compose -f deploy/docker-compose.yml --profile pgroonga up -d`
> - 可选严格 BM25（ParadeDB，注意 AGPL 与 x86_64 优先）：`docker compose -f deploy/docker-compose.yml --profile paradedb up -d`
> - 可选本地 Ollama（运行 `bge-m3`）：`docker compose -f deploy/docker-compose.yml --profile local-embed up -d`

### 3. 在 `agy` 中开始开发
在 `VitaCore` 目录启动 `agy` 后：
1. 执行 `/context` 确认根目录 `AGENTS.md` 与 `.agents/rules/*.md` 已自动挂载。
2. 进入 `/plan` 模式，输入以下首轮提示词启动 Phase 1：
   > 请阅读 `@docs/PHASE1_SPEC.md`、`@internal/core/contracts.go` 和 `@internal/store/migrations/0001_init_pg18.sql`，先完成 `go mod tidy` 与 `sqlc generate`，再给出 Phase 1（L0 Git 同步 + PG18 仓储实现 + OpenAI 透明代理 + MCP 2026 基础工具 + 异步抽取队列）的分步实现计划。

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
├── deploy/docker-compose.yml        # PostgreSQL 18 + 可选 PGroonga/ParadeDB
├── internal/
│   ├── core/contracts.go            # 零依赖核心领域接口契约
│   └── store/                       # Goose SQL 迁移 + sqlc 查询
└── cmd/pavo/main.go                 # 单二进制 CLI 入口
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

# 执行数据库迁移（需本机安装 goose 与 sqlc，或交给 agy 自动安装执行）
make migrate
make sqlc
```

### 3. 接入本机 Embedding 服务

`pavo` 在宿主机运行，默认向 `http://127.0.0.1:11435/v1/embeddings` 请求 `bge-m3-int8`，并把 1024 维向量存入 PostgreSQL。启动现有的本机 Embedding 服务后，可以用以下命令检查接口。

```bash
curl -fsS http://127.0.0.1:11435/v1/embeddings \
  -H 'Content-Type: application/json' \
  -d '{"model":"bge-m3-int8","input":"VitaCore 本地嵌入检查"}'
```

如需使用其他服务，请设置 `PAVO_EMBEDDING_PROVIDER`、`PAVO_EMBEDDING_BASE_URL` 和 `PAVO_EMBEDDING_MODEL`。也可以显式选择已有的独立 Ollama 服务。模型名同时是 PostgreSQL 的向量空间标识，不同的模型或量化版本应使用各自的标识。旧 `bge-m3` 向量保留原标签并继续支持词法召回，切换后不会自动补算为 INT8 向量。服务超时时，召回会回退到词法检索。

### 4. 启动与检查

```bash
make build
./bin/pavo sync
./bin/pavo serve
```

另开终端运行 `./bin/pavo worker` 处理异步队列，或通过 `./bin/pavo mcp-stdio` 接入本地 MCP 客户端。当前验收范围见 [Phase 1 规格](docs/PHASE1_SPEC.md)。

# AGENTS.md — VitaCore (`pavo`) 开发契约

## 项目定位
VitaCore 是以 **PostgreSQL 18** 为唯一持久化核心的跨模型个人 Agent 记忆与人格系统，单 Go 二进制 `pavo` 同时提供 CLI、HTTP/MCP 双轨网关与异步 Worker。
- 完整架构（已融合两份研究报告与脱敏人格蓝本）：`docs/ARCHITECTURE.md`
- 融合取舍与查漏补缺清单：`docs/SYNTHESIS_DIFF.md`
- 当前里程碑与验收门槛：`docs/PHASE1_SPEC.md`
- 模块细分约束：`.agents/rules/*.md`

## 固定技术栈
- 语言：Go 1.24+，标准库 `net/http` + `spf13/cobra`
- 数据库驱动与代码生成：`jackc/pgx/v5` + `pgvector/pgvector-go` + `sqlc` + `pressly/goose`
- MCP 协议：`github.com/modelcontextprotocol/go-sdk`（无状态 MCP 2026-07-28 Streamable HTTP + `/mcp/legacy` + `stdio`）
- 存储底座：PostgreSQL 18（`pgvector 0.8+` `halfvec` + `btree_gist` + `pg_trgm` + 可插拔中文检索后端 `fts_simple_trgm` / `pgroonga` / `pg_search`）

## 不可违背的工程铁律
1. **L0 物理只读边界**：`persona-repo/` 仅允许人类通过 Git Commit/PR 修改，运行时容器只读挂载（`:ro`）。严禁编写任何允许 Agent、MCP 工具或 Worker 修改/删除 L0 的代码。
2. **PG18 与双时态语法约束**：
   - 全文 `tsvector` 生成列必须显式写 `STORED`（PG18 默认 `VIRTUAL` 不可建索引）。
   - 主键统一使用 PG18 原生 `uuidv7()`。
   - 双时态开放上界必须使用 `NULL`（`tstzrange(now(), NULL, '[)')`），**禁止写 `'infinity'`**（否则 `upper_inf()` 返回 `false` 导致索引与约束失效）。
   - 向量列声明无固定维度的 `halfvec`，按 `embedding_model` 建部分表达式 HNSW 索引；检索事务内必设 `SET LOCAL hnsw.iterative_scan = relaxed_order;`。
3. **中文无损去重哈希**：`turn_chain_hash` 与墓碑 `canonical_key_hash` 必须基于 NFC 规范化完整 UTF-8 计算 SHA-256，严禁剥离非 ASCII 字符。
4. **热路径零阻塞与 200ms 熔断**：
   - 透明代理 SSE 必须零缓冲逐包 Flush（`X-Accel-Buffering: no`）。
   - 写路径仅在单事务内原子写入 `conversation_turns` + `memory_jobs`，严禁在 HTTP 主链路同步调用抽取 LLM。
   - 记忆召回路径强制 200ms 硬超时熔断：数据库或 Embedding 抖动时优雅降级透传静态 L0 壳，绝不阻断对话。
5. **Split-Prefix KV Cache 与 MemDrift 隔离**：
   - 静态前缀（Tools → 编译 L0 壳 → 静态基底锚点）锁死在缓存断点前，严禁混入动态时间戳或召回记忆。
   - 瞬态记忆与动态 Few-shot 统一附着在最新 user 消息尾部，下轮入库与历史归一化时必须剥离（防回环再摄入与缓存击穿）。
   - `work_*` 模态或携带代码/运维工具时，代码层硬性屏蔽 `personal_life` 域记忆（防 MemDrift）。
6. **数据访问层规范**：任何表结构变更必须新增 Goose SQL 迁移并运行 `sqlc generate`，禁止手改 `internal/store/sqlcgen/`。

## 目录边界
- `cmd/pavo/`：CLI 与进程入口（`serve`, `worker`, `mcp-stdio`, `sync`, `recall`, `dream`, `graveyard`, `forget`）
- `internal/core/`：零外部依赖的领域模型与接口契约（所有包以此对齐）
- `internal/store/`：Goose 迁移、sqlc 查询与生成代码
- `internal/persona/`：Git IR 同步、跨模型编译器、滞回切档、五大模型补丁、A-Anchor
- `internal/proxy/`：OpenAI Chat/Responses + Anthropic 透明代理、SSE TeeStream、跨模型历史净化器
- `internal/mcp/`：MCP 2026-07-28 无状态服务与最小权限工具注册
- `internal/memory/`：Memory Defense、A-MAC 准入过滤、四路混合召回、6 桶预算打包、异步抽取与三阶段做梦引擎

## 标准验证命令
- 启动本地 PG18：`make up`
- 执行数据库迁移：`make migrate`
- 生成 sqlc 代码：`make sqlc`
- 运行单元测试：`make test`
- 静态构建二进制：`make build`

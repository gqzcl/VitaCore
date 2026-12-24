# AGENTS.md — VitaCore (`pavo`) 开发契约

## 项目定位
VitaCore 是以 **PostgreSQL 18** 为唯一持久化核心的跨模型个人 Agent 记忆与人格系统，单 Go 二进制 `pavo` 同时提供 CLI、HTTP/MCP 双轨网关与异步 Worker。
- 总体系统架构与持久层边界：`docs/ARCHITECTURE.md`
- 个人与 Agent 共享知识档案库契约与使用手册：`docs/KNOWLEDGE_BASE.md`
- 跨平台接入与多客户端防踩坑规范：`docs/INTEGRATION_PITFALLS.md`
- 模块细分约束：`.agents/rules/*.md`

## 固定技术栈
- 语言：Go 1.24+，标准库 `net/http` + `spf13/cobra`
- 数据库驱动与代码生成：`jackc/pgx/v5` + `pgvector/pgvector-go` + `sqlc` + `pressly/goose`
- MCP 协议：`github.com/modelcontextprotocol/go-sdk`（无状态 MCP 2026-07-28 Streamable HTTP + `/mcp/legacy` + `stdio`）
- 存储底座：PostgreSQL 18（`pgvector 0.8+` `halfvec` + `btree_gist` + `pg_trgm` + 可插拔中文检索后端 `fts_simple_trgm` / `pgroonga` / `pg_search`）

## 不可违背的工程铁律
1. **记忆归属模型与 L0 人格边界（Agent-Owned Memory / Human-Owned L0）**：
   - L1/L2 记忆归属于模型自主维护：无排他冲突的记忆写入默认直接生效（`verified`），模型可通过 `update_memory` 在对话中自纠更新既有记忆（不写阻塞墓碑）；仅排他事实冲突进入 `candidate`、不可信外部工具/运行时来源隔离为 `quarantined`；Web `/admin/` 记忆流水与待审队列供人类事后查看、修改或裁决。
   - 严禁编写任何允许 Agent、MCP 工具或异步 Worker 修改/删除 `persona-repo/`、覆盖 MCP 工具描述或切换全局激活情境的代码；仅人类管理员可通过独立受 `PAVO_ADMIN_API_KEY` 保护的 `/admin/api/persona`、`/admin/api/runtime-mode` 与 `/admin/api/mcp-tools` 端点（或直接 Git Commit/PR）编辑并热同步 L0、默认情境与工具描述。
2. **PG18 与双时态语法约束**：
   - 全文 `tsvector` 生成列必须显式写 `STORED`（PG18 默认 `VIRTUAL` 不可建索引）。
   - 主键统一使用 PG18 原生 `uuidv7()`。
   - 双时态开放上界必须使用 `NULL`（`tstzrange(now(), NULL, '[)')`），**禁止写 `'infinity'`**（否则 `upper_inf()` 返回 `false` 导致索引与约束失效）。
   - 向量列声明无固定维度的 `halfvec`，按 `embedding_model` 建部分表达式 HNSW 索引；检索事务内必设 `SET LOCAL hnsw.iterative_scan = relaxed_order;`。
3. **中文无损去重哈希**：`turn_chain_hash` 与墓碑 `canonical_key_hash` 必须基于 NFC 规范化完整 UTF-8 计算 SHA-256，严禁剥离非 ASCII 字符。
4. **热路径零阻塞与 200ms 熔断**：
   - 写路径仅在单事务内原子写入 `conversation_turns` + `memory_jobs`，严禁在 HTTP 主链路同步调用抽取 LLM。
   - 记忆召回路径强制 200ms 硬超时熔断：数据库或 Embedding 抖动时优雅降级透传静态 L0 壳，绝不阻断对话。
5. **Split-Prefix KV Cache 与 MemDrift 隔离**：
   - 静态前缀（Tools → 编译 L0 壳 → 静态基底锚点）锁死在缓存断点前，严禁混入动态时间戳或召回记忆。
   - 瞬态记忆与动态 Few-shot 统一附着在最新 user 消息尾部，下轮入库与历史归一化时必须剥离（防回环再摄入与缓存击穿）。
   - `work_*` / `isolation_policy: work_isolated` 模态、携带代码/运维工具或开启 `PAVO_FORCE_WORK_MODE=true` / `X-Pavo-Force-Work-Mode: true` 时，代码层硬性屏蔽 `personal_life` 域记忆与档案（防 MemDrift，调用方不可降级）。
   - HTTP MCP 与 `/internal/*` 按 `PAVO_ADMIN_API_KEY`（`user_explicit` 人类管理员）与 `PAVO_MEMORY_API_KEY`（`assistant_derived` Agent）严格分权，非回环监听无 `PAVO_MEMORY_API_KEY` 拒绝启动。
6. **数据访问层规范**：任何表结构变更必须新增 Goose SQL 迁移并运行 `sqlc generate`，禁止手改 `internal/store/sqlcgen/`。

## 目录边界
- `cmd/pavo/`：CLI 与进程入口（`serve`, `worker`, `mcp-stdio`, `sync`, `export-persona`, `recall`, `ingest`, `reembed`, `facts`, `graveyard`, `dream`, `forget`, `kb`, `fs`）
- `internal/core/`：零外部依赖的领域模型与接口契约（所有包以此对齐）
- `internal/config/` 与 `internal/app/`：配置加载与服务装配接线
- `internal/httpauth/`：HTTP `Origin` 白名单与 API Key 常量时间鉴权公共辅助（供 `mcp` 与 `internalapi` 复用）
- `internal/internalapi/`：受鉴权与严格白名单 CORS 保护的 `/internal/recall` 与 `/internal/ingest` 轻量端点
- `internal/store/`：Goose 迁移、sqlc 查询与生成代码
- `internal/persona/`：Git IR 同步、数据驱动自定义章节与 1..N 情境、跨模型编译器、多目标导出与 marker 合并、滞回切档、压缩重锚定与 A-Anchor
- `internal/vault/`：浏览器端加密密匣独立网页与同源 API
- `internal/oauth/`：无状态 `/mcp` 的单所有者 OAuth 2.1 授权端点
- `internal/mcp/`：MCP 2026-07-28 无状态 `/mcp`、有状态 `/mcp/legacy`、33 工具（普通 Agent；管理员 38 工具，含 `memory_fs`、`update_memory`、18 个 `kb_*` 工具及中文文档目录）、8 只读资源/模板（含 `kb://categories`、`kb://records/{code}`、`skill://{+path}` 与 `vitacore://fs/{+path}`）、Skills over MCP 扩展（`io.modelcontextprotocol/skills`：`skills/list`、`skills/get`、`resources/directory/read`、内置技能与可选 `PAVO_SKILLS_DIR`）、服务端默认情境/`X-Pavo-Mode` 解析与 `stdio`
- `internal/vfs/`：基于 PG18 的只读虚拟 Markdown 文件系统（`ls` / `read` 按行切片 / `grep` 字面与 RE2 正则），挂载 `/INDEX.md`、`/kb`、`/models`、`/memories` 与脱敏交互 `/sessions`，与 200ms 热路径解耦并复用域隔离与披露边界
- `internal/memory/`：Memory Defense、A-MAC 准入过滤、四路混合召回、6 桶预算打包、L1 图谱治理、词法 Profile、异步抽取与 Reembed
- `internal/kb/`：分类知识档案库服务、渐进式混合检索、动态 `field_schema`、时间线日志、提案安全阀、回收站、分类合并与别名、关联图谱、批量导入导出、Unified Diff 与回滚
- `internal/dream/`：Light → REM → Deep 三阶段离线做梦引擎、门控、Diff/日记与单事务回滚
- `internal/e2e/`：端到端与仓库卫生集成验收测试
- `integrations/`：外部 Agent Hooks 脚本/配置示例（`hooks/`）、远程 macOS LaunchAgent 模板与安装脚本（`remote-capture/`，实际采集逻辑已纯 Go 内置 `pavo hook codex` / `antigravity`）、Linux Antigravity 本地采集（`antigravity/`）与 ChatGPT/Claude 历史归档冷同步工具（`cold-sync/`）
- `web/`：本机个人管理员前端控制台（直连 `/healthz`、`/mcp` 与 `/admin/api/*`，遵循 L0 Agent 只读与本机回环可选凭据边界）

## 标准验证命令
- 启动本地 PG18：`make up`
- 执行数据库迁移：`make migrate`
- 生成 sqlc 代码：`make sqlc`
- 运行单元测试：`make test`
- 静态构建二进制：`make build`

## 经验
- 当代码改动完成后，在最后编译并重启本地服务，不需要等用户主动提出重启请求。
- 当功能改动后，需要更新相关文档，包括但不限于用户手册、开发文档、API 文档等。
- 当代码完成修改后，主动提交到 Git 仓库，并推送到 GitHub 远端。

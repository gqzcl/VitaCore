# VitaCore (`pavo`) Phase 0 & Phase 1 开发规格与验收门禁

本文件作为在 Google Antigravity (`agy`) / Codex 中启动研发的第一阶段执行蓝图，聚焦**最小可行双轨闭环（PG18 底座 + L0 Git 同步 + OpenAI 透明代理 + MCP 基础工具 + 异步抽取队列）**，避免初期过度工程化。

## Phase 0：仓库初始化与单库验证（建议 2–3 天）

### 任务清单
- [ ] 启动 `deploy/docker-compose.yml` 中的 `postgres`（PG18），执行 `make migrate` 验证 `0001_init_pg18.sql` 零报错。
- [ ] 执行 `make sqlc` 生成 `internal/store/sqlcgen/` 强类型数据访问代码。
- [ ] 编写双时态数据库集成测试 `internal/store/bitemporal_test.go`：
  - 验证同一实体的单值互斥谓词（`lives_in`）在 `verified` 状态下并发插入重叠 `valid_period` 时，PG18 `excl_kg_edges_bitemporal_exclusive` 约束 100% 报错拦截。
  - 验证先截断旧边上界为 `t1` 再插 `[t1, NULL)` 新边成功，且 `upper_inf(valid_period)` 为 `true`。
  - 验证非破坏性历史时间旅行查询 `valid_period @> t0` 仍能准确查回旧事实。

## Phase 1：最小可行双轨底座 MVP（建议 2–3 周）

### 模块 1：`internal/persona`（L0 Git 同步与单/双模型编译器）
- [ ] 实现 `SyncFromGit`：读取 `persona-repo/` 下的 `persona.ir.yaml`、`immutable_rules.yaml`、`modes.yaml`、`style_anchors.yaml` 与 `patches/model_patches.yaml`，计算规范化 `canonical_hash`，原子写入 `persona_revisions` 与 `style_anchors` 并激活。
- [ ] 实现 `pavo sync` CLI 子命令。
- [ ] 实现初版 `PersonaCompiler.Compile`：输出严格分离的 `StaticSystemShell`（Bucket 2+3）与 `EphemeralTailText`（Bucket 5），先完整覆盖 OpenAI (`developer`/`instructions`) 与 DeepSeek/Qwen (`system`)，预留 Claude/Gemini 渲染器。

### 模块 2：`internal/memory`（防御、四路检索与异步队列）
- [ ] 实现 `MemoryDefense`：
  - 确定性剥离 Unicode Tag 隐形字符（`U+E0000`–`U+E007F`）与零宽混淆符；
  - 至少 20 条高频密钥/私钥/Token 正则与高熵脱敏规则；
  - 剥离 `<vitacore_ephemeral>...</vitacore_ephemeral>` 瞬态块；
  - 基于 NFC 规范化完整 UTF-8 计算链式 SHA-256（单测必须验证纯中文不同句子绝不哈希碰撞）。
- [ ] 实现 Embedding 客户端（默认使用本机 OpenAI 兼容 `/v1/embeddings` 的 `bge-m3-int8`，也支持显式配置独立的 Ollama）。
- [ ] 实现 `Retriever.Recall`：
  - 强制 `200ms` `context.WithTimeout` 熔断降级；
  - `work_*` 模态或 `HasWorkTools == true` 时硬性剔除 `personal_life`；
  - 事务内设置 `hnsw.iterative_scan = relaxed_order` 调用 `HybridRecallBgeM3`；
  - 执行 Token 预算裁剪并拆分为 `ExplicitFacts` 与 `SubconsciousHints`。
- [ ] 实现 `pavo worker`：基于 `ClaimNextJob`（`SKIP LOCKED`）+ `LISTEN memory_jobs_wakeup` + 3 秒兜底轮询 + Reaper 超时回收，执行 A-MAC 规则预筛与轻量 LLM 抽取（落盘 L2 情景与 L1 候选边 + `one_sentence_sum`）。

### 模块 3：`internal/proxy`（OpenAI 透明代理）
- [ ] 实现 `POST /v1/chat/completions` 透明反向代理：
  - 支持 `X-Memory-Api-Key`、`X-Memory-Scope`、`X-Persona-Mode`、`X-Memory-Bypass: true`；
  - 剥离历史中的 `<vitacore_ephemeral>` 块，编译并注入稳定前缀 + 瞬态尾注；
  - 实现零缓冲 `TeeStream`（`X-Accel-Buffering: no`，逐 chunk `Flush`）；
  - 流结束后在独立后台 goroutine 中以短事务原子落盘增量 `conversation_turns` + `EnqueueMemoryJob` + `pg_notify`。

### 模块 4：`internal/mcp`（MCP 2026 基础工具与 stdio）
- [ ] 接入 `github.com/modelcontextprotocol/go-sdk`，同时提供 `POST /mcp`（含 `Origin` 校验与路由头一致性校验）与 `pavo mcp-stdio`。
- [ ] 注册 Phase 1 必备工具：`recall_memory`、`record_insight`、`memory_forget`、`get_persona_context`。
- [ ] 强制服务端签章 `source_trust_tier`，阻断无授权写入与 L0 修改。

## Phase 1 自动化验收门禁（Exit Criteria）
1. **延迟与稳定性**：透明代理附加延迟（不含上游推理）P95 **≤ 150 ms**；关闭 PG 容器模拟故障时，代理在 200ms 内熔断降级并正常返回上游回复（零 500 报错）。
2. **去重与中文安全**：连续 20 轮含中英文混排的多轮对话，数据库 `conversation_turns` 零重复写入，零中文哈希碰撞。
3. **无痕模式**：携带 `X-Memory-Bypass: true` 发送 5 轮对话，数据库零新增轮次、零召回注入、零异步任务。
4. **防 MemDrift**：在 `work_engineering` 模式下检索，预埋的 `personal_life` 域测试记忆召回数为 **0**。
5. **跨端联通**：同时在本地 CLI（`pavo mcp-stdio` 接入 Claude Code/Codex）与任意 OpenAI 客户端（通过 `pavo serve` 代理）写入和读取同一条事实，两端共享同一份记忆。

## 当前验收记录

Phase 1 已集成 CLI、L0 Git 同步与人格编译、OpenAI Chat/Responses 代理、四项 MCP 工具和异步 Worker。全量竞态测试在独立 PostgreSQL 18 测试库通过，包含五项自动化验收测试。代理上游使用本地 HTTP 模拟，抽取使用规则引擎。

已用真实的宿主机 `bge-m3-int8` 服务验证 `pavo mcp-stdio` 写入、PostgreSQL 存储和 `pavo recall` 向量召回。新向量以 `bge-m3-int8` 作为空间标识，旧 `bge-m3` 向量保留原标签。可用 `PAVO_MEMORY_TEST_EMBEDDING_URL` 指向真实服务，并设置 `PAVO_MEMORY_TEST_DATABASE_URL` 指向已迁移的独立测试库，复跑 `TestMemoryDBEmbeddingSpace`。

### 后续工作

- 用真实上游验证 OpenAI 代理和 LLM 联合抽取，并在实际客户端中复核 MCP 与代理共享记忆的工作流。
- 给 L1 事实写入路径生成向量，补齐事实向量召回的覆盖。当前新旧向量空间隔离，历史向量的重算和回填尚未实现。
- 将 PGroonga / ParadeDB 的配置接入实际词法查询。目前运行查询使用 PostgreSQL 原生全文与 trigram。
- 实现后续阶段的 Anthropic 代理、扩展 MCP 工具，以及 `pavo dream` 的离线综合、人工审阅和生命周期更新流程。

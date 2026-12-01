# VitaCore (`pavo`) Phase 2 开发规格与验收记录

本阶段在 Phase 1 最小闭环（基线 `fb50d23`）之上补齐**向量空间维护与 L1 事实嵌入、可插拔词法检索、L1 双时态事实治理与图谱检索、Anthropic Messages 透明代理、完整 MCP 扩展工具与只读资源、有状态 `/mcp/legacy` 兼容，以及上下文压缩重锚定与 6 桶编译预算**。全部后端成果已集成于提交 `d207f6f`。

---

## 数据库与契约扩展

- **新增迁移**：
  - [0003_phase2_3_governance_and_indexes.sql](../internal/store/migrations/0003_phase2_3_governance_and_indexes.sql)：为 `kg_entities` 与活跃 `style_anchors` 补全 `bge-m3-int8` 1024 维部分 `halfvec_cosine_ops` HNSW 索引；补充艾宾浩斯遗忘（`idx_episodes_ebbinghaus`）、候选事实审阅（`idx_edges_candidate_review`）与做梦运行查询（`idx_dream_runs_tenant_time`）索引；新增 `memory_edit_proposals` 表。
  - [0004_alignment_hardening.sql](../internal/store/migrations/0004_alignment_hardening.sql)：为 `retrieval_audit_logs` 补充 `(tenant_id, created_at DESC)` 与 `(tenant_id, request_id)` 索引，为 `memory_tombstones` 补充 `(tenant_id, scope_domain, created_at DESC)` 索引，为 `mental_models` 补充 `(tenant_id, scope_domain, updated_at DESC)` 索引。
- **sqlc 查询与领域契约**：
  - 查询文件：[internal/store/queries/graph_governance.sql](../internal/store/queries/graph_governance.sql)、[recall.sql](../internal/store/queries/recall.sql)、[memory_write.sql](../internal/store/queries/memory_write.sql)
  - 共享契约：[internal/core/phase23.go](../internal/core/phase23.go)（定义 `GovernanceService`、`PersonaCompilerEx`、`VectorEmbedder`、`RetrievalAuditCacheRecorder`、`ReembedRequest/Result`、`GraphQueryRequest/Result`、`CandidateFact`、`FactReviewRequest/Result`、`MemoryBriefing`、`BucketBudgetReport` 等）

---

## 模块清单与实现范围

### 模块 1：检索扩展与向量空间维护 (`internal/memory/lexical.go`, `reembed.go`, `service.go`, `worker.go`)
- **L1 事实边嵌入与向量/规则召回**：
  - `RecordInsight` 与异步 Worker 抽取写入 L1 边与实体时同步生成向量并标注当前 `embedding_model`（默认 `bge-m3-int8`）。
  - 混合召回在支持 L1 事实向量检索的同时，兼顾 `rule_kind IN ('rule','judgment')` 规则向量+词法召回与墓地词法兜底；非 pinned 心智模型按查询关键词匹配后以低配额注入动态尾部（Bucket 5），不污染 Bucket 3 静态前缀缓存。
- **可切换中文词法后端 (`internal/memory/lexical.go`)**：
  - 通过 `PAVO_LEXICAL_BACKEND` 支持 `fts_simple_trgm`（默认）、`pgroonga`、`pg_search`。
  - 默认 `fts_simple_trgm` 免查 `pg_catalog.pg_extension`；非默认后端校验结果带缓存，探测异常时仅降级词法臂而不中断向量/图谱召回；若同时检测到 `pg_search` 与 `vchord_bm25` 并存则显式报错拦截。
- **信任晋升、策略生效与审计遥测**：
  - 跨会话独立复现同一事实时自增 `proof_count` 并于无排他冲突且 `proof_count >= 2` 时晋升为 `corroborated`；非用户原文支撑的纯派生情景摘要在 `worker` 降级为 `candidate`。
  - 召回打包与尾部渲染落实 `mention_policy`：`do_not_mention` 直接拦截、`implicit_only` 强制入 `subconscious_hints`、`explicit_ask_only` 仅在直接问及关键实体时进入显式通道。
  - `retrieval_audit_logs` 按真实通道记录 `access_track`（`mcp` / `openai_proxy` / `anthropic_proxy`）、`target_model`、`persona_commit_sha`、`prefix_cache_key` 与上游返回的 `cache_read_tokens` / `cache_write_tokens`。
- **受控历史向量回填与切换 (`internal/memory/reembed.go` + `pavo reembed`)**：
  - 支持 `--dry-run`（默认仅计数不改库）与 `--apply`（等价 `--dry-run=false`）。
  - 支持按 `--target-model`、`--source-model`、`--tables`（`episodes,edges,rules,tombstones,entities,style_anchors`）、`--batch-size`、`--limit` 分批补算或切换向量空间，**绝不在启动或查询时自动全库重算**。

### 模块 2：L1 双时态事实治理、实体消歧与时间锚定 (`internal/memory/governance.go`, `entities.go`, `temporal.go`)
- **原文有依据有效期提取 (`temporal.go`)**：
  - 基于源对话 `created_at` 锚定相对时间表达，提取有依据的 `valid_from` / `valid_to` 与立场变化 `stance_delta`，并始终保留双时态差异（开放上界用 `NULL`，禁用 `'infinity'`）。
- **实体别名与共现 (`entities.go`)**：
  - 支持别名规范化消歧映射（`kg_entity_aliases`）与共现统计（`kg_entity_cooccurrences`）。
- **候选事实人工审阅与治理 (`governance.go` + `pavo facts`)**：
  - `ListCandidateFacts` / `pavo facts pending [--include-quarantined]`：列出待审/冲突/隔离 L1 候选边及其冲突对照边与原文引证。
  - `ReviewCandidateFact` / `pavo facts approve <edge-id> [--allow-untrusted]` 与 `pavo facts reject <edge-id>`：批准晋升时对互斥排他旧边执行非破坏性上界截断；对低信任来源（`external_tool_untrusted` / `system_runtime`）默认阻断晋升，须显式 `--allow-untrusted`；驳回时关闭 `system_period` 并写入防再生墓碑。
  - `pavo facts alias <canonical-name> <alias-name>`：注册实体别名。
  - `QueryGraph` / `pavo facts graph <query> [--as-of RFC3339] [--depth] [--limit]`：执行 1–2 跳双时态子图扩散并返回种子实体、别名、共现实体及原文引证（`source_quotes`）。
- **记忆简报、心智模型与受控提案**：
  - 实现 `Briefing`（简报汇总）、`GetMentalModel`（按 `topic_slug` 检索 `mental_models`）、`ProposeMemoryEdit`（拒绝 L0 / `persona_revisions` / `style_anchors` 等受保护表，并由服务端强制覆盖写入 `source_trust_tier`）、`ReflectSynthesis`（主题反思综合并暂存提案）。

### 模块 3：Anthropic 透明代理与完整 MCP 扩展 (`internal/proxy/anthropic.go`, `internal/mcp/`)
- **Anthropic Messages 代理 (`POST /anthropic/v1/messages`)**：
  - 解析并净化 Anthropic 对话历史（剥离 `<vitacore_ephemeral>` 块），编译 Split-Prefix 与瞬态尾注并注入请求。
  - 实现零缓冲 SSE `TeeStream` 透传（异常 SSE 事件透传客户端且不误摄入失败流），流结束后异步单事务落盘增量轮次与 `memory_jobs`。
- **有状态 MCP 兼容 (`/mcp/legacy`) 与 2026 路由校验 (`internal/mcp/http.go`)**：
  - `/mcp` 为无状态 Streamable HTTP；`/mcp/legacy` 为有状态兼容端点（30 分钟会话超时，`initialize` 后要求并核验 `Mcp-Session-Id`）。
  - 统一强制 `Origin` 白名单校验（403）、可选 `X-Memory-Api-Key` / Bearer Token 校验（401）、`Mcp-Method` / `Mcp-Name` / `Mcp-Param-*` 路由头一致性校验（400 / `-32020`），以及 `Cache-Control: private, no-store`。
- **完整 12 个 MCP 工具与 4 个只读资源/模板 (`internal/mcp/server.go`, `tools_extended.go`, `resources.go`)**：
  - 只读工具（6）：`recall_memory`、`get_persona_context`、`memory_briefing`、`query_graph`、`check_dead_ends`、`dream_inspect`。
  - 受控写入与任务工具（6）：`record_insight`、`propose_memory_edit`、`memory_forget`、`dream_trigger`、`dream_decide`、`reflect_synthesis`（均零 L0 写权限，敏感写入由服务端签发可信层级）。
  - 只读资源/模板（4）：`persona://l0/{mode}`、`memory://mental-models/{slug}`、`memory://dreams/latest-diary`、`memory://graveyard/active`。

### 模块 4：跨模型人格编译增强 (`internal/persona/`)
- **6 桶硬性 Token 预算与报告 (`CompileWithOptions` -> `BucketBudgetReport`)**：
  - 精确统计 Tools、Shell、Anchors、History、Tail 与 Output Reserve（最小预留 `>= 4096` Token），超预算时仅裁剪动态尾部并记录 `TailTruncated`。
- **上下文压缩重锚定与动态 Few-shot**：
  - 支持 `Compacted = true` 在压缩后首轮强制重锚定 A-Anchor；支持按查询主题注入受控动态 Few-shot 样本。
- **五大模型家族语风回归覆盖 (`internal/persona/regression_test.go`)**：
  - 覆盖 `claude`、`openai`、`gemini`、`deepseek`、`qwen` × 4 种人格模态矩阵测试，校验缓存前缀 key 稳定性与风格防线（如 Claude 提示禁止大写 `CRITICAL`/`MUST` 叫喊指令）。

---

## 自动化验收门禁与当前结果

| 验收范围 | 对应测试与检查 | 结果 |
| --- | --- | --- |
| 词法后端、时间提取、别名与 Reembed | `internal/memory/phase2_test.go`（`TestLexicalBuildersAndExtensions`、`TestExtractTemporalBounds`、`TestPhase2DBFactVectorIsolationAndReembed`、`TestPhase2DBCandidatesTemporalReviewAndGraph`、`TestPhase2DBBriefingAndStagedReflection` 等） | **已通过（PG18 隔离库 + 模拟嵌入）** |
| Anthropic 代理、SSE 流净化与路由鉴权 | `internal/proxy/anthropic_test.go`、`internal/mcp/http_test.go`、`internal/mcp/phase23_test.go` | **已通过** |
| 五大模型家族语风与 6 桶预算回归 | `internal/persona/regression_test.go` | **已通过** |
| Phase 2/3 CLI 与跨模块隔离 PG18 E2E | `internal/e2e/phase23_e2e_test.go`（`TestP23_L1FactEmbeddingAndReembedCLI`、`TestP23_TemporalGovernanceAndGraphCLI`、`TestP23_AnthropicProxyCompactionAndBudget`、`TestP23_MCPFullToolsResourcesAndStatefulLegacy`） | **已通过（`-race` 无竞争无跳过）** |
| 真实外部 LLM 与第三方客户端长链路 | — | **按计划暂缓，待实网环境联调** |

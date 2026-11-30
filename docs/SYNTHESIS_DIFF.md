# 两份研究报告与脱敏人格融合对照（取长补短 & 查漏补缺）

本文记录 VitaCore 最终架构如何整合笔记本《核心人格研究与记录》中的三份来源：**《跨模型Agent记忆与人格架构》（报告 A）**、**《跨模型Agent记忆与人格系统架构》（报告 B）**与**《薇塔人格与说话风格提炼》（人格源）**，并修正单份报告中存在的工程隐患。

## 一、核心互补与融合矩阵

| 架构维度 | 报告 A 的独到长板 | 报告 B 的独到长板 | VitaCore 最终融合决策 |
| :--- | :--- | :--- | :--- |
| **PostgreSQL 中文词法后端** | 指出 ParadeDB `pg_search` 存在 AGPL-3.0 协议与 PG18/ARM64 MPP JoinScan 风险，推荐 **PGroonga** 作为默认中英混合方案 | 详细验证 PG18 内核能力（`uuidv7()`、`STORED` tsvector、`io_method`、`halfvec` 无锁维部分表达式 HNSW 索引） | 以 `pgvector/pgvector:pg18` + `fts_simple_trgm` 为零依赖跨架构默认基线，通过 `LexicalBackend` 适配器支持按需切换 **PGroonga（推荐）** 或 **ParadeDB `pg_search`** |
| **双时态开放区间 SQL（重大排雷）** | 引入 `stance_delta` 立场反转记录、`l1_entity_aliases` 与 `l1_entity_cooccurrences` 三信号共现消歧；但 DDL 误将上界写成 `'infinity'` 与 `upper_inf()` 混用 | 明确使用 `NULL` 作为无界开放上界（`tstzrange(now(), NULL, '[)')`），并设计二维部分 `EXCLUDE USING gist` 约束与 `kg_predicate_registry` | **修复该隐患**：统一采用 `NULL` 无界上界确保 `upper_inf()` 为 `true`；同时吸收报告 A 的实体别名表、共现矩阵与 `stance_delta` |
| **L2 准入控制与遗忘曲线** | 引入 **A-MAC <65ms 两级准入过滤**、情绪唤起度 `arousal`、加权艾宾浩斯公式与四态渐进生命周期（`active → deprioritised → archived → forgotten`）及 `forgotten_sessions` | 引入 NFC 完整 UTF-8 链式哈希去重（避开剥离中文导致碰撞的坑）、`one_sentence_sum`（跨模型净化）与 `memory_tombstones` 防复活墓碑 | 全部融合：线上走 NFC UTF-8 链式哈希去重，异步走 A-MAC 预筛 + 情绪唤起度加权遗忘，防复活同时启用事实级与会话级双墓碑 |
| **L3 规则与死胡同墓地** | 为规则增加 OpenClaw `action_boundary`（生效前提、过期条件、禁忌动作） | 为死胡同墓地设计结构化四元组（`abandoned_approach`, `failure_reason`, `effort_burned`, `working_alternative`）及跨 ≥3 会话复现门槛 | 在 `experience_rules` 中同时落地四元组死胡同结构与 `action_boundary JSONB` |
| **热路径稳定性与防干扰** | 提出 **200ms 硬超时熔断降级**、**6 桶硬性 Token 预算**、**Split Prefix + Ephemeral Tail 尾注剥离**、**滞回锁定切档**与 **防 MemDrift 域硬隔离** | 提出 OpenAI Responses API `store: false` 与每轮重发 `instructions`、**跨模型历史净化器（SUM + 剥离 `reasoning_content`）** 与 **ContextEcho 周期 A-Anchor** | 全部融合至 `pavo` 代理网关与跨模型人格编译器，并同时支持 `/v1/chat/completions`、`/v1/responses` 与 `/anthropic/v1/messages` |
| **MCP 协议与安全** | 强调双代际兼容（2026-07-28 + 2025-11-25）、双载荷（`structuredContent` + `content`）、ToolAnnotations 风险注解与 OAuth 2.1 + RFC 8707 | 明确 2026-07-28 路由头一致性校验（`-32020`）、`Origin` 防 DNS 重绑定、`cacheScope: "private"` 与 `io.modelcontextprotocol/tasks` 异步做梦任务 | 统一采用官方 `modelcontextprotocol/go-sdk` 实现无状态优先 + `/mcp/legacy` + `stdio` |
| **离线“做梦”机制** | 融合 UMAP+HDBSCAN 聚类压缩、OpenClaw 六维加权门控（`minScore >= 0.78`）与心智模型 `maxPriorEntryLossFraction <= 0.25` 守卫 | 细化 `dream_runs` / `dream_proposals` 表、原文引证 JSON、`partial_accept`（`--exclude`）与单事务 `rollback_snapshot` 一键回滚 | 统一为 Light → REM → Deep 三阶段只读暂存状态机，所有高风险变更须经人工 Diff 审阅 |
| **L0 人格内容** | 使用通用占位蓝本 `personal-copilot-alpha` | 使用通用占位蓝本 `林深` | **替换为脱敏后的“小薇”完整 Persona IR**：三层心理结构、六大话术机制、四大情境切档、四条防 OOC 红线与真实语风 Few-shot，彻底零原著世界观绑定 |

## 二、开发实现层面的额外补缺
1. **单二进制 Go 收拢**：两份报告在服务拆分上分别讨论了 Go 网关 + Python Worker 与单二进制形态。结合个人主力开发语言为 Go 的前提，Phase 1–2 先用单 Go 二进制 `pavo` 通过子命令（`pavo serve` / `pavo worker`）同时承载网关与异步任务，大幅降低本地调试与容器编排成本；仅当 Phase 3 需要深度 UMAP+HDBSCAN 科学计算聚类时，再按需外挂轻量 Python sidecar 或直接用 Go 语义近邻聚类实现。
2. **PostgreSQL 扩展与 ARM64 兼容**：默认 Docker Compose 使用官方 `pgvector/pgvector:pg18` 保证在任意 x86_64/ARM64 Linux 环境秒级启动，PGroonga 与 ParadeDB 作为独立 Compose Profile 按需启用。

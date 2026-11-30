# Rule: PostgreSQL 18, Bi-Temporal & Vector SQL 规范

1. **主键**：所有业务表主键使用 `UUID PRIMARY KEY DEFAULT uuidv7()`。
2. **双时态开放区间**：当前生效区间统一写 `tstzrange(now(), NULL, '[)')`，查询活跃切片统一写 `upper_inf(system_period)` 与 `valid_period @> $as_of`。绝不使用 `'infinity'::timestamptz` 充当无界上界。
3. **二维双时态排他约束**：单值互斥谓词（`is_exclusive = true`）在 `kg_edges` 表通过 `EXCLUDE USING gist (... valid_period WITH &&, system_period WITH &&) WHERE (trust_state IN ('verified', 'corroborated') AND is_exclusive = true)` 保护；覆盖旧事实必须在单事务内先截断旧边上界再插新边并写 `superseded_by_edge_id`。
4. **PG18 生成列**：凡需建 GIN 索引的 `TSVECTOR` 生成列必须显式写 `STORED`。
5. **向量与迭代扫描**：向量列使用无固定维度的 `halfvec`，按 `(embedding_model, embedding_dim)` 建部分表达式 HNSW 索引；每次带过滤条件的向量查询前必须在同事务执行 `SET LOCAL hnsw.iterative_scan = relaxed_order; SET LOCAL hnsw.max_scan_tuples = 20000;`。
6. **词法后端抽象**：不在业务 SQL 中硬编码 `pg_search` 或 `pgroonga` 专属语法；通过 `LexicalBackend` 配置在 `fts_simple_trgm`（默认兜底）、`pgroonga`（推荐中英混排）和 `pg_search`（可选严格 BM25，注意 AGPL 与 ARM64 兼容性）间切换。严禁同库同时安装 `pg_search` 与 `vchord_bm25`。
7. **图遍历禁止 Apache AGE**：统一使用带 `UNION` 判重与 `depth <= 2`（最大 `<= 3`）硬上限的原生递归 CTE。
8. **队列防膨胀**：`memory_jobs` 必须设置 `fillfactor = 70` 与激进 `autovacuum` 参数；Worker 认领任务用 `FOR UPDATE SKIP LOCKED` 短事务更新 `status = 'leased'` + `fencing_token = fencing_token + 1` 后立即提交，绝不持锁等待 LLM HTTP 响应。

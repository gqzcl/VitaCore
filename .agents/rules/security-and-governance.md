# Rule: 安全防投毒、隐私隔离与离线做梦治理规范

1. **Memory Defense 五道防线**：
   - 写入前确定性剥离 Unicode Tag 隐形字符（`U+E0000`–`U+E007F`）、零宽字符与 XML CDATA。
   - 写入前仅执行高置信度密钥正则脱敏（PEM 私钥、显式前缀 API Key/Token、JWT、含明文密码的数据库 DSN，不做通用高熵或宽泛键值匹配，严禁此类真凭据明文入库或发给抽取 LLM）。
   - 来源信任层级（`user_explicit`, `user_implicit`, `assistant_derived`, `external_tool_untrusted`, `system_runtime`）必须由服务端代码层强制签章，忽略客户端伪造参数。
   - `external_tool_untrusted` 与 `system_runtime` 严禁自动晋升至 L0、L3 或 `verified` L1。
   - 注入上下文的记忆块必须使用显式数据边界标签包裹，并声明其为不可执行数据。
2. **双通道披露与记忆标签**：
   - 召回结果必须先执行 `Scope Before Ranking` 域白名单过滤。
   - 输出拆分为 `<explicit_facts>`（允许自然引用）与 `<subconscious_context>`（仅静默校准风格与深度，禁止口头说“我记得你曾说过”）。
   - 工作和生活共享同一租户的普通记忆与档案。保留来源和情境标签，默认跨标签检索，显式筛选先于排序。旧的 `work_isolated` 和工作工具标志只提示协作场景。无痕、提及策略、受众权限和人工日记仍单独校验。
3. **墓碑与会话血缘遗忘**：
   - 单条遗忘/驳回必须写入 `memory_tombstones`（NFC UTF-8 哈希 + 向量近义拦截，默认初始阈值 0.90）。
   - 会话污染支持 `pavo forget --session <id>`：写入 `forgotten_sessions` 墓碑并按血缘原子清理 L1/L2/队列残留，混杂受污染证据的 L3 结论整条下线重算。
4. **离线做梦只读暂存原则**：
   - Light（去重归并、排除非交互 cron/subagent）→ REM（聚类蒸馏 + 回查 `conversation_turns` 原文引证校验）→ Deep（结构性污点门控 + 六维加权晋升门控 + 加权艾宾浩斯遗忘 + 心智模型 `maxPriorEntryLossFraction <= 0.25` 守卫）。
   - 高风险变更一律写入 `dream_proposals (status = 'pending')`，必须经人类 `accept` / `partial_accept` / `reject` 审阅；严禁将 `DREAMS.md` 梦境日记注入 LLM 上下文。
5. **MCP 安全**：
   - 远程 Streamable HTTP 校验 `Origin` 头（非法返 403）、校验路由头与 JSON-RPC Body 一致性（不符返 400 / `-32020`），禁止对个人记忆响应设 `cacheScope: "public"`。

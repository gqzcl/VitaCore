# Rule: 透明代理、KV-Cache 前缀与跨模型人格编译器规范

1. **Split Prefix + Ephemeral Tail 布局**：
   - Bucket 1（Tools，按名称 ASCII 排序，会话内仅掩码不增删）
   - Bucket 2（确定性渲染的静态 L0 指令壳 + 底座纠偏补丁，环境日期粒度精确到 `YYYY-MM-DD`）
   - Bucket 3（静态基底 Voice-DNA 锚点 + 锁定项目的静态心智模型，使前缀稳定跨越 1,024–2,048 Token 缓存门槛）
   - `--- CACHE BOUNDARY ---`
   - Bucket 4（跨模型净化后的纯净对话历史，自动剥离过往轮次注入的 `<vitacore_ephemeral>` 块）
   - Bucket 5（本轮瞬态记忆包 `<explicit_facts>` + `<subconscious_context>` + 动态 Few-shot + 条件触发 A-Anchor，硬上限 1,200–1,800 Token）
   - Bucket 6（输出预留 `max_tokens >= 4096`）
2. **OpenAI Responses API 细节**：默认注入 `store: false`；带 `previous_response_id` 续聊时每轮必须重新发送 `instructions`。
3. **跨模型历史净化器**：检测到上游模型家族切换时，保留全部 user 消息与最近 1–2 轮 assistant 回复；将更早异构模型 assistant 长回复替换为 `one_sentence_sum` 中立单句摘要，彻底剥离 `reasoning_content`，并在尾部注入约 80–110 Token 的 A-Anchor。
4. **周期性 A-Anchor 防漂移**：每连续 12–15 轮、每次上下文压缩（Compaction）后首轮、或跨模型切换时自动注入一次 A-Anchor。
5. **滞回切档防抖**：显式 Header（`X-Persona-Mode`）或 `/work` `/casual` 立即切档；自动切档需新模态置信度连续 2 轮 > 0.78 或强工具边界信号才切换静态 L0 壳，避免频繁击穿前缀缓存。
6. **零缓冲 SSE 与熔断**：转发 SSE 时设置 `X-Accel-Buffering: no`、`Cache-Control: no-cache` 并逐 chunk 立即 `Flusher.Flush()`；记忆召回与编译总超时硬限制 200ms，超时降级透传静态 L0 壳。
7. **五大模型反模式自动剔除**：
   - Claude 4.6+/5.x：禁全大写呐喊词（`CRITICAL: MUST`）、禁 Assistant Prefill、禁手动 `<thinking>` 指令。
   - OpenAI 推理模型：用 `developer` 角色与 `reasoning_effort`，禁 “Think step by step”。
   - Gemini 3.8/4：保持 3–4 条结构严格同构的 Few-shot；勿传已忽略的采样参数。
   - DeepSeek V4/R1：剥离外泄 `reasoning_content`；闲聊档收敛思考与篇幅。
   - Qwen3/3.8：严禁同时传 `reasoning_effort` 与 `thinking_budget`；设 `preserve_thinking: false`；开源权重锁定非贪婪采样护栏（禁 `temperature=0`）。

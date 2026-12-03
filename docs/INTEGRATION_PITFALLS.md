# VitaCore (`pavo`) 跨平台接入与防踩坑工程规范

本文档沉淀将 VitaCore 接入 Antigravity、Claude Code、Codex CLI、Remote MCP 云端助手、浏览器脚本或移动端快捷指令时**必须遵守的 4 项工程防线**，避免在实际部署中破坏 L0 只读边界、多端隔离、KV-Cache 稳定性和公网安全。

---

## 1. 严禁全局有状态的 `switch_persona_mode` MCP 工具

- **问题风险**：VitaCore 的 `/mcp` 端点按无状态 Streamable HTTP 设计。若实现一个服务端全局生效的 `switch_persona_mode` 工具，当用户同时在桌面端使用 Codex（工程模态 `work_engineering`）并在其他客户端闲聊（`casual_chat`）时，后一次切换会覆盖全局模态，引发 **MemDrift 域串扰**（把私人生活记忆误漏进研发上下文）或人格语风突然漂移。
- **工程铁律**：
  - 始终保持模态**无状态、按请求传入**：所有 MCP 工具（`bootstrap_session`、`get_persona_context`、`recall_memory`、`query_graph`、`memory_briefing`）与 HTTP 接口均通过每次请求的 `mode` 参数指定当前模态，绝不持久化服务端全局活跃模态。
  - 面向编码 Agent 挂载 `pavo mcp-stdio` 时，默认以 `--trust agent`（隐藏管理员提案审批与硬删工具，写入落 `candidate`）运行，并推荐强制传入 `--mode work_engineering --force-work-mode` 由服务端锁死工作域隔离，避免完全依赖模型自觉传参。
  - 若客户端自身需要持久化切档，应在客户端本地会话状态或项目规则文件中维护，每次请求显式携带 `mode`。

---

## 2. 导出人格时禁止静默覆盖宿主机全局规则文件

- **问题风险**：开发者通常会在全局 `~/.gemini/GEMINI.md`、`~/.claude/CLAUDE.md` 或项目 `AGENTS.md` 中编写项目规范、工作流要求或个人禁用清单。如果 `pavo sync` 或导出命令直接整文件覆写目标路径，极易误删人类维护的其他重要规则。
- **工程铁律**：
  - `pavo sync` 仅负责校验只读 `persona-repo/` 并原子激活 PostgreSQL 投影快照，**绝不写入宿主机或工作区外部规则文件**。
  - 多目标导出拆分为显式命令 **`pavo export-persona`**：
    1. 默认输出到标准输出或独立文件（例如 `--out .agents/rules/vitacore-persona.md`）；
    2. 如需嵌入已有 `GEMINI.md` / `CLAUDE.md` / `AGENTS.md`，必须使用 `--replace-markers` 配合 `<!-- VITACORE:BEGIN -->` 与 `<!-- VITACORE:END -->` 标记块做局部增量替换，完整保留标记块之外的全部原有内容。

---

## 3. 公网暴露 Remote MCP 的路径与鉴权隔离

- **问题风险**：本机 `pavo serve` 单二进制同时挂载了代理网关（`/v1/*`、`/anthropic/*`）、轻量记忆接口（`/internal/*`）、个人管理台（`/admin/`）和 MCP（`/mcp`、`/mcp/legacy`）。若通过 Cloudflare Tunnel、Tailscale Funnel 或反向代理把整个 `127.0.0.1:8080` 直接暴露到公网，会把管理台、代理通道和局部内网接口一并暴露。
- **工程铁律**：
  - **路径白名单**：任何公网反代/隧道层**仅允许转发 `/mcp`**（及按需 `/mcp/legacy`）；**严禁暴露 `/admin/`、`/internal/recall`、`/internal/ingest`、`/v1/*` 与 `/anthropic/*`**。
  - **强制鉴权**：只要开启公网转发，服务端必须配置强随机 `PAVO_MEMORY_API_KEY`（绝不裸奔无鉴权开放个人记忆库），使用 HTTPS 传输，且客户端凭据只能填入平台安全凭据配置栏（禁止发进对话内容）。
  - **严格 CORS 白名单**：`/mcp` 与 `/internal/*` 的 CORS `Access-Control-Allow-Origin` **禁止使用通配符 `*`**，仅精确回显 `PAVO_ALLOWED_ORIGINS` 白名单内匹配的 Origin。

---

## 4. 浏览器扩展或 Hook 注入 `<vitacore_ephemeral>` 的去重与观感防线

- **问题风险**：在桌面代理（轨道 B）之外，如果通过本地 Agent Hooks 或浏览器扩展向大模型注入 `<vitacore_ephemeral>` 记忆块与开场锚点：
  1. 聊天历史里如果连续保留每轮注入的 `<vitacore_ephemeral>`，下一轮回流写入时会导致记忆自我污染与数据库重复放大；
  2. 直接拼接到网页聊天框可见 DOM 中发送，会导致用户聊天记录界面充斥系统标签，影响阅读观感。
- **工程铁律**：
  - 所有注入链路统一使用 `<vitacore_ephemeral>...</vitacore_ephemeral>` 包裹（其中 `explicit_facts` 与 `graveyard_warnings` 附带 `<item id kind scope>` 可操作属性以便修正/遗忘，而 `subconscious_context` 不透出 ID）；`/internal/ingest`、`pavo ingest` 与后台 `MemoryDefense` 在清洗阶段强制调用 `StripEphemeralBlocks` 剥离全部瞬态标签后再做链式去重哈希与抽取，确保**零回环再摄入**。
  - 浏览器前端代理优先拦截请求载荷而非污染可见输入框 DOM；本地 Agent Hooks（`pavo_recall.sh`）强制 200ms 硬超时熔断并在异常或超时时静默返回空字符串且退出码为 `0`，推荐设置 `PAVO_URL` 走常驻 `/internal/recall` 避免冷启动超时，并可设 `PAVO_HOOK_DEBUG=1` 排查问题。
  - 注意客户端回写边界：Claude Code（`Stop` hook）与 Codex（`notify`）支持自动回写；Antigravity 的 `Stop` 事件暂不提供助手回复正文，需依赖 MCP `ServerOptions.Instructions` 引导模型主动调用 `record_insight` / `commit_memory` 或显式 `pavo ingest`。

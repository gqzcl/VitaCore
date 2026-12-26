# VitaCore MCP 审计日志（`PAVO_MCP_AUDIT_PATH`）

VitaCore 提供可选的**本机独立私有 JSONL 审计日志**（默认关闭），用于记录通过 MCP `tools/call` 发起的请求参数、实际返回给模型的 `content`、结构化输出 `structured_content`、入口与实际 `action`、耗时以及错误信息，便于离线分析与调优工具提示词、参数构造和检索质量。

审计日志与 PostgreSQL 记忆库分开存放，VFS 和 MCP 不提供日志读取入口。请把文件放在受控的个人目录，避免纳入仓库、同步盘和采集目录。

---

## 1. 配置与启停

仅想停用某个进程的日志时，显式设置空环境变量 `PAVO_MCP_AUDIT_PATH=` 即可覆盖文件配置。HTTP 客户端也可以对单次请求设置 `X-Pavo-No-Audit: true`。

在环境变量或配置文件（`.env` / `$PAVO_CONFIG` / `~/.config/pavo/env`）中配置以下参数：

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `PAVO_MCP_AUDIT_PATH` | 空（**关闭**） | 审计日志路径或目录。留空即不启用审计日志。 |
| `PAVO_MCP_AUDIT_MAX_SIZE_MB` | `10` | 单文件按大小触发轮转的阈值（单位 MiB，`<= 0` 回退默认值 `10`）。 |
| `PAVO_MCP_AUDIT_MAX_BACKUPS` | `5` | 轮转保留的历史备份份数（`.1` 到 `.N`）。设为 `0` 表示轮转时仅删除旧文件、不保留历史备份；负数或非法值回退默认值 `5`。 |

### 路径与目录判定规则

- **目录模式**：若 `PAVO_MCP_AUDIT_PATH` 以 `/`（或系统路径分隔符）结尾，或指向一个已存在的目录，审计日志写入 `<dir>/mcp-audit.jsonl`。
- **文件模式**：否则视为目标 JSONL 文件路径（例如 `./logs/my-audit.jsonl`）。
- **相对路径基准**：当配置来自 `.env` / `$PAVO_CONFIG` / `~/.config/pavo/env` 且未在环境变量中显式覆盖时，相对路径会相对配置文件所在目录解析（与 `PAVO_PERSONA_REPO_DIR`、`PAVO_SKILLS_DIR` 行为一致），确保在不同工作目录启动 `pavo mcp-stdio` 时写入同一份日志文件。
- **停用与清理**：将 `PAVO_MCP_AUDIT_PATH` 留空并重启服务/客户端即可停用；如需彻底清理历史日志，可手动删除对应的 `.jsonl`、`.jsonl.*` 与 `.jsonl.lock` 文件。

---

## 2. 多进程安全、权限与按大小轮转

`pavo serve`（同时服务无状态 `/mcp` 与有状态 `/mcp/legacy`）与多个并发的 `pavo mcp-stdio` 子进程可以安全地指向同一个 `PAVO_MCP_AUDIT_PATH`：

1. **文件权限**。新目录按 `0700`、新文件按 `0600` 创建。在本机 Linux 上，若已有日志或锁文件是符号链接、非常规文件或允许组和其他用户访问，写入器会跳过该批。
2. **异步写入**。服务先对请求和结果做快照，随后交给容量为 512 的内存队列。请求无需等待磁盘 I/O 或文件锁。队列满时丢弃并计数。正常关闭进程时最多等待 3 秒排空队列。
3. **写入错误**。若路径不可写或存储异常，写入器累计错误计数，MCP 继续响应。
4. **轮转**。Unix 实现使用独立锁文件进行多进程互斥。其他平台应为每个进程配置不同路径。
   - Unix 写入器持有 `<file>.lock` 的独占锁，在同一临界区内完成大小检查、轮转和追加。
   - 写入前在持锁状态下检查当前活跃文件大小：当活跃文件非空且加上待写入行将超过 `PAVO_MCP_AUDIT_MAX_SIZE_MB` 时，触发编号轮转（`.1` → `.2` → ... → `.<MaxBackups>`），并清理超出 `MaxBackups` 的更早备份。

---

## 3. 记录内容与字段说明

每条记录为一行紧凑 UTF-8 JSON（禁用 HTML 转义），主要字段如下：

```json
{
  "ts": "2026-12-20T05:18:04.123456Z",
  "audit_version": 1,
  "pid": 12345,
  "transport": "http_stateless",
  "principal": "memory",
  "session_id": "",
  "client_name": "codex",
  "client_version": "1.0.0",
  "tenant_id": "default",
  "effective_mode": "work_engineering",
  "force_work_mode": true,
  "entry_tool": "vitacore_read",
  "action": "memory_timeline",
  "grouped": true,
  "request_id": "req-1",
  "arguments": {
    "query": "部署验收",
    "limit": 12
  },
  "duration_ms": 14.52,
  "is_error": false,
  "content": [
    {
      "type": "text",
      "text": "经历与关联 · ..."
    }
  ],
  "structured_content": {
    "nodes": []
  },
  "redacted_count": 0,
  "truncated": false
}
```

- **传输与主体**：
  - `transport`：`http_stateless`（`/mcp`）、`http_legacy`（`/mcp/legacy`）、`stdio`（`pavo mcp-stdio`）或 `in_memory`。
  - `principal`：`admin`、`memory`、`anon` 或 `agent`（不记录任何 API Key 或 Bearer Token）。
  - `session_id`：HTTP legacy 为 `Mcp-Session-Id`，stdio/in-memory 为会话 ID（若存在）。
- **入口与实际 action**：
  - 直接调用具名工具时：`entry_tool == action`，`grouped = false`。
  - 通过精简目录分组工具（`vitacore_read`、`vitacore_write`、`vitacore_manage`）调用时：`entry_tool` 为分组入口名，`action` 为内层目标操作名，`grouped = true`，`arguments` 记录内层 `params`（若外层信封解析失败则保留脱敏后的原始外层参数以便排查）。
- **输出与错误**：
  - `content`：记录实际返回给模型的可见内容（文本经脱敏和长度截断；图片/音频等二进制只记录 `type`、`mime_type` 与 `data_bytes`，不落盘二进制字节）。
  - `structured_content`：记录经脱敏后的 `CallToolResult.StructuredContent`。
  - `is_error` / `error`：覆盖路由参数预检失败、Schema 校验失败、未知工具、工具业务错误与协议错误。

---

## 4. 隐私保护与脱敏规则

为避免通过审计日志额外泄露个人数据或凭据，系统按以下规则强制执行静默与脱敏：

1. **默认关闭**：未设置 `PAVO_MCP_AUDIT_PATH` 时不创建任何文件或目录。
2. **隐身模式**。当连接或工具参数的有效策略、运行时默认模式或服务配置指定隐身时，跳过当次审计。工具参数改为普通模式也不能重新开启隐身连接的审计。
3. **显式 Opt-Out**：HTTP 请求携带 `X-Pavo-No-Audit: true`（或 `1` / `yes`）时，跳过当次审计写入。
4. **鉴权头与密钥**
   - 不记录任何 HTTP 请求头原文。
   - 对参数、输出文本与错误消息复用 `memory.Defense` 高置信度密钥正则脱敏（PEM 私钥、显式前缀 API Key/Token、JWT、含明文密码的数据库 DSN 等；不做通用高熵或宽泛键值匹配），并对 HTTP 鉴权头 JSON 键名进行屏蔽（`authorization`、`proxy-authorization`、`x-memory-api-key`、`x-admin-api-key`、`x-api-key`、`cookie`、`set-cookie`）。
5. **密匣（Vault）**
   - `vault_request` 调用（无论直接调用还是通过 `vitacore_write` 分组调用）**完全跳过审计写入**。
   - `vitacore_guide` 传入 `action: "vault_request"` 时屏蔽 `params`；任意文本中出现的 `/vault/#<ticket>` 链接与 `ticket` / `vault_url` 字段均会被替换为 `[REDACTED_VAULT_URL]` / `[REDACTED_VAULT]`。
6. **遗忘与个人隐私域脱敏**：
   - `memory_forget`：对请求中的 `claim` 和 `reason` 内容进行掩码（仅保留长度标记）。
   - `dream_inspect`：对 `narrative_diary`（人类日记）进行掩码。
   - `personal_life` / `diary` 域按结构化标记屏蔽常用正文、摘要和标题等字段，模型可见文本同步脱敏。遇到无法安全逐行替换的多行私人内容时隐藏整段渲染结果。
   - `code_graph` 成功返回源码片段或使用 `text_only=true` 时保留查询参数等元数据，用 `[REDACTED_CODE_GRAPH]` 代替输出，文本和结构化结果均不落日志。
   - `memory_fs` 的 `read` 在可读范围含个人域或日记时只留请求、耗时和遮盖标记，跳过原始正文及结构化副本。显式缩小范围、不含个人标签时记录脱敏后的实际输出。
7. **常见结构化 PII 脱敏**：自动替换文本中的邮箱地址（`[REDACTED_EMAIL]`）、中国大陆手机号（`[REDACTED_PHONE]`）与 18 位身份证号（`[REDACTED_ID_CARD]`），并剥离 Unicode 隐形字符。

---

## 5. 范围与已知限制

在分析与使用审计日志前，请了解以下边界：

1. **仅覆盖 MCP `tools/call`**：不记录 `initialize`、`tools/list`、`resources/read`、`skills/list`、`skills/get`、`resources/directory/read`、`/internal/*`、`/admin/api/*` 以及 `pavo hook codex-capture` 的内部直调。
2. **自由文本中的非模式化个人数据**：若在非 `personal_life` 域（如 `general` 或 `work`）中以自然语言写入未命中固定正则的姓名、住址或自由叙述，审计脱敏无法自动识别此类语义级 PII。
3. **非协议级的口头“不记录”表达**：若用户在普通工具参数中用自然语言表达“不要记录”但仍发起了非 `incognito` 的工具调用，本次调用仍可能被审计（其中的密钥、PII 与 `personal_life` 域内容仍会按规则脱敏）；真正停录请切换至 `incognito` 模式、携带 `X-Pavo-No-Audit: true` 或关闭 `PAVO_MCP_AUDIT_PATH`。
4. **单字段截断与二进制省略**。单个字符串超过 32 KiB 时按 UTF-8 边界截断并标记 `truncated: true`。图片和音频仅记录大小与类型。轮转以完整 JSON 行为单位，单条超大事件可能独占一份超过阈值的文件。
5. **尾部丢失**。极端高并发或底层锁阻塞时，有界队列可能丢弃事件。若进程被强制终止，队列中尚未写入的记录可能丢失。
6. **历史副本**。`memory_forget` 不会改写既有审计文件。若需清除历史副本，先停用日志，在本机单独清理对应的审计文件。
6. **无磁盘静态加密**：本机独立私有文件仅依赖 `0700`/`0600` OS 权限隔离，未对磁盘内容做额外加密；同用户或 `root` 仍可读出已落盘内容。

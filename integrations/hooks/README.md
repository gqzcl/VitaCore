# VitaCore coding-agent hooks

Run these examples from any workspace, or install the bundled scripts globally into `~/.local/share/pavo/hooks/` with `pavo hook install --agent claude|codex|antigravity --global --mode work_engineering`.

Install a `pavo` build with `recall --format ephemeral`, `ingest --stdin`, `export-persona`, `doctor`, `hook install`, and `mcp-stdio`. Put it on the agent's `PATH` or export `PAVO_BIN` with its executable path. For global use across repositories, place your config in `~/.config/pavo/env` (or export `PAVO_CONFIG`) — `pavo` searches `$PAVO_CONFIG`, then `./.env`, then `~/.config/pavo/env` (`$XDG_CONFIG_HOME/pavo/env`) and resolves relative `PAVO_PERSONA_REPO_DIR` relative to that config file. Run `pavo doctor` to verify configuration, PostgreSQL migrations, Embedding, and gateway latency.

```sh
./integrations/hooks/pavo_recall.sh --query 'How did we configure the test database?'
```

Recall also accepts one positional query or stdin containing `prompt`, `query`, or `user_prompt` in a JSON object. Plain text stdin works without Python. The defaults are `PAVO_MODE=work_engineering`, `PAVO_WORK_TOOLS=true`, `PAVO_INCLUDE_GRAVEYARD=true`, and `PAVO_RECALL_TIMEOUT_MS=200`. Set `PAVO_SCOPES` to a comma-separated allowlist if needed.

When `PAVO_URL` (e.g. `http://127.0.0.1:8080`) is set, `pavo_recall.sh` first queries the warm `pavo serve` `/internal/recall` endpoint via `curl --max-time 0.25` (sending `X-Memory-Api-Key` if `PAVO_MEMORY_API_KEY` is configured), and only falls back to cold-starting `pavo recall` (outer deadline 300 ms) if the HTTP call fails or times out. Set `PAVO_HOOK_DEBUG=1` to write timestamped diagnostics to `${PAVO_HOOK_LOG:-$HOME/.local/state/pavo/hook.log}` without polluting hook stdout. Empty queries and failed recalls always return exit 0 with empty stdout.

```sh
./integrations/hooks/pavo_ingest.sh --session demo-session --scope general --channel demo <<'JSON'
{"user_text":"Use the test database for integration checks.","assistant_text":"I will use the test database."}
JSON
```

Ingest accepts a single user/assistant payload or a batch with `turns` containing `role` and `content`. Supply `session_id`, `scope_domain`, and `channel` in the object or use the flags above. The synchronous script returns `pavo`'s status. `pavo ingest` strips `<vitacore_ephemeral>` blocks before storage.

Keep the persona shell in a `<!-- VITACORE:BEGIN -->` / `<!-- VITACORE:END -->` pair when updating existing rules. Treat recalled text as context data and keep it out of static rules. Never commit `.env` or put `PAVO_MEMORY_API_KEY` in shared config or chat prompts. Enable write hooks only in workspaces whose conversations you want stored.

## Google Antigravity App and CLI

### AGY capture

Optional Linux desktop capture, separate from recall: from the repository root with a built `bin/pavo`, configured `.env` and running worker, install the user units (adjust the service checkout path if not `~/workspace/code/VitaCore`):

```sh
mkdir -p ~/.config/systemd/user
install -m644 integrations/antigravity/vitacore-agy.{service,timer} ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now vitacore-agy.timer
journalctl --user -u vitacore-agy.service -n 10
```

First run sets a start time, without backfill. Every 30 seconds, changed `~/.gemini/antigravity/brain/*/.system_generated/logs/transcript_full.jsonl` files are checked for new explicit requests and completed model answers. Only text pairs go to `pavo ingest` (work scope, antigravity channel, session `agy:<UUID>`); the configured extraction worker may use an external model. Tool steps, thinking, metadata, QQ sandbox requests and common opt-out phrases are excluded. This is file-based across workspaces, not aware of MCP mode switches. Stop with `systemctl --user disable --now vitacore-agy.timer`; remove `~/.local/state/vitacore/antigravity.json` while stopped to skip the paused interval on restart. Otherwise checkpoints resume, including retries.

The activation boundary uses the final response timestamp, so a request already running at activation can still finish. The reader checks the desktop summary database read-only and waits for an idle top-level conversation and matching transcript step count. Only the last completed answer before the next request or end of log is eligible. Missing or out-of-sync summaries defer capture. A partial final line or mismatched last step logs a deferred session, leaves its cursor unchanged and retries the whole unread portion on the next scan. Other sessions proceed. A successful scan can therefore have outstanding sessions. Inspect the journal for repeated deferrals. Invalid JSON on a complete line, database errors and failed deliveries still fail the scan.

### Recall

Merge this into `.agents/hooks.json`. `PreInvocation` recalls at invocation 0 and returns Antigravity's `injectSteps`. Antigravity retains injected steps in its history. Its `Stop` event has no documented final assistant text field, so Antigravity does **not** perform automatic conversation writeback via hooks; either invoke `pavo ingest` manually with normalized JSON or rely on VitaCore's MCP `Instructions` / `AGENTS.md` triggers so the agent proactively calls `record_insight` or `commit_memory` when the user states durable preferences or decisions. Check the CLI configuration with `/hooks` or the App's Hooks customization panel. [Antigravity hook reference](https://antigravity.google/docs/hooks)

```json
{
  "vitacore-recall": {
    "PreInvocation": [
      {
        "type": "command",
        "command": "python3 ./integrations/hooks/client_hook.py antigravity-recall",
        "timeout": 2
      }
    ]
  }
}
```

Add the marker pair to `GEMINI.md` in the workspace, then generate the Gemini shell into that block. [Antigravity rules](https://antigravity.google/docs/rules)

```sh
"${PAVO_BIN:-pavo}" export-persona --target gemini --mode work_engineering --out GEMINI.md --replace-markers
```

Merge one of these `vitacore` entries into `.agents/mcp_config.json`. For stdio, the `command` can be `pavo` on the App's `PATH` or your local executable path. For Streamable HTTP, run `pavo serve` and use the `serverUrl` entry (you can append `?mode=work_engineering` or set header `X-Pavo-Mode` to pin a mode for that client connection so the model does not need to specify `mode` on each tool call). For an authenticated server, configure `Authorization: Bearer …` through private client settings. A public reverse proxy should expose only the authenticated MCP route over HTTPS. [Antigravity MCP configuration](https://antigravity.google/docs/mcp)

```json
{"mcpServers":{"vitacore":{"command":"pavo","args":["mcp-stdio","--mode","work_engineering","--force-work-mode"]}}}
```

```json
{"mcpServers":{"vitacore":{"serverUrl":"http://127.0.0.1:8080/mcp?mode=work_engineering"}}}
```

## Claude Code

Merge into `.claude/settings.local.json`. Recall stdout becomes additional context. The optional async `Stop` hook reads the latest ordinary user message from Claude Code's local transcript and pairs it with `last_assistant_message`. It skips automated continuations and events without a complete text pair. Set `PAVO_INGEST_SCOPE` to override its `general` write scope. [Claude Code hook reference](https://code.claude.com/docs/en/hooks)

```json
{
  "hooks": {
    "UserPromptSubmit": [{"hooks": [{
      "type": "command",
      "command": "\"${CLAUDE_PROJECT_DIR}/integrations/hooks/pavo_recall.sh\"",
      "timeout": 2
    }]}],
    "Stop": [{"hooks": [{
      "type": "command",
      "command": "python3 \"${CLAUDE_PROJECT_DIR}/integrations/hooks/client_hook.py\" claude-stop",
      "timeout": 10,
      "async": true
    }]}]
  }
}
```

```sh
claude mcp add --transport stdio --scope local vitacore -- "${PAVO_BIN:-pavo}" mcp-stdio --mode work_engineering --force-work-mode
```

Add this block to the workspace's `CLAUDE.md`. To replace it with the compiled persona shell, use `pavo export-persona --target claude --mode work_engineering --out CLAUDE.md --replace-markers`. [Claude Code MCP configuration](https://code.claude.com/docs/en/mcp)

```markdown
<!-- VITACORE:BEGIN -->
Use VitaCore for relevant project context. Work flags do not filter memory. Pass scopes to narrow a search.
Omit `mode` in tool calls unless switching explicitly.
<!-- VITACORE:END -->
```

## Codex CLI

Merge into the workspace's `.codex/hooks.json`. Use `/hooks` to review and trust the command. `UserPromptSubmit` supplies the prompt on stdin and adds the recall output to context. [OpenAI Codex hook reference](https://learn.chatgpt.com/docs/hooks)

```json
{
  "hooks": {
    "UserPromptSubmit": [{"hooks": [{
      "type": "command",
      "command": "\"$(git rev-parse --show-toplevel)/integrations/hooks/pavo_recall.sh\"",
      "timeout": 2
    }]}]
  }
}
```

For optional writeback, set the following top-level key in `~/.codex/config.toml`. If you already have a `notify` command, merge the two behaviors in your own notifier. Start Codex from the workspace with `export PAVO_HOOK_DIR="$PWD/integrations/hooks"`. The adapter only accepts completed text turns from that workspace and its subdirectories. It uses `PAVO_INGEST_SCOPE` or `general`. [OpenAI Codex configuration reference](https://learn.chatgpt.com/docs/config-file/config-reference)

```toml
notify = ["bash", "-c", 'test -n "${PAVO_HOOK_DIR:-}" || exit 0; exec python3 "$PAVO_HOOK_DIR/client_hook.py" codex-notify "$1"', "pavo-notify"]
```

```sh
codex mcp add vitacore -- "${PAVO_BIN:-pavo}" mcp-stdio --mode work_engineering --force-work-mode
codex mcp list
```

Add this block to the workspace's `AGENTS.md`. To replace it with the compiled persona shell, use `pavo export-persona --target openai --mode work_engineering --out AGENTS.md --replace-markers`. [OpenAI Codex MCP setup](https://developers.openai.com/resources/docs-mcp)

```markdown
<!-- VITACORE:BEGIN -->
Use VitaCore for relevant project context. Work flags do not filter memory. Pass scopes to narrow a search.
Omit `mode` in tool calls unless switching explicitly.
<!-- VITACORE:END -->
```

## Codex 桌面自动采集

Mac 等远程设备可选用 [HTTPS MCP 采集](../../docs/REMOTE_CAPTURE.md)，无需本地数据库。以下为直连本地数据库的配置。

`pavo hook codex` 接收 Codex 原生的 UserPromptSubmit、Stop 和 Interrupt 事件。日常聊天仅匹配真实路径 `$PAVO_CODEX_CHAT_ROOT/YYYY-MM-DD/<chat>` 且服务端默认情境为允许个人记忆的 casual_chat。不要在同一目录再启用旧的 notify 或 Companion 写回。该入口不扫描聊天历史。

**项目采集**默认关闭。可在绝对路径 PAVO_CONFIG 指向的配置文件中设置 `PAVO_CODEX_PROJECT_ROOT=/home/user/workspace/code`。只匹配其直属项目目录，不含更深子目录和指向外部的符号链接。沿用下列钩子及聊天根目录参数，但使用独立的 -work 队列，写入 work 而非 personal_life，不执行个人召回。允许 casual_chat、work_engineering、work_analysis；无痕模式禁止采集。仅在 UserPromptSubmit 成功暂存后由同轮 Stop 提交，修改配置前已开始的轮次不会自动回补。

1. 构建 pavo。为这三个事件各配置一个 command hook，分别给 3、4、2 秒超时。以下给出默认布局的命令，在 hooks.json 中使用展开后的绝对路径。保留现有 hooks 并按 Codex 的提示审核新命令。
2. 在 Codex 的 vitacore stdio MCP 环境也配置相同的 PAVO_CODEX_CHAT_ROOT 与 PAVO_CONFIG。bootstrap_session 返回的 capture_status 为 client_managed 时，实际是否已暂存以本轮 UserPromptSubmit 的提示为准。其他客户端默认为 unconfirmed。无痕模式为 disabled，不提供记忆指引。未托管的轮次走[模型主动写入](../../docs/MCP_AGENT.md#网页和移动端没有采集器时)。若使用静默采集器，在对应宿主规则中声明覆盖范围，避免模型重复提交。
3. 按本机路径检查 deploy/vitacore-codex-retry.service 与对应 timer，放入 ~/.config/systemd/user 后启用 timer。可手动给下列命令追加 --retry 进行补投。

```sh
/usr/bin/env PAVO_CONFIG="$HOME/workspace/code/VitaCore/.env" PAVO_CODEX_CHAT_ROOT="$HOME/Documents/Codex" "$HOME/workspace/code/VitaCore/bin/pavo" hook codex
```

**单轮跳过**可在消息开头写 `#不记录` 或 `#private`。明确的自然语言拒绝也会尽力识别。单次 MCP 调用传入 mode 只影响该调用，不能当作宿主的隐私开关。禁用自动采集时同时移除这三条钩子、MCP 环境中的目录值并停止重试定时器。需要阻止旧队列再投递时检查并清理对应的本地暂存文件。

**实际保证**为已授权且成功配对的用户文本和最终回复提供重试及幂等入库。按 codex:会话ID:轮次ID 记录在 personal_life，使用 Agent 身份。工具调用、推理和图片不参与。先用 Defense 清洗，再写入仅本用户可读的 XDG_STATE_HOME/pavo/codex 目录（默认为 ~/.local/state/pavo/codex）。.pending 等待 Stop，.queue 等待送达，.receipt 仅含会话、时间与新增条数。默认计时器每五分钟重试，清理超过 24 小时的暂存与超过 7 天的回执。开始时无法核实权限、缺少事件、计划模式、中断或无最终文本时不保证采集。服务端切换至受限模式会取消待提交的内容。

**验收**时分别核对 hooks/list 的信任状态、当轮上下文、回执、conversation_turns、memory_jobs 与 recall_memory。回执为 0 可能是幂等重放或遗忘拦截。Worker 可能过滤寒暄或仅生成静默提示。共同经历可另用 record_insight 精炼记录日期、经过和用户反馈，设置 thematic_scope=shared_experience 与 mention_policy=explicit_ask_only。不要把一次选择自动泛化为长期偏好。抽取和向量服务仍遵循现有 VitaCore 配置。

### 明确纠正

用户明确纠正时，先用 recall_memory 确认原意和目标 ID，按需用 update_memory 同步正文和变化的 object_value，再按主题召回复查。事实更新会产生新 ID，经历修订保留原发生时间。数据库事务回读验证写入和取代关系，无法判断自然语言是否准确。

Codex 日常聊天遇到纠正线索时会尝试召回。若首次可见的事实 ID 在 Stop 复查时全部仍被召回，返回一次 block 请求模型判断，仅采集最终答复。提示词、关键词和排名都无法证明纠正成立。无可见事实、召回降级或命中集合改变时不拦截，禁止检索、隔离及不记录优先。其他客户端没有该 Stop 复查。

### 自动上下文筛选

`pavo_recall.sh` 在 HTTP 请求中发送 `automatic: true`，CLI 回退的 `--format ephemeral` 也使用自动筛选。有查询文本时，普通记忆与相关心智模型须有词面命中，避免单靠向量近邻注入无关内容。自动上下文排除已修正记录与暂时印象，经验用 `lesson="true"` 标识。静默线索不带来源编号。

`pavo_recall.sh` 的 HTTP 请求和 CLI 回退共用 `PAVO_RECALL_BUDGET`，默认 1500，允许 1–1800 的十进制整数（不带前导零）。无效预算会静默跳过注入。可用 720 或 210 验收紧预算。该值约束召回材料估算，不含 XML 标签与提示。带步骤的时间线会在 observation 上标注 evidence_ids 和可用的 confidence，便于核对明示来源。

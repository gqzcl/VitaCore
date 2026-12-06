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
Use VitaCore for relevant project context (bound to work isolation via mcp-stdio flags).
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
Use VitaCore for relevant project context (bound to work isolation via mcp-stdio flags).
Omit `mode` in tool calls unless switching explicitly.
<!-- VITACORE:END -->
```

#!/usr/bin/env python3
"""Translate native coding-agent events to the shared VitaCore hooks."""

import argparse
import json
import os
from pathlib import Path
import subprocess
import sys


HOOKS = Path(__file__).resolve().parent


def nonempty(value):
    return isinstance(value, str) and bool(value.strip())


def recall(event):
    if event.get("hookEventName") != "PreInvocation" or event.get("invocationNum") != 0:
        return {}
    prompt = event.get("lastUserInput")
    if not nonempty(prompt) or "qq-cat-sandbox" in prompt:
        return {}
    result = subprocess.run(
        [str(HOOKS / "pavo_recall.sh")], input=json.dumps({"prompt": prompt}),
        capture_output=True, encoding="utf-8", timeout=1, check=True,
    )
    if not result.stdout.strip():
        return {}
    return {"injectSteps": [{"systemMessage": {"systemMessage": result.stdout}}]}


def latest_claude_prompt(path):
    """Read the latest ordinary user message from a Claude Code JSONL transcript."""
    transcript = Path(path).expanduser()
    if not transcript.is_file():
        return ""
    prompt = ""
    with transcript.open(encoding="utf-8") as records:
        for line in records:
            try:
                record = json.loads(line)
            except ValueError:
                continue
            if not isinstance(record, dict) or record.get("type") != "user":
                continue
            if any(record.get(key) for key in ("isMeta", "isSidechain", "isCompactSummary")):
                continue
            message = record.get("message")
            if not isinstance(message, dict) or message.get("role") != "user":
                continue
            content = message.get("content")
            if isinstance(content, str):
                prompt = content
            elif isinstance(content, list):
                if any(isinstance(block, dict) and block.get("type") == "tool_result"
                       for block in content):
                    continue
                prompt = "\n".join(
                    block["text"] for block in content if isinstance(block, dict)
                    and block.get("type") == "text" and nonempty(block.get("text"))
                )
    return prompt


def ingest(client, session_id, user_text, assistant_text):
    if not all(nonempty(value) for value in (session_id, user_text, assistant_text)):
        return
    payload = {
        "session_id": f"{client}:{session_id}",
        "scope_domain": os.environ.get("PAVO_INGEST_SCOPE") or "general",
        "channel": client,
        "user_text": user_text,
        "assistant_text": assistant_text,
    }
    subprocess.run(
        [str(HOOKS / "pavo_ingest.sh")], input=json.dumps(payload), text=True,
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=5,
    )


def claude_stop(event):
    if event.get("hook_event_name") != "Stop" or event.get("stop_hook_active"):
        return
    session_id = event.get("session_id")
    path = event.get("transcript_path")
    answer = event.get("last_assistant_message")
    if all(nonempty(value) for value in (session_id, path, answer)):
        ingest("claude-code", session_id, latest_claude_prompt(path), answer)


def codex_notify(event):
    if event.get("type") != "agent-turn-complete":
        return
    cwd = event.get("cwd")
    # Codex's user-level notify also runs in unrelated projects.
    if not nonempty(cwd):
        return
    workspace = HOOKS.parent.parent
    cwd = Path(cwd).resolve()
    if cwd != workspace and workspace not in cwd.parents:
        return
    prompts = event.get("input-messages")
    if isinstance(prompts, list):
        user_text = "\n".join(prompt for prompt in prompts if nonempty(prompt))
        ingest("codex", event.get("thread-id"), user_text, event.get("last-assistant-message"))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("event", choices=("antigravity-recall", "claude-stop", "codex-notify"))
    parser.add_argument("notification", nargs="?")
    args = parser.parse_args()
    response = {}
    try:
        raw = json.loads(args.notification or "null") if args.event == "codex-notify" else json.load(sys.stdin)
        if isinstance(raw, dict):
            if args.event == "antigravity-recall":
                response = recall(raw)
            elif args.event == "claude-stop":
                claude_stop(raw)
            else:
                codex_notify(raw)
    except (OSError, RuntimeError, ValueError, subprocess.SubprocessError):
        pass
    if args.event == "antigravity-recall":
        print(json.dumps(response))


if __name__ == "__main__":
    main()

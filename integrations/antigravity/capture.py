"""Forward newly completed Antigravity desktop exchanges to local VitaCore."""

import datetime
import json
import os
from pathlib import Path
import re
import sqlite3
import subprocess
import sys
import time


HOME = Path.home()
ROOT = Path(__file__).resolve().parents[2]
BRAIN = HOME / ".gemini/antigravity/brain"
STATE = HOME / ".local/state/vitacore/antigravity.json"
SKIP = re.compile(r"qq-cat-sandbox|不要(?:记住|记录|保存)|别(?:记住|记录|保存)|不入库|无痕模式|/incognito|do not (?:remember|record|save)|don't (?:remember|record|save)", re.I)


class TranscriptPending(ValueError):
    """Wait for a complete, synchronized transcript before sending any pair."""


def exchanges(lines, since, cursor, expected=None):
    pending = None
    candidate = None
    index = -1
    for line in lines:
        if not line.endswith(b"\n"):
            if expected is not None:
                raise TranscriptPending("partial transcript")
            return
        step = json.loads(line)
        index = step["step_index"]
        if index <= cursor:
            continue
        kind = step["type"]
        if kind == "USER_INPUT":
            if candidate:
                yield candidate
            candidate = None
            pending = None
            if step.get("source") != "USER_EXPLICIT" or step.get("status") != "DONE":
                continue
            content = step.get("content") or ""
            body, end, _ = content.partition("</USER_REQUEST>")
            if end and body.startswith("<USER_REQUEST>"):
                request = body.removeprefix("<USER_REQUEST>").strip()
                if request and not SKIP.search(request) and not request.startswith(("<!--", "#private", "#不记录")):
                    pending = request
        elif pending and kind == "PLANNER_RESPONSE" and step.get("source") == "MODEL":
            candidate = None
            answer = (step.get("content") or "").strip()
            if (answer and step.get("status") == "DONE" and not step.get("tool_calls")
                    and datetime.datetime.fromisoformat(step["created_at"]).timestamp() >= since):
                candidate = index, pending, answer, step.get("model", "")
        elif kind in ("ERROR_MESSAGE", "SYSTEM_MESSAGE", "GENERIC"):
            candidate = None
    if expected is not None and index + 1 != expected:
        raise TranscriptPending(f"transcript not synchronized, last index {index}, expected {expected - 1}")
    if candidate:
        yield candidate


def idle_steps(brain, session):
    database = brain.parent / "conversation_summaries.db"
    connection = sqlite3.connect(database.as_uri() + "?mode=ro", uri=True, timeout=1)
    try:
        row = connection.execute(
            "SELECT step_count FROM conversation_summaries WHERE conversation_id=? "
            "AND status='CASCADE_RUN_STATUS_IDLE' AND nesting_depth=0 AND parent_conversation_id=''",
            (session,),
        ).fetchone()
        return row[0] if row else None
    finally:
        connection.close()


def ingest(session, question, answer, model):
    payload = dict(session_id="agy:" + session, channel="antigravity", scope_domain="work",
                   user_text=question, assistant_text=answer, model_id=model)
    result = subprocess.run(
        [ROOT / "bin/pavo", "ingest", "--stdin", "--json"],
        input=json.dumps(payload).encode(), capture_output=True, check=True, timeout=25,
        cwd=ROOT, env={**os.environ, "PAVO_CONFIG": str(ROOT / ".env")},
    )
    receipt = json.loads(result.stdout)
    print(f"antigravity: turns={receipt['turns_ingested']} queued={receipt['queued_async']}")


def save(path, state):
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(state))
    tmp.replace(path)


def scan(brain, path, send, ready=idle_steps):
    if not path.exists():
        save(path, {"since": time.time(), "sessions": {}})
        return True
    state = json.loads(path.read_text())
    success = True
    for log in brain.glob("*/.system_generated/logs/transcript_full.jsonl"):
        folder = log.parents[2]
        session = folder.name
        if not re.fullmatch(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", session):
            continue
        try:
            if any(item.is_symlink() for item in (folder, log.parent.parent, log.parent, log)):
                continue
            stamp = log.stat().st_mtime_ns
            entry = state["sessions"].get(session, {})
            if stamp < state["since"] * 1e9 or stamp == entry.get("idle_stamp"):
                continue
            expected = ready(brain, session)
            if not expected:
                continue
            cursor = entry.get("cursor", -1)
            with log.open("rb") as lines:
                pairs = list(exchanges(lines, state["since"], cursor, expected))
            if log.stat().st_mtime_ns != stamp or ready(brain, session) != expected:
                continue
            for index, question, answer, model in pairs:
                send(session, question, answer, model)
                cursor = index
                state["sessions"][session] = {"cursor": cursor}
                save(path, state)
            state["sessions"][session] = {"cursor": cursor, "idle_stamp": stamp}
            save(path, state)
        except TranscriptPending as error:
            print(f"antigravity: {session} deferred ({error})", file=sys.stderr)
        except (OSError, ValueError, KeyError, TypeError, sqlite3.Error, subprocess.SubprocessError) as error:
            print(f"antigravity: {session} {type(error).__name__}; retry next scan", file=sys.stderr)
            success = False
    return success


if __name__ == "__main__":
    os.umask(0o077)
    sys.exit(0 if scan(BRAIN, STATE, ingest) else 1)

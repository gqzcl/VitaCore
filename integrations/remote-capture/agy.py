"""Capture completed, top-level Antigravity exchanges using cursor-based scanning."""
import datetime
import json
import os
import re
import sqlite3
import subprocess
import sys
import time
from pathlib import Path
from urllib.parse import unquote, urlsplit

BASE = Path(__file__).resolve().parent
if str(BASE) not in sys.path:
    sys.path.insert(0, str(BASE))

from route import command, config, home, is_denied_path

ROOT = home / ".gemini/antigravity"
STATE = home / ".local/state/pavo/agy.json"
STATE_VERSION = 2
UUID_RE = re.compile(r"[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}")
SKIP = re.compile(
    r"qq-cat-sandbox|不要(?:记住|记录|保存)|别(?:记住|记录|保存)|不入库|无痕模式|/incognito"
    r"|do not (?:remember|record|save)|don't (?:remember|record|save)",
    re.I,
)


def save(path, state):
    path = Path(path)
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    tmp = path.with_suffix(path.suffix + ".tmp")
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        json.dump(state, f)
    os.replace(tmp, path)


def resolve_cwd(uris_str, home_dir=home):
    """Map conversation workspace_uris to a valid cwd, skipping purely-denied temp dirs."""
    fallback = str(Path(home_dir).resolve()) if Path(home_dir).exists() else str(home_dir)
    if not isinstance(uris_str, str) or not uris_str.strip():
        return fallback
    text = uris_str.strip()
    if text.startswith("["):
        try:
            raw_list = json.loads(text)
        except ValueError:
            return fallback
        if not isinstance(raw_list, list) or not raw_list:
            return fallback
    else:
        raw_list = [text]

    local_paths = []
    allowed_existing = []
    allowed_missing = False

    for item in raw_list:
        if not isinstance(item, str) or not item or re.search(r"[\r\n\x00]", item):
            continue
        path_str = None
        if item.startswith("file:///"):
            uri = urlsplit(item)
            if uri.netloc or uri.query or uri.fragment:
                continue
            try:
                path_str = unquote(uri.path, errors="strict")
            except UnicodeDecodeError:
                continue
        elif item.startswith("/"):
            path_str = item
        else:
            continue

        norm = os.path.normpath(path_str)
        local_paths.append(norm)
        if is_denied_path(norm, home_dir):
            continue
        p = Path(norm)
        if p.exists() and p.is_dir():
            try:
                actual = p.resolve(strict=True)
            except OSError:
                continue
            if not is_denied_path(actual, home_dir):
                allowed_existing.append(str(actual))
        else:
            allowed_missing = True

    if local_paths and not allowed_existing and not allowed_missing:
        return None
    if allowed_existing:
        return allowed_existing[0]
    return fallback


def extract_exchanges(lines, since, cursor, expected=None):
    """Yield (user_idx, ans_idx, question, answer) for completed turns after cursor."""
    pending = None
    candidate = None
    last_index = -1

    for line in lines:
        if not line.endswith(b"\n"):
            if expected is not None:
                raise ValueError("partial transcript")
            return
        step = json.loads(line)
        index = step["step_index"]
        last_index = index
        kind = step["type"]
        if kind == "USER_INPUT":
            if candidate and candidate[1] > cursor:
                yield candidate
            candidate = None
            pending = None
            if step.get("source") != "USER_EXPLICIT" or step.get("status") != "DONE":
                continue
            content = step.get("content") or ""
            body, end, _ = content.partition("</USER_REQUEST>")
            if end and body.startswith("<USER_REQUEST>"):
                request = body.removeprefix("<USER_REQUEST>").strip()
                if (
                    request
                    and not SKIP.search(request)
                    and not request.lower().startswith(("<!--", "#private", "#不记录"))
                ):
                    pending = (index, request)
        elif pending and kind == "PLANNER_RESPONSE" and step.get("source") == "MODEL":
            candidate = None
            answer = (step.get("content") or "").strip()
            if answer and step.get("status") == "DONE" and not step.get("tool_calls"):
                ts = datetime.datetime.fromisoformat(step["created_at"])
                if ts.tzinfo and ts.timestamp() >= since:
                    candidate = (pending[0], index, pending[1], answer)
        elif kind in ("ERROR_MESSAGE", "SYSTEM_MESSAGE", "GENERIC", "CANCELLED"):
            candidate = None

    if expected is not None and last_index + 1 != expected:
        raise ValueError("transcript not synchronized")
    if candidate and candidate[1] > cursor:
        yield candidate


def emit(sid, user_idx, cwd, prompt, answer):
    """Submit a completed exchange via pavo hook codex. Returns 'sent', 'skip', or 'retry'."""
    cfg = config(cwd)
    if not cfg:
        return "skip"
    base_cmd = command(cfg)
    submit_payload = dict(
        cwd=cwd,
        hook_event_name="UserPromptSubmit",
        session_id="agy-" + sid,
        turn_id=str(user_idx),
        prompt=prompt,
    )
    try:
        r = subprocess.run(
            base_cmd,
            input=json.dumps(submit_payload).encode(),
            capture_output=True,
            timeout=14,
        )
    except (OSError, subprocess.SubprocessError):
        return "retry"
    if r.returncode != 0:
        return "retry"
    out = r.stdout.decode(errors="replace")
    if "已暂存" in out:
        stop_payload = dict(
            cwd=cwd,
            hook_event_name="Stop",
            session_id="agy-" + sid,
            turn_id=str(user_idx),
            last_assistant_message=answer,
        )
        try:
            s = subprocess.run(
                base_cmd,
                input=json.dumps(stop_payload).encode(),
                capture_output=True,
                timeout=14,
            )
        except (OSError, subprocess.SubprocessError):
            return "retry"
        return "sent" if s.returncode == 0 else "retry"
    if "本轮不记录" in out or "已隔离，不记录" in out or out.strip() == "{}":
        return "skip"
    return "retry"


def _log_path(root, sid):
    folder = root / "brain" / sid
    log = folder / ".system_generated/logs/transcript_full.jsonl"
    if any(p.is_symlink() for p in (folder, log.parent.parent, log.parent, log)):
        return None
    if not log.is_file():
        return None
    return log


def _query_rows(root):
    db = root / "conversation_summaries.db"
    if not db.exists() or db.is_symlink():
        return None
    conn = sqlite3.connect(db.as_uri() + "?mode=ro", uri=True, timeout=1)
    try:
        return conn.execute(
            """SELECT conversation_id, workspace_uris, status, step_count, killed, not_fully_idle
            FROM conversation_summaries
            WHERE nesting_depth=0 AND parent_conversation_id=''
              AND (agent_name='' OR agent_name IS NULL)"""
        ).fetchall()
    finally:
        conn.close()


def _init_v2_state(root, path):
    now = time.time()
    state = {"version": STATE_VERSION, "since": now, "sessions": {}}
    try:
        rows = _query_rows(root)
    except (sqlite3.Error, OSError):
        rows = None
    if rows:
        for sid, _uris, status, count, killed, busy in rows:
            if not UUID_RE.fullmatch(sid or ""):
                continue
            if status == "CASCADE_RUN_STATUS_IDLE" and not busy and not killed:
                log = _log_path(root, sid)
                if log is not None:
                    try:
                        stamp = log.stat().st_mtime_ns
                    except OSError:
                        continue
                    state["sessions"][sid] = {
                        "cursor": max((count or 0) - 1, -1),
                        "idle_stamp": stamp,
                    }
    save(path, state)
    return state


def scan(root=ROOT, path=STATE, send=emit, home_dir=home):
    path = Path(path)
    if not path.exists():
        _init_v2_state(root, path)
        return True
    try:
        state = json.loads(path.read_text())
    except (ValueError, OSError):
        _init_v2_state(root, path)
        return True
    if state.get("version") != STATE_VERSION:
        _init_v2_state(root, path)
        return True

    try:
        rows = _query_rows(root)
    except (sqlite3.Error, OSError) as e:
        print(type(e).__name__, file=sys.stderr)
        return False
    if rows is None:
        return True

    sessions = state.setdefault("sessions", {})
    since = state["since"]
    success = True

    for sid, uris, status, count, killed, busy in rows:
        try:
            if not UUID_RE.fullmatch(sid or ""):
                continue
            if status != "CASCADE_RUN_STATUS_IDLE" or busy or killed or not count or count <= 0:
                continue
            cwd = resolve_cwd(uris, home_dir)
            if not cwd:
                continue
            log = _log_path(root, sid)
            if log is None:
                continue
            stamp = log.stat().st_mtime_ns
            entry = sessions.get(sid, {})
            if stamp < since * 1e9 or stamp == entry.get("idle_stamp"):
                continue
            cursor = entry.get("cursor", -1)
            with log.open("rb") as f:
                lines = f.read().splitlines(keepends=True)
            if log.stat().st_mtime_ns != stamp:
                continue
            pairs = list(extract_exchanges(lines, since, cursor, count))
            retry = False
            for user_idx, ans_idx, q, a in pairs:
                res = send(sid, user_idx, cwd, q, a)
                if res in ("sent", "skip"):
                    cursor = ans_idx
                    sessions[sid] = {"cursor": cursor}
                    save(path, state)
                else:
                    retry = True
                    success = False
                    break
            if not retry:
                sessions[sid] = {"cursor": cursor, "idle_stamp": stamp}
                save(path, state)
        except (ValueError, KeyError, TypeError, OSError, subprocess.SubprocessError) as e:
            print(type(e).__name__, file=sys.stderr)
            success = False

    return success


if __name__ == "__main__":
    os.umask(0o077)
    sys.exit(0 if scan() else 1)

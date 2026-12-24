"""Synthetic unit tests for VitaCore remote capture router, retry discovery, and AGY scanner."""
import datetime
import json
import sqlite3
import sys
import time
import unittest
import uuid
from pathlib import Path
from tempfile import TemporaryDirectory

BASE = Path(__file__).resolve().parent
if str(BASE) not in sys.path:
    sys.path.insert(0, str(BASE))

from agy import extract_exchanges, resolve_cwd, scan
from retry import discover_configs
from route import config, is_denied_path


def _make_db(root: Path):
    db = sqlite3.connect(root / "conversation_summaries.db")
    db.execute(
        "CREATE TABLE conversation_summaries("
        "conversation_id PRIMARY KEY, workspace_uris, status, step_count, "
        "killed, not_fully_idle, nesting_depth, parent_conversation_id, agent_name)"
    )
    return db


def _write_turns(log: Path, turns, base_dt=None):
    if base_dt is None:
        base_dt = datetime.datetime.now(datetime.timezone.utc)
    log.parent.mkdir(parents=True, exist_ok=True)
    lines = []
    idx = 0
    for q, a in turns:
        ts = (base_dt + datetime.timedelta(seconds=idx)).isoformat()
        lines.append(
            json.dumps(
                dict(
                    step_index=idx,
                    type="USER_INPUT",
                    source="USER_EXPLICIT",
                    status="DONE",
                    content=f"<USER_REQUEST>{q}</USER_REQUEST>",
                    created_at=ts,
                )
            )
        )
        idx += 1
        lines.append(
            json.dumps(
                dict(
                    step_index=idx,
                    type="PLANNER_RESPONSE",
                    source="MODEL",
                    status="DONE",
                    content=a,
                    created_at=ts,
                )
            )
        )
        idx += 1
    log.write_text("\n".join(lines) + "\n")
    return idx


def _put_row(db, sid, uri, status="IDLE", count=2, killed=0, busy=0, depth=0, parent="", agent=""):
    db.execute(
        "INSERT OR REPLACE INTO conversation_summaries VALUES(?,?,?,?,?,?,?,?,?)",
        (sid, uri, f"CASCADE_RUN_STATUS_{status}", count, killed, busy, depth, parent, agent),
    )
    db.commit()


class RemoteCaptureTest(unittest.TestCase):
    def test_route_denylist_and_config(self):
        real_home = Path.home().resolve()
        self.assertTrue(is_denied_path("/", home_dir=real_home))
        self.assertTrue(is_denied_path("/tmp/foo", home_dir=real_home))
        self.assertTrue(is_denied_path("/private/var/folders/xx/T/tmp.1/src", home_dir=real_home))
        self.assertTrue(is_denied_path(real_home / ".ssh", home_dir=real_home))
        self.assertTrue(is_denied_path(real_home / "Library/Caches", home_dir=real_home))
        self.assertTrue(is_denied_path(real_home / "repo/.git/hooks", home_dir=real_home))
        self.assertTrue(is_denied_path(real_home / "qq-cat-sandbox/a", home_dir=real_home))
        self.assertFalse(is_denied_path(real_home / "Desktop/demo", home_dir=real_home))

        self.assertIsNone(config("/tmp"))
        self.assertIsNone(config(""))
        self.assertEqual(config(str(real_home)), "capture.json")

        with TemporaryDirectory(dir=real_home, prefix=".vitacore-rc-test-") as folder:
            base = Path(folder)
            self.assertEqual(config(str(base)), "capture.json")
            sym = base / "to-tmp"
            sym.symlink_to("/tmp")
            self.assertIsNone(config(str(sym)))

    def test_retry_discover_configs(self):
        with TemporaryDirectory() as folder:
            d = Path(folder)
            (d / "legacy.json").write_text("{}")
            (d / "capture.json").write_text("{}")
            (d / "notes.txt").write_text("ignore")
            self.assertEqual(discover_configs(config_dir=d), ["capture.json", "legacy.json"])
            self.assertEqual(discover_configs(config_dir=d, args=["only.json"]), ["only.json"])

    def test_resolve_cwd(self):
        real_home = Path.home().resolve()
        with TemporaryDirectory() as tmp:
            fake_home = Path(tmp).resolve()
            self.assertEqual(resolve_cwd("", home_dir=fake_home), str(fake_home))
            self.assertEqual(resolve_cwd("[]", home_dir=fake_home), str(fake_home))
            self.assertIsNone(
                resolve_cwd('["file:///private/var/folders/3w/abc/T/tmp.1/src"]', home_dir=fake_home)
            )
            self.assertIsNone(resolve_cwd('["file:///tmp/foo"]', home_dir=fake_home))
            self.assertIsNone(
                resolve_cwd(json.dumps([f"file://{fake_home}/.ssh"]), home_dir=fake_home)
            )
            self.assertIsNone(
                resolve_cwd(json.dumps([f"file://{fake_home}/Library/Caches"]), home_dir=fake_home)
            )
        res = resolve_cwd(
            json.dumps(["file:///tmp/foo", f"file://{real_home}/Desktop"]),
            home_dir=real_home,
        )
        self.assertIsNotNone(res)
        self.assertFalse(res.startswith("/tmp"))
        self.assertEqual(
            resolve_cwd(f'["file://{real_home}/__nonexistent_vitacore_dir__"]', home_dir=real_home),
            str(real_home),
        )

    def test_scan_scenarios(self):
        real_home = Path.home().resolve()
        with TemporaryDirectory() as folder:
            root = Path(folder).resolve()
            state_path = root / "agy.json"
            db = _make_db(root)

            # Pre-existing v1 state with an old idle conversation that must NOT be backfilled.
            old_sid = str(uuid.uuid4())
            old_log = root / "brain" / old_sid / ".system_generated/logs/transcript_full.jsonl"
            old_count = _write_turns(old_log, [("old question", "old answer")])
            _put_row(db, old_sid, "", status="IDLE", count=old_count)
            state_path.write_text(json.dumps({"since": time.time() - 3600, "seen": {}}))

            calls = []
            mode = {"result": "sent"}

            def fake_send(sid, user_idx, cwd, q, a):
                calls.append((sid, user_idx, cwd, q, a))
                return mode["result"]

            # First scan migrates v1 -> v2 and pre-stamps old_sid.
            self.assertTrue(scan(root, state_path, fake_send, home_dir=real_home))
            st = json.loads(state_path.read_text())
            self.assertEqual(st["version"], 2)
            self.assertIn(old_sid, st["sessions"])
            self.assertEqual(calls, [])

            # 1. Workspace-less short turn (directly appears as IDLE) -> captured.
            time.sleep(0.02)
            s_nowl = str(uuid.uuid4())
            n_nowl = _write_turns(
                root / "brain" / s_nowl / ".system_generated/logs/transcript_full.jsonl",
                [("q1", "a1"), ("q2", "a2")],
            )
            _put_row(db, s_nowl, "", status="IDLE", count=n_nowl)

            # 2. Arbitrary multi-workspace dir -> captured.
            s_desk = str(uuid.uuid4())
            n_desk = _write_turns(
                root / "brain" / s_desk / ".system_generated/logs/transcript_full.jsonl",
                [("desk q", "desk a")],
            )
            _put_row(
                db,
                s_desk,
                json.dumps([f"file://{real_home}/Desktop", f"file://{real_home}/Documents"]),
                status="IDLE",
                count=n_desk,
            )

            # 3. Denied temp benchmark dir -> skipped.
            s_tmp = str(uuid.uuid4())
            n_tmp = _write_turns(
                root / "brain" / s_tmp / ".system_generated/logs/transcript_full.jsonl",
                [("bench q", "bench a")],
            )
            _put_row(
                db, s_tmp, '["file:///private/var/folders/3w/abc/T/tmp.1/src"]', status="IDLE", count=n_tmp
            )

            # 4. Subagent & named agent -> skipped.
            s_sub = str(uuid.uuid4())
            n_sub = _write_turns(
                root / "brain" / s_sub / ".system_generated/logs/transcript_full.jsonl",
                [("sub q", "sub a")],
            )
            _put_row(db, s_sub, "", status="IDLE", count=n_sub, depth=1, parent=s_nowl)

            s_browser = str(uuid.uuid4())
            n_br = _write_turns(
                root / "brain" / s_browser / ".system_generated/logs/transcript_full.jsonl",
                [("br q", "br a")],
            )
            _put_row(db, s_browser, "", status="IDLE", count=n_br, agent="browser")

            # 5. Privacy opt-outs -> skipped.
            s_priv = str(uuid.uuid4())
            n_priv = _write_turns(
                root / "brain" / s_priv / ".system_generated/logs/transcript_full.jsonl",
                [("#private secret", "hidden"), ("这段不要记录", "hidden"), ("#不记录 foo", "hidden")],
            )
            _put_row(db, s_priv, "", status="IDLE", count=n_priv)

            self.assertTrue(scan(root, state_path, fake_send, home_dir=real_home))
            self.assertEqual(
                [(c[0], c[1], c[3]) for c in calls],
                [(s_nowl, 0, "q1"), (s_nowl, 2, "q2"), (s_desk, 0, "desk q")],
            )

            # Re-scan produces zero duplicate sends.
            calls.clear()
            self.assertTrue(scan(root, state_path, fake_send, home_dir=real_home))
            self.assertEqual(calls, [])

            # 6. Append a new turn to old_sid -> captured.
            time.sleep(0.02)
            old_count = _write_turns(old_log, [("old question", "old answer"), ("new question", "new answer")])
            _put_row(db, old_sid, "", status="IDLE", count=old_count)
            self.assertTrue(scan(root, state_path, fake_send, home_dir=real_home))
            self.assertEqual([(c[0], c[1], c[3]) for c in calls], [(old_sid, 2, "new question")])

            # 7. Transient retry keeps cursor and retries next scan.
            time.sleep(0.02)
            calls.clear()
            mode["result"] = "retry"
            s_retry = str(uuid.uuid4())
            n_retry = _write_turns(
                root / "brain" / s_retry / ".system_generated/logs/transcript_full.jsonl",
                [("retry q", "retry a")],
            )
            _put_row(db, s_retry, "", status="IDLE", count=n_retry)
            self.assertFalse(scan(root, state_path, fake_send, home_dir=real_home))
            self.assertEqual(len(calls), 1)
            mode["result"] = "sent"
            self.assertTrue(scan(root, state_path, fake_send, home_dir=real_home))
            self.assertEqual(len(calls), 2)

            # 8. Policy denial ('skip') advances cursor so it is not retried.
            time.sleep(0.02)
            calls.clear()
            mode["result"] = "skip"
            s_skip = str(uuid.uuid4())
            n_skip = _write_turns(
                root / "brain" / s_skip / ".system_generated/logs/transcript_full.jsonl",
                [("skip q", "skip a")],
            )
            _put_row(db, s_skip, "", status="IDLE", count=n_skip)
            self.assertTrue(scan(root, state_path, fake_send, home_dir=real_home))
            self.assertEqual(len(calls), 1)
            calls.clear()
            mode["result"] = "sent"
            self.assertTrue(scan(root, state_path, fake_send, home_dir=real_home))
            self.assertEqual(calls, [])

            # 9. Cancelled candidate is dropped.
            now_iso = datetime.datetime.now(datetime.timezone.utc).isoformat()
            raw = [
                json.dumps(
                    dict(
                        step_index=0,
                        type="USER_INPUT",
                        source="USER_EXPLICIT",
                        status="DONE",
                        content="<USER_REQUEST>err q</USER_REQUEST>",
                        created_at=now_iso,
                    )
                ).encode()
                + b"\n",
                json.dumps(
                    dict(
                        step_index=1,
                        type="PLANNER_RESPONSE",
                        source="MODEL",
                        status="DONE",
                        content="partial",
                        created_at=now_iso,
                    )
                ).encode()
                + b"\n",
                json.dumps(
                    dict(
                        step_index=2,
                        type="CANCELLED",
                        source="SYSTEM",
                        status="DONE",
                        content="",
                        created_at=now_iso,
                    )
                ).encode()
                + b"\n",
            ]
            self.assertEqual(list(extract_exchanges(raw, 0, -1, 3)), [])
            db.close()


if __name__ == "__main__":
    unittest.main()

import contextlib
import io
import json
import os
import subprocess
import tempfile
import unittest
from http.server import BaseHTTPRequestHandler
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

import import_export


def node(parent, role, parts):
    return {"parent": parent, "message": {"author": {"role": role}, "content": {"parts": parts}}}


def chatgpt_conversation():
    return {
        "id": "g1",
        "current_node": "final",
        "mapping": {
            "root": {"parent": None, "message": None},
            "system": node("root", "system", ["hidden instructions"]),
            "user": node("system", "user", ["你好", {"content_type": "image_asset_pointer"}, "问题"]),
            "unused": node("user", "assistant", ["discarded branch"]),
            "tool": node("user", "tool", ["tool output"]),
            "empty": node("tool", "assistant", ["<vitacore_ephemeral>only recall</vitacore_ephemeral>"]),
            "final": node("empty", "assistant", ["当前答案<vitacore_ephemeral>do not save</vitacore_ephemeral>"]),
        },
    }


def claude_conversation():
    return {
        "uuid": "c1",
        "chat_messages": [
            {"sender": "human", "text": "question", "content": [{"type": "text", "text": "same in blocks"}]},
            {"sender": "tool", "text": "tool output"},
            {"sender": "assistant", "text": " ", "content": [
                {"type": "thinking", "text": "private reasoning"},
                {"type": "text", "text": "answer"},
                {"type": "text", "text": "more"},
            ]},
            {"sender": "human", "text": "   "},
        ],
    }


class ParseTests(unittest.TestCase):
    def test_chatgpt_uses_active_parent_chain_in_order(self):
        batch = import_export.normalize(chatgpt_conversation(), "chatgpt", "engineering")
        self.assertEqual(batch, {
            "session_id": "chatgpt:g1",
            "scope_domain": "engineering",
            "channel": "chatgpt",
            "turns": [
                {"role": "user", "content": "你好\n问题"},
                {"role": "assistant", "content": "当前答案"},
            ],
        })

    def test_claude_uses_text_or_text_blocks(self):
        batch = import_export.normalize(claude_conversation(), "claude", "general")
        self.assertEqual(batch["session_id"], "claude:c1")
        self.assertEqual(batch["turns"], [
            {"role": "user", "content": "question"},
            {"role": "assistant", "content": "answer\nmore"},
        ])

    def test_auto_detects_both_sources(self):
        for fixture, source in ((chatgpt_conversation, "chatgpt"), (claude_conversation, "claude")):
            with self.subTest(source=source):
                self.assertEqual(import_export.normalize(fixture(), "auto", "general")["channel"], source)
        with self.assertRaisesRegex(ValueError, "detect"):
            import_export.normalize({}, "auto", "general")

    def test_ephemeral_stripping_handles_multiline_nested_blocks(self):
        text = ('前<VITACORE_EPHEMERAL kind=">">hidden\n<vitacore_ephemeral>nested'
                '</vitacore_ephemeral>hidden</VITACORE_EPHEMERAL>后'
                '<vitacore_ephemeral/>末<vitacore_ephemeral>unclosed')
        self.assertEqual(import_export.strip_ephemeral(text), "前后末")

    def test_cycle_is_rejected(self):
        conversation = chatgpt_conversation()
        conversation["mapping"]["root"]["parent"] = "final"
        with self.assertRaisesRegex(ValueError, "cycle"):
            import_export.normalize(conversation, "chatgpt", "general")


class ModeTests(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.archive = Path(scratch.name) / "conversations.json"
        self.archive.write_text(json.dumps([chatgpt_conversation(), claude_conversation()]), encoding="utf-8")

    def run_import(self, *args):
        stdout, stderr = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            code = import_export.main(["--input", str(self.archive), *args])
        return code, stdout.getvalue(), stderr.getvalue()

    @patch("import_export.build_opener")
    @patch("import_export.subprocess.run")
    def test_dry_run_default_and_alias_have_no_side_effects(self, run, build_opener):
        before = self.archive.read_bytes()
        for args in ((), ("--mode", "dry-run"), ("--dry-run",)):
            with self.subTest(args=args):
                code, stdout, stderr = self.run_import(*args, "--limit", "1")
                self.assertEqual(code, 0)
                self.assertIn("1 of 1 conversations, 2 turns", stdout)
                self.assertNotIn("当前答案", stdout)
                self.assertEqual(stderr, "")
        run.assert_not_called()
        build_opener.assert_not_called()
        self.assertEqual(self.archive.read_bytes(), before)
        self.assertEqual(list(self.archive.parent.iterdir()), [self.archive])

    @patch("import_export.subprocess.run")
    def test_cli_passes_one_utf8_batch_per_conversation_to_pavo(self, run):
        code, stdout, stderr = self.run_import("--mode", "cli", "--pavo-bin", "path with spaces/pavo",
                                               "--scope", "engineering")
        self.assertEqual((code, stderr), (0, ""))
        self.assertIn("Submitted 2 conversations, 4 turns", stdout)
        for call, fixture in zip(run.call_args_list, (chatgpt_conversation, claude_conversation)):
            self.assertEqual(call.args, (["path with spaces/pavo", "ingest", "--stdin"],))
            self.assertEqual(json.loads(call.kwargs["input"]),
                             import_export.normalize(fixture(), "auto", "engineering"))
        self.assertEqual(run.call_count, 2)

    @patch("import_export.subprocess.run", side_effect=subprocess.CalledProcessError(4, ["pavo"], b"raw error"))
    def test_cli_error_reports_status_without_printing_child_output(self, run):
        code, stdout, stderr = self.run_import("--mode", "cli")
        self.assertEqual((code, stdout), (1, ""))
        self.assertIn("status 4", stderr)
        self.assertNotIn("raw error", stderr)
        run.assert_called_once()

    def test_http_posts_json_and_bearer_header_without_printing_token(self):
        requests = []

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                data = self.rfile.read(int(self.headers["Content-Length"]))
                requests.append((self.path, self.headers, json.loads(data)))
                if self.path == "/redirect":
                    self.send_response(302)
                    self.send_header("Location", "/internal/ingest")
                else:
                    self.send_response(202)
                self.end_headers()

            def do_GET(self):
                requests.append((self.path, self.headers, None))
                self.send_response(405)
                self.end_headers()

            def log_message(self, *args):
                pass

        # Keep urllib and the HTTP handler real while exchanging bytes in memory.
        class InMemorySocket:
            def __init__(self):
                self.request = io.BytesIO()

            def sendall(self, data):
                self.request.write(data)

            def makefile(self, *args):
                response = io.BytesIO()
                peer = SimpleNamespace(
                    makefile=lambda *args: io.BytesIO(self.request.getvalue()),
                    sendall=response.write,
                )
                Handler(peer, ("127.0.0.1", 0), None)
                return io.BytesIO(response.getvalue())

            def close(self):
                self.request.close()

        def connect(connection):
            self.assertEqual(connection.host, "127.0.0.1")
            connection.sock = InMemorySocket()

        base = "http://127.0.0.1:8080"
        token = "synthetic-unit-test-token"
        with patch("http.client.HTTPConnection.connect", connect), patch.dict(
            os.environ, {"PAVO_MEMORY_API_KEY": token, "no_proxy": "127.0.0.1"},
        ):
            code, stdout, stderr = self.run_import("--mode", "http", "--limit", "1")
            self.assertEqual((code, stderr), (0, ""))
            self.assertNotIn(token, stdout)
            code, stdout, stderr = self.run_import("--mode", "http", "--limit", "1",
                                                   "--endpoint", base + "/redirect")
            self.assertEqual((code, stdout), (1, ""))
            self.assertIn("HTTP 302", stderr)
            self.assertNotIn(token, stderr)

        self.assertEqual([request[0] for request in requests], ["/internal/ingest", "/redirect"])
        _, headers, payload = requests[0]
        self.assertEqual(headers["Authorization"], f"Bearer {token}")
        self.assertEqual(headers["Content-Type"], "application/json")
        self.assertEqual(payload, import_export.normalize(chatgpt_conversation(), "auto", "general"))


if __name__ == "__main__":
    unittest.main()

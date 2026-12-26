import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


HOOKS = Path(__file__).resolve().parent
RECALL = "<vitacore_ephemeral>project details</vitacore_ephemeral>"


class HookTests(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.scratch = Path(scratch.name)
        self.receipt = self.scratch / "receipt.json"
        pavo = self.scratch / "fake pavo"
        pavo.write_text("""#!/usr/bin/env python3
import json
import os
import sys
import time

argv = sys.argv[1:]
payload = json.load(sys.stdin) if argv == ["ingest", "--stdin"] else None
with open(os.environ["PAVO_TEST_RECEIPT"], "w", encoding="utf-8") as receipt:
    json.dump({"argv": argv, "payload": payload}, receipt)
behavior = os.environ.get("PAVO_TEST_BEHAVIOR")
if behavior:
    print("partial output", flush=True)
    if behavior == "timeout":
        time.sleep(5)
    sys.exit(7)
if argv[0] == "recall":
    print("<vitacore_ephemeral>project details</vitacore_ephemeral>")
""", encoding="utf-8")
        pavo.chmod(0o755)
        # macOS may spend longer than the entire 300 ms CLI deadline
        # checking a newly created executable on its very first launch.
        if sys.platform == "darwin":
            subprocess.run([str(pavo), "--version"], check=True,
                           env={**os.environ, "PAVO_TEST_RECEIPT": os.devnull, "PAVO_TEST_BEHAVIOR": ""})
        self.env = {name: value for name, value in os.environ.items() if not name.startswith("PAVO_")}
        self.env.update(PAVO_BIN=str(pavo), PAVO_TEST_RECEIPT=str(self.receipt))

    def run_hook(self, script, *args, data=""):
        command = [str(HOOKS / script), *args]
        if script.endswith(".py"):
            command.insert(0, sys.executable)
        return subprocess.run(command, input=data, text=True, capture_output=True, timeout=3, env=self.env)

    def read_receipt(self):
        return json.loads(self.receipt.read_text(encoding="utf-8"))

    def mock_gateway(self, status=200, ephemeral_text=RECALL):
        receipt = self.scratch / "gateway.json"

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                payload = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                with receipt.open("a", encoding="utf-8") as log:
                    print(json.dumps([self.path, dict(self.headers), payload]), file=log)
                self.send_response(status)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(json.dumps({"ephemeral_text": ephemeral_text}).encode())

            def log_message(self, *_):
                pass

        try:
            server = ThreadingHTTPServer(("127.0.0.1", 0), Handler) if shutil.which("curl") else None
        except PermissionError:
            server = None
        if server is None:
            self.mock_curl(receipt, status, ephemeral_text)
        else:
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            self.addCleanup(server.server_close)
            self.addCleanup(thread.join)
            self.addCleanup(server.shutdown)
            self.env.update(PAVO_URL=f"http://127.0.0.1:{server.server_port}/", NO_PROXY="127.0.0.1")
        return lambda: [json.loads(line) for line in receipt.read_text(encoding="utf-8").splitlines()]

    def mock_curl(self, receipt, status, ephemeral_text):
        # Exercise the command line and payload when the sandbox blocks sockets.
        wrapper = self.scratch / "curl"
        wrapper.write_text("""#!/usr/bin/env python3
import json
import os
import sys
from urllib.parse import urlsplit

argv = sys.argv[1:]
assert argv[:4] == ["-q", "-fsS", "--max-time", "0.25"]
argv = argv[4:]
headers = {}
while argv[0] == "-H":
    name, value = argv[1].split(":", 1)
    headers[name] = value.strip()
    argv = argv[2:]
assert argv[:-1] == ["--data-binary", "@-", "--write-out", "\\n%{http_code}", "--"]
url = urlsplit(argv[-1])
assert url.netloc == "127.0.0.1"
with open(os.environ["PAVO_TEST_HTTP_RECEIPT"], "a", encoding="utf-8") as receipt:
    print(json.dumps([url.path, headers, json.load(sys.stdin)]), file=receipt)
status = int(os.environ["PAVO_TEST_HTTP_STATUS"])
if status >= 400:
    sys.exit(22)
print(os.environ["PAVO_TEST_HTTP_RESPONSE"])
print(status)
""", encoding="utf-8")
        wrapper.chmod(0o755)
        self.env.update(
            PATH=f"{self.scratch}{os.pathsep}{self.env.get('PATH', os.defpath)}",
            PAVO_TEST_HTTP_RECEIPT=str(receipt),
            PAVO_TEST_HTTP_STATUS=str(status),
            PAVO_TEST_HTTP_RESPONSE=json.dumps({"ephemeral_text": ephemeral_text}),
            PAVO_URL="http://127.0.0.1/",
        )

    def test_recall_accepts_query_forms_with_literal_arguments(self):
        prompt = '-问题 "$(echo literal)"\nsecond line'
        for args, data in [
            ((prompt,), ""), (("--query", prompt), ""), ((), prompt),
            ((), json.dumps({"prompt": prompt})),
            ((), json.dumps({"query": prompt})),
            ((), json.dumps({"user_prompt": prompt})),
        ]:
            with self.subTest(args=args, data=data):
                result = self.run_hook("pavo_recall.sh", *args, data=data)
                self.assertEqual((result.returncode, result.stdout, result.stderr), (0, RECALL + "\n", ""))
                self.assertEqual(self.read_receipt()["argv"], [
                    "recall", "--format", "ephemeral", "--budget", "1500", "--timeout-ms", "200", "--mode",
                    "work_engineering", "--work-tools=true", "--graveyard=true", "--", prompt,
                ])

    def test_recall_respects_environment(self):
        self.env.update(PAVO_MODE="work_analysis", PAVO_SCOPES="general,project",
                        PAVO_WORK_TOOLS="false", PAVO_RECALL_TIMEOUT_MS="100",
                        PAVO_INCLUDE_GRAVEYARD="false")
        result = self.run_hook("pavo_recall.sh", "project")
        self.assertEqual(result.stdout, RECALL + "\n")
        self.assertEqual(self.read_receipt()["argv"], [
            "recall", "--format", "ephemeral", "--budget", "1500", "--timeout-ms", "100", "--mode",
            "work_analysis", "--work-tools=false", "--graveyard=false",
            "--scope", "general,project", "--", "project",
        ])

    def test_recall_fast_path_works_without_cli(self):
        requests = self.mock_gateway()
        self.env.update(PAVO_MEMORY_API_KEY="test-key", PAVO_SCOPES="general,project",
                        PAVO_BIN=str(self.scratch / "missing"))
        result = self.run_hook("pavo_recall.sh", data=json.dumps({"prompt": "工程"}))
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, RECALL + "\n", ""))
        self.assertFalse(self.receipt.exists())
        [(path, headers, payload)] = requests()
        self.assertEqual(path, "/internal/recall")
        self.assertEqual(headers["X-Memory-Api-Key"], "test-key")
        self.assertEqual(headers["Content-Type"], "application/json")
        self.assertEqual(payload, {
            "automatic": True, "budget_tokens": 1500, "query_text": "工程", "query": "工程",
            "active_mode": "work_engineering", "mode": "work_engineering",
            "has_work_tools": True, "include_graveyard": True,
            "allowed_scopes": ["general", "project"], "scopes": ["general", "project"],
        })

    def test_recall_fast_path_empty_success_does_not_fall_back(self):
        requests = self.mock_gateway(ephemeral_text="")
        self.env.update(PAVO_INCLUDE_GRAVEYARD="false", PAVO_WORK_TOOLS="false", PAVO_MODE="incognito")
        result = self.run_hook("pavo_recall.sh", "project")
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, "", ""))
        self.assertFalse(self.receipt.exists())
        [(_, headers, payload)] = requests()
        self.assertNotIn("X-Memory-Api-Key", headers)
        self.assertNotIn("allowed_scopes", payload)
        self.assertEqual(payload["active_mode"], "incognito")
        self.assertIs(payload["include_graveyard"], False)
        self.assertIs(payload["has_work_tools"], False)

    def test_recall_transport_budget_parity(self):
        self.env["PAVO_RECALL_BUDGET"] = "210"
        requests = self.mock_gateway(status=503)
        self.assertEqual(self.run_hook("pavo_recall.sh", "进度").stdout, RECALL + "\n")
        [(_, _, payload)] = requests()
        argv = self.read_receipt()["argv"]
        self.assertEqual(payload["budget_tokens"], 210)
        self.assertEqual(argv[argv.index("--budget") + 1], "210")
        self.receipt.unlink()
        for invalid in ("0", "-1", "1801", "abc"):
            self.env["PAVO_RECALL_BUDGET"] = invalid
            self.assertEqual(self.run_hook("pavo_recall.sh", "进度").stdout, "")
        self.assertFalse(self.receipt.exists())
        self.assertEqual(len(requests()), 1)

    def test_recall_http_failure_falls_back_with_graveyard_enabled(self):
        requests = self.mock_gateway(status=503)
        result = self.run_hook("pavo_recall.sh", "project")
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, RECALL + "\n", ""))
        self.assertEqual(len(requests()), 1)
        argv = self.read_receipt()["argv"]
        self.assertEqual(argv[0], "recall")
        self.assertIn("--graveyard=true", argv)

    def test_recall_debug_logs_to_file_only(self):
        self.mock_gateway(status=503)
        log = self.scratch / "logs" / "hook.log"
        self.env.update(PAVO_HOOK_DEBUG="1", PAVO_HOOK_LOG=str(log), PAVO_MEMORY_API_KEY="private-key")
        result = self.run_hook("pavo_recall.sh", "private prompt")
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, RECALL + "\n", ""))
        lines = log.read_text(encoding="utf-8").splitlines()
        self.assertEqual(len(lines), 2)
        self.assertRegex(lines[0], r"^\[\d{4}-\d{2}-\d{2}T.*Z\] HTTP recall failed")
        self.assertIn("CLI recall succeeded", lines[1])
        self.assertNotIn("private", "\n".join(lines))

    def test_recall_returns_empty_on_failure_timeout_or_missing_query_or_binary(self):
        for args, data in [((), "  \n"), ((), '{}'), (("--query", ""), "")]:
            result = self.run_hook("pavo_recall.sh", *args, data=data)
            self.assertEqual((result.returncode, result.stdout, result.stderr), (0, "", ""))
            self.assertFalse(self.receipt.exists())
        for behavior in ("failure", "timeout"):
            self.env["PAVO_TEST_BEHAVIOR"] = behavior
            result = self.run_hook("pavo_recall.sh", "project")
            self.assertEqual((result.returncode, result.stdout, result.stderr), (0, "", ""))
        self.env["PAVO_BIN"] = str(self.scratch / "missing")
        result = self.run_hook("pavo_recall.sh", "project")
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, "", ""))

    def test_recall_has_a_deadline_without_timeout_command(self):
        for name, binary in (("bash", shutil.which("bash")), ("python3", sys.executable)):
            (self.scratch / name).symlink_to(binary)
        self.env.update(PATH=str(self.scratch), PAVO_TEST_BEHAVIOR="timeout")
        result = self.run_hook("pavo_recall.sh", "project")
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, "", ""))
        self.assertTrue(self.receipt.exists())

    def test_ingest_forwards_single_and_batch_payloads(self):
        single = {"user_text": '\"$(echo literal)\"', "assistant_text": "两行\n输出"}
        result = self.run_hook("pavo_ingest.sh", "--session", "s1", "--scope", "project", "--channel", "test",
                               data=json.dumps(single))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.read_receipt(), {
            "argv": ["ingest", "--stdin"],
            "payload": {**single, "session_id": "s1", "scope_domain": "project", "channel": "test"},
        })
        batch = {"session_id": "batch", "scope_domain": "general", "channel": "test",
                 "turns": [{"role": "user", "content": "project"}]}
        result = self.run_hook("pavo_ingest.sh", data=json.dumps(batch))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.read_receipt()["payload"], batch)

    def test_ingest_rejects_invalid_input_and_reports_cli_failure(self):
        result = self.run_hook("pavo_ingest.sh", data="not JSON")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.receipt.exists())
        self.env["PAVO_TEST_BEHAVIOR"] = "failure"
        result = self.run_hook("pavo_ingest.sh", data='{"session_id":"s1","user_text":"test"}')
        self.assertEqual(result.returncode, 7)

    def test_antigravity_adapter_returns_context_at_first_invocation(self):
        event = {"hookEventName": "PreInvocation", "invocationNum": 0, "lastUserInput": "project"}
        result = self.run_hook("client_hook.py", "antigravity-recall", data=json.dumps(event))
        self.assertEqual(result.returncode, 0)
        self.assertEqual(json.loads(result.stdout), {
            "injectSteps": [{"systemMessage": {"systemMessage": RECALL + "\n"}}],
        })
        event["invocationNum"] = 1
        self.receipt.unlink()
        result = self.run_hook("client_hook.py", "antigravity-recall", data=json.dumps(event))
        self.assertEqual(json.loads(result.stdout), {})
        self.assertFalse(self.receipt.exists())

    def test_qq_sandbox_skips_desktop_recall(self):
        event = {"hookEventName": "PreInvocation", "invocationNum": 0,
                 "lastUserInput": "<!-- qq-cat-sandbox --> hello"}
        result = self.run_hook("client_hook.py", "antigravity-recall", data=json.dumps(event))
        self.assertEqual(json.loads(result.stdout), {})
        self.assertFalse(self.receipt.exists())

    def test_claude_stop_skips_tool_results_in_transcript(self):
        transcript = self.scratch / "transcript.jsonl"
        rows = [{"type": "user", "message": {"role": "user", "content": content}}
                for content in ("First prompt", [{"type": "text", "text": "Latest prompt"}],
                                [{"type": "tool_result", "content": "Tool output"}])]
        transcript.write_text("\n".join(map(json.dumps, rows)), encoding="utf-8")
        event = {"hook_event_name": "Stop", "session_id": "s1", "transcript_path": str(transcript),
                 "last_assistant_message": "Final answer"}
        result = self.run_hook("client_hook.py", "claude-stop", data=json.dumps(event))
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, "", ""))
        self.assertEqual(self.read_receipt()["payload"], {
            "session_id": "claude-code:s1", "scope_domain": "general", "channel": "claude-code",
            "user_text": "Latest prompt", "assistant_text": "Final answer",
        })

    def test_codex_notify_only_ingests_in_its_workspace(self):
        event = {"type": "agent-turn-complete", "thread-id": "s1", "cwd": str(self.scratch),
                 "input-messages": ["Latest prompt"], "last-assistant-message": "Final answer"}
        result = self.run_hook("client_hook.py", "codex-notify", json.dumps(event))
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, "", ""))
        self.assertFalse(self.receipt.exists())
        event["cwd"] = str(HOOKS)
        result = self.run_hook("client_hook.py", "codex-notify", json.dumps(event))
        self.assertEqual(result.returncode, 0)
        self.assertEqual(self.read_receipt()["payload"], {
            "session_id": "codex:s1", "scope_domain": "general", "channel": "codex",
            "user_text": "Latest prompt", "assistant_text": "Final answer",
        })


if __name__ == "__main__":
    unittest.main()

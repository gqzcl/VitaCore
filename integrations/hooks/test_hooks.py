import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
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
        self.env = {name: value for name, value in os.environ.items() if not name.startswith("PAVO_")}
        self.env.update(PAVO_BIN=str(pavo), PAVO_TEST_RECEIPT=str(self.receipt))

    def run_hook(self, script, *args, data=""):
        command = [str(HOOKS / script), *args]
        if script.endswith(".py"):
            command.insert(0, sys.executable)
        return subprocess.run(command, input=data, text=True, capture_output=True, timeout=3, env=self.env)

    def read_receipt(self):
        return json.loads(self.receipt.read_text(encoding="utf-8"))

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
                    "recall", "--format", "ephemeral", "--timeout-ms", "200", "--mode",
                    "work_engineering", "--work-tools=true", "--", prompt,
                ])

    def test_recall_respects_environment(self):
        self.env.update(PAVO_MODE="work_analysis", PAVO_SCOPES="general,project",
                        PAVO_WORK_TOOLS="false", PAVO_RECALL_TIMEOUT_MS="100")
        result = self.run_hook("pavo_recall.sh", "project")
        self.assertEqual(result.stdout, RECALL + "\n")
        self.assertEqual(self.read_receipt()["argv"], [
            "recall", "--format", "ephemeral", "--timeout-ms", "100", "--mode",
            "work_analysis", "--work-tools=false", "--scope", "general,project", "--", "project",
        ])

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

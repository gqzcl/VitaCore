import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock

import capture


def event(index, request=None, **extra):
    user = request is not None
    step = dict(step_index=index, created_at="2026-12-13T00:00:00Z", status="DONE",
                type="USER_INPUT" if user else "PLANNER_RESPONSE",
                source="USER_EXPLICIT" if user else "MODEL",
                content=f"<USER_REQUEST>{request}</USER_REQUEST>metadata" if user else "答复")
    return json.dumps({**step, **extra}).encode() + b"\n"


class CaptureTest(unittest.TestCase):
    def test_boundaries(self):
        lines = [event(0, "问题"), event(1, tool_calls=["tool"]), event(2, type="GENERIC"),
                 event(3, thinking="private"), event(4, "<!-- qq-cat-sandbox -->"), event(5),
                 event(6, "不要记录"), event(7), event(8, source="MODEL"),
                 event(9, "下一条"), event(10, status="RUNNING"), event(11)[:-1]]
        self.assertEqual(list(capture.exchanges(lines, 0, -1)), [(3, "问题", "答复", ""), (8, "不要记录", "答复", "")])
        self.assertFalse(list(capture.exchanges(lines, 2e9, -1)))

    def test_final_after_activation(self):
        lines = [event(0, "请求"), event(1, content="进度"), event(2, type="SYSTEM_MESSAGE"),
                 event(3, created_at="2026-12-13T01:00:00Z")]
        since = capture.datetime.datetime.fromisoformat("2026-12-13T00:30:00Z").timestamp()
        self.assertEqual(list(capture.exchanges(lines, since, -1, 4)), [(3, "请求", "答复", "")])
        self.assertEqual(list(capture.exchanges(lines, 0, -1, 4)), [(3, "请求", "答复", "")])
        with self.assertRaises(ValueError):
            list(capture.exchanges(lines, 0, -1, 5))

    def test_incremental(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            state = root / "state.json"
            log = root / "01234567-abcd-4321-9876-123456789abc/.system_generated/logs/transcript_full.jsonl"
            log.parent.mkdir(parents=True)
            log.write_bytes(event(0, "问题") + event(1))
            send = Mock()
            ready = Mock(return_value=None)
            capture.scan(root, state, send, ready)
            send.assert_not_called()
            capture.save(state, {"since": 0, "sessions": {}})
            capture.scan(root, state, send, ready)
            send.assert_not_called()
            ready.return_value = 2
            send.side_effect = OSError()
            self.assertFalse(capture.scan(root, state, send, ready))
            send.reset_mock(side_effect=True)
            capture.scan(root, state, send, ready)
            capture.scan(root, state, send, ready)
            send.assert_called_once_with(log.parents[2].name, "问题", "答复", "")
            with log.open("ab") as stream:
                stream.write(event(2, "继续") + event(3))
            ready.return_value = 4
            capture.scan(root, state, send, ready)
            self.assertEqual(send.call_count, 2)
            self.assertEqual(send.call_args.args[1], "继续")

    def test_defer_incomplete_then_retry(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            state = root / "state.json"
            log = root / "01234567-abcd-4321-9876-123456789abc/.system_generated/logs/transcript_full.jsonl"
            log.parent.mkdir(parents=True)
            ready = Mock(return_value=4)
            send = Mock()
            capture.save(state, {"since": 0, "sessions": {}})
            initial = state.read_bytes()
            prefix = event(0, "first") + event(1) + event(2, "second")
            for ending in (b"", event(3)[:-1]):
                log.write_bytes(prefix + ending)
                self.assertTrue(capture.scan(root, state, send, ready))
                send.assert_not_called()
                self.assertEqual(state.read_bytes(), initial)
            log.write_bytes(prefix + b"bad-json\n")
            self.assertFalse(capture.scan(root, state, send, ready))
            send.assert_not_called()
            self.assertEqual(state.read_bytes(), initial)
            log.write_bytes(prefix + event(3))
            for _ in range(2):
                self.assertTrue(capture.scan(root, state, send, ready))
            self.assertEqual([call.args[1] for call in send.call_args_list], ["first", "second"])

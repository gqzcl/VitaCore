#!/usr/bin/env bash
# Validate the envelope before sending one request. pavo strips ephemeral content.

pavo_bin=${PAVO_BIN:-pavo}
if [[ -z ${PAVO_BIN:-} && -x ./bin/pavo ]]; then
    pavo_bin=./bin/pavo
fi

command -v -- "$pavo_bin" >/dev/null || { printf 'pavo_ingest: pavo not found\n' >&2; exit 127; }
command -v python3 >/dev/null || { printf 'pavo_ingest: python3 not found\n' >&2; exit 127; }

payload=$(python3 -c '
import argparse
import json
import sys

parser = argparse.ArgumentParser(prog="pavo_ingest.sh", allow_abbrev=False)
parser.add_argument("--session", dest="session_id")
parser.add_argument("--scope", dest="scope_domain")
parser.add_argument("--channel")
overrides = vars(parser.parse_args())
try:
    payload = json.load(sys.stdin)
except (ValueError, RecursionError):
    parser.error("expected valid JSON on stdin")
if isinstance(payload, list):
    payload = {"turns": payload}
if not isinstance(payload, dict):
    parser.error("expected an ingest object or a turns array")

for key, default in (("session_id", ""), ("scope_domain", "general"), ("channel", "hook")):
    value = overrides[key] if overrides[key] is not None else payload.get(key, default)
    if not isinstance(value, str) or not value.strip():
        parser.error(f"{key} must be a non-empty string")
    payload[key] = value

if "turns" in payload:
    turns = payload["turns"]
    if not isinstance(turns, list) or not turns or not all(isinstance(turn, dict) for turn in turns):
        parser.error("turns must be a non-empty array of objects")
elif not any(isinstance(payload.get(key), str) and payload[key].strip()
             for key in ("user_text", "assistant_text")):
    parser.error("expected user_text or assistant_text")

print(json.dumps(payload))
' "$@") || exit $?

exec "$pavo_bin" ingest --stdin <<< "$payload"

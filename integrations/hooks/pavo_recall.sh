#!/usr/bin/env bash
# Recall failures must never interrupt prompt submission or emit partial output.
exec 2>/dev/null

case ${1-} in
    --query) query=${2-} ;;
    --query=*) query=${1#--query=} ;;
    *) query=${1-} ;;
esac

pavo_bin=${PAVO_BIN:-pavo}
if [[ -z ${PAVO_BIN:-} && -x ./bin/pavo ]]; then
    pavo_bin=./bin/pavo
fi
command -v -- "$pavo_bin" >/dev/null || exit 0

if (( $# == 0 )); then
    [[ ! -t 0 ]] || exit 0
    # A hook host must close its input. Bound the read even if it doesn't.
    IFS= read -r -d '' -t 0.3 query || [[ $? -eq 1 ]] || exit 0
    case ${query#"${query%%[![:space:]]*}"} in
        '{'*|'['*)
            # Without a decoder, skip structured input instead of recalling on metadata.
            command -v python3 >/dev/null || exit 0
            query=$(printf '%s' "$query" | python3 -c '
import json
import sys

raw = sys.stdin.read()
try:
    event = json.loads(raw)
except ValueError:
    sys.stdout.write(raw)
else:
    if isinstance(event, dict):
        for key in ("prompt", "query", "user_prompt"):
            value = event.get(key)
            if isinstance(value, str) and value.strip():
                sys.stdout.write(value)
                break
') || exit 0
            ;;
    esac
fi
[[ $query == *[![:space:]]* ]] || exit 0

args=(recall --format ephemeral --timeout-ms "${PAVO_RECALL_TIMEOUT_MS:-200}"
      --mode "${PAVO_MODE:-work_engineering}" "--work-tools=${PAVO_WORK_TOOLS:-true}")
if [[ -n ${PAVO_SCOPES:-} ]]; then
    args+=(--scope "$PAVO_SCOPES")
fi
args+=(-- "$query")

if command -v timeout >/dev/null; then
    output=$(timeout -s KILL 0.3s "$pavo_bin" "${args[@]}" </dev/null) || exit 0
elif command -v python3 >/dev/null; then
    output=$(python3 -c '
import subprocess
import sys

result = subprocess.run(sys.argv[1:], stdin=subprocess.DEVNULL,
                        stdout=subprocess.PIPE, timeout=0.3, check=True)
sys.stdout.buffer.write(result.stdout)
' "$pavo_bin" "${args[@]}") || exit 0
else
    exit 0
fi

if [[ -n $output ]]; then
    printf '%s\n' "$output"
fi
exit 0

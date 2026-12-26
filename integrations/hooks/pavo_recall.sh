#!/usr/bin/env bash
# Recall failures must never interrupt prompt submission or emit partial output.
exec 2>/dev/null

log_debug() {
    [[ ${PAVO_HOOK_DEBUG:-0} == 1 ]] || return 0
    local log_file=${PAVO_HOOK_LOG:-$HOME/.local/state/pavo/hook.log}
    (umask 077
     mkdir -p -- "$(dirname -- "$log_file")" &&
         printf '[%s] %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*" >> "$log_file")
}

case ${1-} in
    --query) query=${2-} ;;
    --query=*) query=${1#--query=} ;;
    *) query=${1-} ;;
esac

if (( $# == 0 )); then
    [[ ! -t 0 ]] || exit 0
    # A hook host must close its input. Bound the read even if it doesn't.
    if (( BASH_VERSINFO[0] < 4 )); then
        # macOS Bash 3.2 rejects fractional read deadlines.
        query=$(python3 -c '
import signal, sys
signal.setitimer(signal.ITIMER_REAL, 0.3)
sys.stdout.buffer.write(sys.stdin.buffer.read())
') || exit 0
    else
        IFS= read -r -d '' -t 0.3 query || [[ $? -eq 1 ]] || exit 0
    fi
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

budget=${PAVO_RECALL_BUDGET:-1500}
# Reject malformed limits before either transport can silently widen them.
[[ $budget =~ ^[1-9][0-9]{0,3}$ ]] && (( budget <= 1800 )) || exit 0
mode=${PAVO_MODE:-work_engineering}
work_tools=${PAVO_WORK_TOOLS:-true}
include_graveyard=${PAVO_INCLUDE_GRAVEYARD:-true}

if [[ -n ${PAVO_URL:-} ]] && command -v curl >/dev/null && command -v python3 >/dev/null; then
    headers=(-H 'Content-Type: application/json')
    if [[ -n ${PAVO_MEMORY_API_KEY:-} ]]; then
        headers+=(-H "X-Memory-Api-Key: $PAVO_MEMORY_API_KEY")
    fi
    if payload=$(python3 -c '
import json
import sys

query, mode, work_tools, graveyard, scopes, budget = sys.argv[1:]
flags = {"1": True, "t": True, "true": True, "0": False, "f": False, "false": False}
# Existing gateways read query/mode/scopes. Keep both names on the wire.
payload = {"automatic": True, "budget_tokens": int(budget), "query_text": query, "query": query, "active_mode": mode, "mode": mode,
           "has_work_tools": flags[work_tools.lower()], "include_graveyard": flags[graveyard.lower()]}
if scopes:
    payload["allowed_scopes"] = payload["scopes"] = scopes.split(",")
print(json.dumps(payload))
' "$query" "$mode" "$work_tools" "$include_graveyard" "${PAVO_SCOPES:-}" "$budget") &&
        response=$(curl -q -fsS --max-time 0.25 "${headers[@]}" --data-binary @- \
            --write-out $'\n%{http_code}' -- "${PAVO_URL%/}/internal/recall" <<< "$payload") &&
        [[ ${response##*$'\n'} == 2[0-9][0-9] ]]; then
        if output=$(python3 -c '
import json
import sys

response = json.load(sys.stdin)
text = response.get("ephemeral_text") if isinstance(response, dict) else None
if isinstance(text, str):
    sys.stdout.write(text)
' <<< "${response%$'\n'*}"); then
            [[ -z $output ]] || printf '%s\n' "$output"
            log_debug "HTTP recall succeeded"
        else
            log_debug "HTTP recall succeeded but returned invalid JSON"
        fi
        exit 0
    fi
    log_debug "HTTP recall failed; falling back to CLI"
fi

pavo_bin=${PAVO_BIN:-pavo}
if [[ -z ${PAVO_BIN:-} && -x ./bin/pavo ]]; then
    pavo_bin=./bin/pavo
fi
command -v -- "$pavo_bin" >/dev/null || { log_debug "pavo executable unavailable"; exit 0; }

args=(recall --format ephemeral --budget "$budget" --timeout-ms "${PAVO_RECALL_TIMEOUT_MS:-200}"
      --mode "$mode" "--work-tools=$work_tools" "--graveyard=$include_graveyard")
if [[ -n ${PAVO_SCOPES:-} ]]; then
    args+=(--scope "$PAVO_SCOPES")
fi
args+=(-- "$query")

if command -v timeout >/dev/null; then
    output=$(timeout -s KILL 0.3s "$pavo_bin" "${args[@]}" </dev/null) ||
        { log_debug "CLI recall failed or timed out"; exit 0; }
elif command -v python3 >/dev/null; then
    output=$(python3 -c '
import subprocess
import sys

result = subprocess.run(sys.argv[1:], stdin=subprocess.DEVNULL,
                        stdout=subprocess.PIPE, timeout=0.3, check=True)
sys.stdout.buffer.write(result.stdout)
' "$pavo_bin" "${args[@]}") || { log_debug "CLI recall failed or timed out"; exit 0; }
else
    exit 0
fi

if [[ -n $output ]]; then
    printf '%s\n' "$output"
fi
log_debug "CLI recall succeeded"
exit 0

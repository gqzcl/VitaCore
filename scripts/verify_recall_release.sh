#!/usr/bin/env bash
# Offline by default. Only --pg-test permits migrations and test writes.
set -euo pipefail
cd "$(dirname "$0")/.."
step=preflight
trap 'rc=$?; if ((rc)); then echo "FAIL  $step" >&2; fi' EXIT
run() {
    step=$1
    shift
    "$@"
    echo "PASS  $step"
}
[[ $# == 0 || ( $# == 1 && $1 == --pg-test ) ]] || { echo "Usage: $0 [--pg-test]"; exit 2; }
dsn=${RECALL_TEST_DSN:-}
unset RECALL_TEST_DSN DATABASE_URL PAVO_MEMORY_TEST_DATABASE_URL PAVO_DREAM_TEST_DATABASE_URL VITACORE_UPDATE_REPLAY
head=$(git rev-parse --short=7 HEAD)
echo "HEAD $head — compare with GitHub main before release. 14cfc66 was the read-only checkout."
if [[ $head == 14cfc66* || -n $(git status --porcelain) ]]; then
    echo "WARN  Verify local changes or use a fresh checkout. Do not reset this workspace."
fi

if [[ $# == 1 ]]; then
    step="dedicated PG18 test database guard"
    # A single explicit host and database. No service, dbname or host overrides.
    uri='^postgres(ql)?://([a-zA-Z0-9_.-]+@)?[a-zA-Z0-9.-]+(:[0-9]+)?/([a-z][a-z0-9_]*_test)([?]sslmode=(disable|require|verify-ca|verify-full))?$'
    [[ $dsn =~ $uri ]] || { echo "Require RECALL_TEST_DSN for a disposable *_test database"; exit 2; }
    db=${BASH_REMATCH[4]}
    unset PGSERVICE PGHOSTADDR PGOPTIONS
    actual=$(PGCONNECT_TIMEOUT=5 psql -d "$dsn" -XAtq -w -v ON_ERROR_STOP=1 -c "SELECT current_database(), current_setting('server_version_num')::int / 10000")
    [[ $actual == "$db|18" ]] || { echo "Unexpected database or version"; exit 2; }
    echo "PASS  $step ($db)"
fi

run "offline race" go test -count=1 -race ./internal/core ./internal/insight ./internal/internalapi ./internal/memory ./internal/mcp \
    -run '^Test(Write|CommitMemory|CaptureGuidance|AgentCatalogCoverageAndExamples|ResolveEffectiveScopes|RecallScopeAndRendering|Hook|RenderEphemeral|Thread|ProjectQuestion|RecentThread|CurrentLesson|ResumeDeduplicates|ResumeEvent|ResumeCompact)'
run "1500/720/210 replay" go test -count=1 -race ./internal/dream ./internal/memory ./internal/mcp \
    -run '^Test(REMResumeContract|ResumeContract|ResumeWireContract)$'
run "frontend" npm --prefix web test
run "Hook" python3 integrations/hooks/test_hooks.py
run "Linux AGY capture" python3 -m unittest discover -s integrations/antigravity -p test_capture.py

if [[ $# == 0 ]]; then
    echo "SKIP  PG18 migrations and integration tests (offline mode)"
    exit 0
fi
step="PG18 migrations ($db)"
GOOSE_DRIVER=postgres GOOSE_DBSTRING="$dsn" goose -dir internal/store/migrations up
echo "PASS  $step"
step="PG18 correction chain"
log=$(mktemp)
trap 'rm -f "$log"; echo "FAIL  $step" >&2' EXIT
PAVO_MEMORY_TEST_DATABASE_URL="$dsn" go test -race -count=1 -v ./internal/memory \
    -run '^TestMemoryDB(WriteCandidates|ResumeCorrectionChain|LessonCorrection|Continuity|PracticeLinks|NamedProjectBeforeEventLimit|ProjectTermsBeforeLimit)$' | tee "$log"
[[ $(grep -c '^--- PASS: TestMemoryDB' "$log") == 7 ]]
echo "PASS  $step"
step="PG18 legacy summary grouping"
PAVO_DREAM_TEST_DATABASE_URL="$dsn" go test -race -count=1 -v ./internal/dream \
    -run '^TestDreamDBSummaryLegacyGrouping$' | tee "$log"
grep -q '^--- PASS: TestDreamDBSummaryLegacyGrouping ' "$log"
[[ $(grep -c '^[[:space:]]*--- PASS: TestDreamDBSummaryLegacyGrouping/' "$log") == 2 ]]
rm -f "$log"
trap - EXIT
echo "PASS  $step"

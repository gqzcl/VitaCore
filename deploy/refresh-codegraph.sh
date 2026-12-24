#!/bin/sh
# Run in the operator-owned build directory. Only import the commit already
# fetched from origin, never the worktree or an unpublished local main.
set -eu
umask 077
: "${VITACORE_REPO:?set VITACORE_REPO in index.env}"
: "${PAVO_CODEGRAPH_DIR:?set PAVO_CODEGRAPH_DIR in index.env}"
sha=$(git -C "$VITACORE_REPO" rev-parse --verify 'refs/remotes/origin/main^{commit}')
if [ ! -d snapshot ]; then
    git init -q --initial-branch=build snapshot
fi
# Keep a private ref so a concurrent fetch cannot silently change the build input.
git -C snapshot -c protocol.allow=never -c protocol.file.allow=always \
    fetch -q --no-tags --no-write-fetch-head --no-recurse-submodules \
    "$VITACORE_REPO" "+$sha:refs/heads/main"
set --
if [ "${PAVO_PUBLISH_SOURCE:-0}" = 1 ]; then set -- --publish-source; fi
exec ./pavo codegraph index --project VitaCore --repo "$PWD/snapshot" \
    --ref refs/heads/main --spannercg "$PWD/tools/node_modules/.bin/spannercg" \
    --scip-go "$PWD/tools/scip-go" "$@"

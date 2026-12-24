#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
ARCH="$(uname -m)"
case "$ARCH" in
  arm64|aarch64) GOARCH=arm64 ;;
  x86_64) GOARCH=amd64 ;;
  *) echo "unsupported arch: $ARCH" >&2; exit 1 ;;
esac

BIN_DIR="$HOME/.local/bin"
mkdir -p "$BIN_DIR"

echo "Building pavo for darwin/$GOARCH (CGO_ENABLED=0)..."
(
  cd "$REPO_ROOT"
  CGO_ENABLED=0 GOOS=darwin GOARCH="$GOARCH" go build -buildvcs=false -trimpath -ldflags="-s -w" -o "$BIN_DIR/pavo.tmp" ./cmd/pavo
)
chmod 700 "$BIN_DIR/pavo.tmp"
mv "$BIN_DIR/pavo.tmp" "$BIN_DIR/pavo"

# Clean up legacy pavo-mac symlink if present.
if [[ -L "$BIN_DIR/pavo-mac" ]]; then
  rm -f "$BIN_DIR/pavo-mac"
fi

UID_NUM="$(id -u)"
for label in io.vitacore.agy io.vitacore.codex-retry; do
  plist="$HOME/Library/LaunchAgents/${label}.plist"
  if [[ -f "$plist" ]]; then
    if launchctl print "gui/${UID_NUM}/${label}" >/dev/null 2>&1; then
      launchctl kickstart -k "gui/${UID_NUM}/${label}" || true
    else
      launchctl bootstrap "gui/${UID_NUM}" "$plist" || true
    fi
  fi
done

echo "Installed pure-Go pavo to $BIN_DIR/pavo"

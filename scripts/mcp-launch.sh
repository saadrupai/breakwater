#!/usr/bin/env bash
# Starts the Breakwater MCP server for the current folder. Uses `breakwater` from PATH if
# installed; otherwise builds it once from this plugin's source (needs Go 1.23+).
set -euo pipefail
root="${CLAUDE_PLUGIN_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"

if command -v breakwater >/dev/null 2>&1; then
  exec breakwater mcp "$@"
fi

bin="$root/bin/breakwater"
if [ ! -x "$bin" ] || [ -n "$(find "$root/cmd" "$root/internal" -name '*.go' -newer "$bin" -print -quit 2>/dev/null)" ]; then
  if ! command -v go >/dev/null 2>&1; then
    echo "breakwater: Go 1.23+ is needed to build the MCP server, or install breakwater on your PATH" >&2
    exit 1
  fi
  mkdir -p "$root/bin"
  (cd "$root" && go build -o "$bin" ./cmd/breakwater) >&2
fi
exec "$bin" mcp "$@"

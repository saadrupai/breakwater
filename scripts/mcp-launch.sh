#!/usr/bin/env bash
# Starts the Breakwater MCP server. Order: `breakwater` on PATH; otherwise build this plugin's source
# (Go 1.23+); otherwise download the release binary for this machine from GitHub, verify its SHA-256
# checksum and cache it.
set -euo pipefail
root="${CLAUDE_PLUGIN_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
bin="$("$root/scripts/find-binary.sh" build)" || exit 1
exec "$bin" mcp "$@"

#!/usr/bin/env bash
# Runs a Breakwater hook with the cached binary. Never blocks: if the binary isn't there yet
# (the MCP server downloads it on first start), it exits quietly.
version="__VERSION__"
input="$(cat)"
bin=""
if command -v breakwater >/dev/null 2>&1; then
  bin="$(command -v breakwater)"
else
  for exe in breakwater breakwater.exe; do
    cand="${CLAUDE_PLUGIN_DATA:-${XDG_CACHE_HOME:-$HOME/.cache}/breakwater}/$version/$exe"
    [ -x "$cand" ] && bin="$cand"
  done
fi
[ -n "$bin" ] || exit 0
printf '%s' "$input" | "$bin" hook "$@" 2>/dev/null
exit 0

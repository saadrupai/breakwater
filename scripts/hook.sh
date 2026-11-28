#!/usr/bin/env bash
# Runs a Breakwater hook. Never blocks the user: any failure here exits 0 with no decision.
root="${CLAUDE_PLUGIN_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
input="$(cat)"
bin=""
if command -v breakwater >/dev/null 2>&1; then
  bin="$(command -v breakwater)"
else
  bin="$root/bin/breakwater"
  if command -v go >/dev/null 2>&1 && { [ ! -x "$bin" ] || [ -n "$(find "$root/cmd" "$root/internal" -name '*.go' -newer "$bin" -print -quit 2>/dev/null)" ]; }; then
    mkdir -p "$root/bin" && (cd "$root" && go build -o "$bin" ./cmd/breakwater) >/dev/null 2>&1
  fi
fi
[ -x "$bin" ] || exit 0
printf '%s' "$input" | "$bin" hook "$@" 2>/dev/null
exit 0

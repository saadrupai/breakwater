#!/usr/bin/env bash
# Runs a Breakwater hook. Never blocks the user: any failure here exits 0 with no decision.
root="${CLAUDE_PLUGIN_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
input="$(cat)"
bin="$("$root/scripts/find-binary.sh" quick 2>/dev/null)"
[ -n "$bin" ] && [ -x "$bin" ] || exit 0
printf '%s' "$input" | "$bin" hook "$@" 2>/dev/null
exit 0

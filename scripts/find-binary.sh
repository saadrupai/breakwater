#!/usr/bin/env bash
# Prints the path of a breakwater binary, building or downloading it if needed.
# Usage: find-binary.sh build   (may build or download; errors go to stderr)
#        find-binary.sh quick   (only what is already there; used by hooks so they never wait)
set -euo pipefail
mode="${1:-build}"
root="${CLAUDE_PLUGIN_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
repo="saadrupai/breakwater"
version="$(sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' "$root/.claude-plugin/plugin.json" | head -1)"

if command -v breakwater >/dev/null 2>&1; then command -v breakwater; exit 0; fi

local_bin="$root/bin/breakwater"
stale() { [ ! -x "$local_bin" ] || [ -n "$(find "$root/cmd" "$root/internal" -name '*.go' -newer "$local_bin" -print -quit 2>/dev/null)" ]; }
if [ -d "$root/cmd/breakwater" ] && command -v go >/dev/null 2>&1; then
  if stale; then
    [ "$mode" = quick ] && { [ -x "$local_bin" ] && echo "$local_bin"; exit 0; }
    mkdir -p "$root/bin" && (cd "$root" && go build -o "$local_bin" ./cmd/breakwater) >&2
  fi
  echo "$local_bin"; exit 0
fi

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$os" in
  linux|darwin) ext="tar.gz"; exe="breakwater" ;;
  mingw*|msys*|cygwin*) os="windows"; ext="zip"; exe="breakwater.exe" ;;
  *) echo "breakwater: unsupported system $os; install Go 1.23+ to build from source" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch="amd64" ;;
  aarch64|arm64) arch="arm64" ;;
  *) echo "breakwater: unsupported CPU $(uname -m); install Go 1.23+ to build from source" >&2; exit 1 ;;
esac
cache="${CLAUDE_PLUGIN_DATA:-${XDG_CACHE_HOME:-$HOME/.cache}/breakwater}/$version"
bin="$cache/$exe"
if [ -x "$bin" ]; then echo "$bin"; exit 0; fi
[ "$mode" = quick ] && exit 0

base="${BREAKWATER_RELEASES:-https://github.com/$repo/releases/download}/v$version"
name="breakwater_${version}_${os}_${arch}.${ext}"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
fetch() { if command -v curl >/dev/null 2>&1; then curl -fsSL "$1" -o "$2"; else wget -q "$1" -O "$2"; fi; }
fetch "$base/$name" "$tmp/$name" || { echo "breakwater: download failed: $base/$name (or install Go 1.23+ to build from source)" >&2; exit 1; }
fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" || { echo "breakwater: checksum file missing" >&2; exit 1; }
want="$(grep " $name\$" "$tmp/SHA256SUMS" | cut -d' ' -f1)"
if command -v sha256sum >/dev/null 2>&1; then got="$(sha256sum "$tmp/$name" | cut -d' ' -f1)"; else got="$(shasum -a 256 "$tmp/$name" | cut -d' ' -f1)"; fi
if [ -z "$want" ] || [ "$want" != "$got" ]; then
  echo "breakwater: checksum mismatch for $name; refusing to run it" >&2; exit 1
fi
mkdir -p "$cache" "$tmp/x"
if [ "$ext" = zip ]; then unzip -oq "$tmp/$name" -d "$tmp/x"; else tar -xzf "$tmp/$name" -C "$tmp/x"; fi
mv "$tmp/x/$exe" "$bin.partial" && chmod +x "$bin.partial" && mv "$bin.partial" "$bin"
echo "$bin"

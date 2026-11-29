#!/usr/bin/env bash
# Starts the Breakwater MCP server. Uses `breakwater` from PATH if installed; otherwise downloads the
# release for this machine once, verifies its SHA-256 checksum and caches it.
set -euo pipefail
version="__VERSION__"
base="${BREAKWATER_RELEASES:-https://github.com/__REPO__/releases/download}/v$version"

if command -v breakwater >/dev/null 2>&1; then exec breakwater mcp "$@"; fi

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$os" in
  linux|darwin) ext="tar.gz"; exe="breakwater" ;;
  mingw*|msys*|cygwin*) os="windows"; ext="zip"; exe="breakwater.exe" ;;
  *) echo "breakwater: unsupported system $os" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch="amd64" ;;
  aarch64|arm64) arch="arm64" ;;
  *) echo "breakwater: unsupported CPU $(uname -m)" >&2; exit 1 ;;
esac

cache="${CLAUDE_PLUGIN_DATA:-${XDG_CACHE_HOME:-$HOME/.cache}/breakwater}/$version"
bin="$cache/$exe"
if [ ! -x "$bin" ]; then
  mkdir -p "$cache"
  tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
  name="breakwater_${version}_${os}_${arch}.${ext}"
  fetch() { if command -v curl >/dev/null 2>&1; then curl -fsSL "$1" -o "$2"; else wget -q "$1" -O "$2"; fi; }
  fetch "$base/$name" "$tmp/$name" || { echo "breakwater: download failed: $base/$name" >&2; exit 1; }
  fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" || { echo "breakwater: checksum file missing" >&2; exit 1; }
  want="$(grep " $name\$" "$tmp/SHA256SUMS" | cut -d' ' -f1)"
  if command -v sha256sum >/dev/null 2>&1; then got="$(sha256sum "$tmp/$name" | cut -d' ' -f1)"; else got="$(shasum -a 256 "$tmp/$name" | cut -d' ' -f1)"; fi
  if [ -z "$want" ] || [ "$want" != "$got" ]; then
    echo "breakwater: checksum mismatch for $name; refusing to run it" >&2; exit 1
  fi
  if [ "$ext" = zip ]; then unzip -oq "$tmp/$name" -d "$tmp/x"; else mkdir -p "$tmp/x" && tar -xzf "$tmp/$name" -C "$tmp/x"; fi
  mv "$tmp/x/$exe" "$bin.partial" && chmod +x "$bin.partial" && mv "$bin.partial" "$bin"
fi
exec "$bin" mcp "$@"

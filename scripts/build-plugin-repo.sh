#!/usr/bin/env bash
# Assembles the public plugin repository (no source code) in dist/breakwater-plugin.
# Usage: scripts/build-plugin-repo.sh VERSION [owner/repo]
set -euo pipefail
version="${1:?usage: scripts/build-plugin-repo.sh VERSION [owner/repo]}"
repo="${2:-saadrupai/breakwater-plugin}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out="$root/dist/breakwater-plugin"
rm -rf "$out" && mkdir -p "$out/.claude-plugin" "$out/scripts" "$out/hooks"
cp -r "$root/commands" "$root/skills" "$root/docs" "$out/"
cp "$root/hooks/hooks.json" "$out/hooks/hooks.json"
for f in launch.sh hook.sh; do
  sed -e "s#__VERSION__#$version#g" -e "s#__REPO__#$repo#g" "$root/distrib/$f" > "$out/scripts/$f"
  chmod +x "$out/scripts/$f"
done
sed -e "s#__REPO__#$repo#g" "$root/distrib/README.md" > "$out/README.md"
cp "$root/distrib/LICENSE" "$out/LICENSE"
cat > "$out/.mcp.json" <<JSON
{
  "mcpServers": {
    "breakwater": { "command": "bash", "args": ["\${CLAUDE_PLUGIN_ROOT}/scripts/launch.sh"] }
  }
}
JSON
cat > "$out/.claude-plugin/plugin.json" <<JSON
{
  "name": "breakwater",
  "version": "$version",
  "description": "A senior QA for any codebase: coverage in every language, risk map, test only what changed, tests proven by mutation testing, API/E2E checks, bug reports and release sign-off.",
  "author": { "name": "Saad Rupai" },
  "homepage": "https://github.com/$repo",
  "license": "LicenseRef-Breakwater",
  "keywords": ["qa", "testing", "test-coverage", "mutation-testing", "api-testing", "e2e", "microservices", "mcp"]
}
JSON
cat > "$out/.claude-plugin/marketplace.json" <<JSON
{
  "\$schema": "https://anthropic.com/claude-code/marketplace.schema.json",
  "name": "breakwater",
  "description": "Breakwater: a senior QA inside Claude Code, for every language.",
  "owner": { "name": "Saad Rupai" },
  "plugins": [
    {
      "name": "breakwater",
      "description": "Coverage in every language, risk map, test only what changed, proven tests, API/E2E checks, bug reports, release sign-off.",
      "version": "$version",
      "author": { "name": "Saad Rupai" },
      "category": "development",
      "source": "./"
    }
  ]
}
JSON
# hooks call scripts/hook.sh, which in this repo is the cached-binary version
echo "plugin repo assembled in dist/breakwater-plugin for $repo v$version"

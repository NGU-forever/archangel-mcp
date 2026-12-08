#!/usr/bin/env bash
# Regenerate the plugin-market index for this bundle.
#
#   ./dsh-bundle/make-index.sh [commit]
#
# The version entry pins a Git commit, so run this AFTER the commit that adds or
# updates dsh-bundle/ is pushed: a commit that does not contain the bundle path
# installs nothing. Then publish index.json and icons/ side by side, and add the
# public URL in DSH under Plugins > Discover > Add index source.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
commit="${1:-$(git -C "$root" rev-parse HEAD)}"
remote="$(git -C "$root" remote get-url origin)"
# Normalize git@host:owner/repo(.git) to https://host/owner/repo
case "$remote" in
  git@*:*) remote="https://${remote#git@}"; remote="${remote/:/\/}" ;;
esac
remote="${remote%.git}"

pkg="$root/dsh-bundle/sc-search-mcp"
out="$root/dsh-bundle"
version="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["version"])' "$pkg/package.json")"
name="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["name"])' "$pkg/package.json")"
stamp="$(date +%s)"

mkdir -p "$out/icons"
cp "$pkg/icon.svg" "$out/icons/sc-search.svg"

cat > "$out/index.json" <<EOF
{
  "format": 1,
  "title": { "en": "SC Search", "zh": "星际公民资料库" },
  "description": {
    "en": "Community bundles for the Star Citizen knowledge base.",
    "zh": "《星际公民》本地资料库的插件源。"
  },
  "metadata": {
    "categories": {
      "game-data": { "title": { "en": "Game data", "zh": "游戏资料" } }
    }
  },
  "plugins": [
    {
      "name": "$name",
      "title": { "en": "Star Citizen knowledge search", "zh": "星际公民资料检索" },
      "description": {
        "en": "Local Star Citizen knowledge base over stdio MCP: sc_ask one-shot answers plus ship, commodity, mission, blueprint, and location lookups.",
        "zh": "通过 stdio MCP 接入本机《星际公民》资料库：sc_ask 一句话问答，另有飞船、商品、任务、蓝图、地点查询。"
      },
      "icon": "icons/sc-search.svg",
      "homepage": "$remote#readme",
      "repository": { "url": "$remote", "directory": "dsh-bundle/sc-search-mcp" },
      "metadata": { "category": "game-data" },
      "versions": [
        {
          "version": "$version",
          "publishTimestamp": $stamp,
          "source": { "type": "git", "url": "$remote", "commit": "$commit", "path": "dsh-bundle/sc-search-mcp" },
          "engines": { "dsh": ">=0.2.2-rc.5" }
        }
      ]
    }
  ]
}
EOF

echo "wrote $out/index.json"
echo "  package: $name@$version"
echo "  commit:  $commit"
echo "  repo:    $remote"

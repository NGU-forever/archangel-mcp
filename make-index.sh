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
# Pin the last commit that touched the bundle rather than plain HEAD, so
# re-running after only index.json changed produces an identical entry.
commit="${1:-$(git -C "$root" rev-list -1 HEAD -- dsh-bundle/sc-search-mcp 2>/dev/null || true)}"
commit="${commit:-$(git -C "$root" rev-parse HEAD)}"
remote="$(git -C "$root" remote get-url origin)"
# Normalize git@host:owner/repo(.git) to https://host/owner/repo
case "$remote" in
  git@*:*) remote="https://${remote#git@}"; remote="${remote/:/\/}" ;;
esac
remote="${remote%.git}"

pkg="$root/dsh-bundle/sc-search-mcp"
out="$root/dsh-bundle"
name="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["name"])' "$pkg/package.json")"

# The plugin version follows the project's release tag, not an independent
# counter: every `git tag vX.Y.Z` publishes the same X.Y.Z here, so a newer
# release always sorts above the last one in Discover. An explicit
# SC_SEARCH_PLUGIN_VERSION wins, which lets release_dsh_bundle.sh publish a
# version it has not tagged yet; package.json is the last resort.
pkg_version="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["version"])' "$pkg/package.json")"
tag_version="$(git -C "$root" describe --tags --abbrev=0 2>/dev/null | sed 's/^v//' || true)"
if [[ -n "${SC_SEARCH_PLUGIN_VERSION:-}" ]]; then
  version="$SC_SEARCH_PLUGIN_VERSION"
elif [[ -n "$tag_version" ]]; then
  version="$tag_version"
  if [[ "$tag_version" != "$pkg_version" ]]; then
    printf 'warn: package.json says %s but the latest tag is v%s — publishing %s; bump package.json to match\n' \
      "$pkg_version" "$tag_version" "$version" >&2
  fi
else
  version="$pkg_version"
fi
stamp="$(date +%s)"
# Keep a version's first publish time when it is regenerated unchanged.
if [[ -f "$out/index.json" ]]; then
  prev="$(python3 - "$out/index.json" "$version" <<'PY'
import json, sys
try:
    v = json.load(open(sys.argv[1]))["plugins"][0]["versions"][0]
    if v.get("version") == sys.argv[2]:
        print(int(v.get("publishTimestamp") or 0))
except Exception:
    pass
PY
)"
  if [[ -n "$prev" && "$prev" != "0" ]]; then
    stamp="$prev"
  fi
fi

mkdir -p "$out/icons"
cp "$pkg/icon.svg" "$out/icons/sc-search.svg"

# All localized text is Chinese in every language slot on purpose: Discover
# picks the text by UI language and falls back to `en`, so a Chinese-first
# entry shows Chinese whether the app runs in zh-CN or en-US. `en` must exist;
# its content is not constrained to English.
cat > "$out/index.json" <<EOF
{
  "format": 1,
  "title": { "en": "星际公民资料库", "zh": "星际公民资料库" },
  "description": {
    "en": "《星际公民》本地资料库的插件源。",
    "zh": "《星际公民》本地资料库的插件源。"
  },
  "metadata": {
    "categories": {
      "game-data": { "title": { "en": "游戏资料", "zh": "游戏资料" } }
    }
  },
  "plugins": [
    {
      "name": "$name",
      "title": { "en": "星际公民资料检索", "zh": "星际公民资料检索" },
      "description": {
        "en": "通过 stdio MCP 接入本机《星际公民》资料库：sc_ask 一句话问答，另有飞船、商品、任务、蓝图、地点查询。只读本机 SQLite，不联网。",
        "zh": "通过 stdio MCP 接入本机《星际公民》资料库：sc_ask 一句话问答，另有飞船、商品、任务、蓝图、地点查询。只读本机 SQLite，不联网。"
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

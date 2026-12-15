#!/usr/bin/env bash
# Publish (or refresh) the DSH plugin market entry for the sc-search bundle.
#
#   ./scripts/release_dsh_bundle.sh                 # use the latest git tag
#   ./scripts/release_dsh_bundle.sh --version 0.1.4 # explicit version
#   ./scripts/release_dsh_bundle.sh --dry-run       # print the plan, change nothing
#
# What it does, in this order (the order matters):
#   1. sync dsh-bundle/sc-search-mcp/package.json to the release version
#   2. commit that bump, so the version is part of the pinned commit
#   3. regenerate dsh-bundle/index.json (pins the commit from step 2)
#   4. commit the index and push main
#   5. publish dsh-bundle/ to gh-pages (the static index host)
#   6. poll the Pages URL until it reports the new version
#
# The version tracks the project's release tag: the market always lists the
# same number as `git tag vX.Y.Z`.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

BUNDLE="dsh-bundle/sc-search-mcp"
PKG="$BUNDLE/package.json"
INDEX="dsh-bundle/index.json"

VERSION=""
DRY_RUN=0
PUSH=1
VERIFY=1
PAGES_URL=""

usage() {
  sed -n '2,10p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) VERSION="${2:-}"; shift 2 ;;
    --pages-url) PAGES_URL="${2:-}"; shift 2 ;;
    --dry-run) DRY_RUN=1; shift ;;
    --no-push) PUSH=0; VERIFY=0; shift ;;
    --skip-verify) VERIFY=0; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

say()  { printf '\n\033[1m==> %s\033[0m\n' "$*"; }
warn() { printf 'warn: %s\n' "$*" >&2; }
die()  { printf 'error: %s\n' "$*" >&2; exit 1; }

run() {
  if [[ $DRY_RUN -eq 1 ]]; then
    printf '  [dry-run] %s\n' "$*"
  else
    "$@"
  fi
}

# --- preconditions -----------------------------------------------------------

[[ -f "$PKG" ]] || die "missing $PKG — run from the repository"
[[ -x dsh-bundle/make-index.sh ]] || die "dsh-bundle/make-index.sh is missing or not executable"
command -v python3 >/dev/null || die "python3 is required"

if [[ $DRY_RUN -eq 0 ]]; then
  if [[ -n "$(git status --porcelain)" ]]; then
    die "working tree is dirty — commit or stash first:
$(git status --short)"
  fi
fi

origin_url="$(git remote get-url origin 2>/dev/null || true)"
case "$origin_url" in
  "") die "no origin remote — the index pins a public Git URL" ;;
  /*|./*|../*|file://*)
    die "origin is a local path ($origin_url); the market installs with git+https, so the index needs a hosted remote" ;;
esac

if [[ $PUSH -eq 1 ]]; then
  git fetch --tags --quiet 2>/dev/null || warn "could not fetch tags; using local tags"
fi

# --- resolve the version -----------------------------------------------------

if [[ -z "$VERSION" ]]; then
  VERSION="$(git describe --tags --abbrev=0 2>/dev/null | sed 's/^v//' || true)"
  [[ -n "$VERSION" ]] || die "no git tag found — create one with: git tag v0.1.4"
fi
VERSION="${VERSION#v}"
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.]+)?$ ]] \
  || die "not a SemVer version: $VERSION"

if git rev-parse -q --verify "refs/tags/v$VERSION" >/dev/null; then
  say "release version $VERSION (tag v$VERSION)"
else
  warn "tag v$VERSION does not exist yet — the market entry will list $VERSION anyway,"
  warn "but cut the release first so the version means something: git tag v$VERSION"
  say "version $VERSION (untagged)"
fi

# --- 1. sync package.json ----------------------------------------------------

current="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["version"])' "$PKG")"
if [[ "$current" == "$VERSION" ]]; then
  say "$PKG already at $VERSION"
else
  say "package.json: $current -> $VERSION"
  run python3 - "$PKG" "$VERSION" <<'PY'
import re, sys
path, version = sys.argv[1], sys.argv[2]
text = open(path, encoding='utf-8').read()
new, n = re.subn(r'("version"\s*:\s*")[^"]*(")',
                 lambda m: m.group(1) + version + m.group(2), text, count=1)
if n != 1:
    sys.exit("could not find a version field")
open(path, 'w', encoding='utf-8').write(new)
PY
  run git add "$PKG"
  run git commit -q -m "chore(dsh): sync plugin version to v$VERSION"
fi

# --- 2. regenerate the index (pins the commit that carries the bundle) -------

pinned="$(git rev-list -1 HEAD -- dsh-bundle/sc-search-mcp 2>/dev/null || true)"
pinned="${pinned:-$(git rev-parse HEAD)}"
if ! git cat-file -e "$pinned:dsh-bundle/sc-search-mcp/package.json" 2>/dev/null; then
  die "the bundle is not committed at HEAD ($pinned) — commit dsh-bundle/ first"
fi

if [[ $DRY_RUN -eq 1 ]]; then
  say "dry-run: stopping before writing $INDEX"
  printf '  would pin %s\n' "$(git rev-parse --short "$pinned")"
  exit 0
fi

say "generating index pinned at $(git rev-parse --short "$pinned")"
SC_SEARCH_PLUGIN_VERSION="$VERSION" ./dsh-bundle/make-index.sh

# --- 3. commit and push ------------------------------------------------------

if [[ -n "$(git status --porcelain "$INDEX")" ]]; then
  run git add "$INDEX"
  run git commit -q -m "chore(dsh): publish $VERSION index"
else
  say "$INDEX already up to date"
fi

if [[ $PUSH -eq 1 ]]; then
  say "pushing main"
  # GitHub intermittently resets HTTP/2 here; HTTP/1.1 is reliable.
  run git -c http.version=HTTP/1.1 push origin HEAD:refs/heads/main

  say "publishing dsh-bundle/ to gh-pages (preserving /overlay)"
  if git -c http.version=HTTP/1.1 fetch origin gh-pages --quiet 2>/dev/null; then
    wt="$(mktemp -d "${TMPDIR:-/tmp}/sc-gh-pages.XXXXXX")"
    cleanup_wt() {
      git worktree remove --force "$wt" 2>/dev/null || rm -rf "$wt"
    }
    trap cleanup_wt EXIT
    git worktree add --detach "$wt" origin/gh-pages >/dev/null
    rsync -a --delete \
      --exclude='.git' \
      --exclude='.nojekyll' \
      --exclude='overlay' \
      --exclude='.DS_Store' \
      dsh-bundle/ "$wt/"
    rm -f "$wt/.DS_Store"
    git -C "$wt" add -A
    if git -C "$wt" diff --cached --quiet; then
      say "gh-pages already up to date"
    else
      git -C "$wt" commit -q -m "chore(dsh): publish $VERSION index and workbuddy plugin"
      run git -c http.version=HTTP/1.1 -C "$wt" push origin HEAD:refs/heads/gh-pages
    fi
    cleanup_wt
    trap - EXIT
  else
    split="$(git subtree split --prefix=dsh-bundle HEAD 2>/dev/null | tail -1)"
    [[ -n "$split" ]] || die "git subtree split produced no commit"
    run git -c http.version=HTTP/1.1 push origin "$split:refs/heads/gh-pages"
  fi
else
  say "skipping push (--no-push)"
fi

# --- 4. verify the published index ------------------------------------------

if [[ -z "$PAGES_URL" ]]; then
  remote="$(git remote get-url origin 2>/dev/null || true)"
  slug=""
  case "$remote" in
    git@github.com:*)     slug="${remote#git@github.com:}" ;;
    https://github.com/*) slug="${remote#https://github.com/}" ;;
  esac
  slug="${slug%.git}"
  if [[ -n "$slug" ]]; then
    owner="$(printf '%s' "${slug%%/*}" | tr '[:upper:]' '[:lower:]')"
    PAGES_URL="https://${owner}.github.io/${slug##*/}/index.json"
  fi
fi

if [[ $VERIFY -eq 1 && -n "$PAGES_URL" ]]; then
  say "waiting for $PAGES_URL to report $VERSION"
  if [[ $DRY_RUN -eq 1 ]]; then
    printf '  [dry-run] would poll the published index\n'
  else
    live=""
    for _ in $(seq 1 12); do
      sleep 10
      live="$(curl -fsS --max-time 20 "$PAGES_URL?cb=$RANDOM" 2>/dev/null \
        | python3 -c 'import json,sys;print(json.load(sys.stdin)["plugins"][0]["versions"][0]["version"])' 2>/dev/null || true)"
      [[ "$live" == "$VERSION" ]] && break
      printf '  still %s\n' "${live:-<no answer>}"
    done
    if [[ "$live" == "$VERSION" ]]; then
      printf '  live: %s\n' "$VERSION"
    else
      warn "Pages still reports '${live:-unknown}' — the build may still be running; recheck in a minute"
    fi
  fi
fi

say "done"
printf '  version : %s\n' "$VERSION"
printf '  index   : %s\n' "${PAGES_URL:-<no GitHub origin>}"
printf '  install : %s\n' "$(python3 -c '
import json
v = json.load(open("dsh-bundle/index.json"))["plugins"][0]["versions"][0]
print("git+" + v["source"]["url"] + ".git#" + v["source"]["commit"] + "&path:/" + v["source"]["path"])
')"

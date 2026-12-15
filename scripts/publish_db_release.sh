#!/usr/bin/env bash
# Export the local sc_knowledge.sqlite (stripping src_* + VACUUM + gzip) and
# publish sc_knowledge.sqlite.gz + db_manifest.json to the rolling GitHub
# Release tag `data-latest` so end users can run `sc-search update --db`.
#
# Usage:
#   ./scripts/publish_db_release.sh [--repo OWNER/REPO] [--tag data-latest] [--out dist/db] [--dry-run]
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

REPO=""
TAG="data-latest"
OUT_DIR="$ROOT/dist/db"
DRY_RUN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --repo) REPO="$2"; shift 2 ;;
    --tag) TAG="$2"; shift 2 ;;
    --out) OUT_DIR="$2"; shift 2 ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help)
      sed -n '2,7p' "$0"
      exit 0
      ;;
    *)
      echo "unknown arg: $1" >&2
      exit 2
      ;;
  esac
done

BIN="$ROOT/go/sc-search"
if [[ ! -x "$BIN" ]]; then
  echo "missing binary $BIN; build it first: cd go && go build -o sc-search ./cmd/sc-search" >&2
  exit 1
fi

if [[ -z "$REPO" ]]; then
  if command -v gh >/dev/null 2>&1; then
    REPO="$(gh repo view --json nameWithOwner -q .nameWithOwner 2>/dev/null || true)"
  fi
fi
if [[ -z "$REPO" ]]; then
  REPO="NGU-forever/archangel-mcp"
fi

BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
echo "==> Exporting DB snapshot to $OUT_DIR (base-url: $BASE_URL)"
"$BIN" ingest export-db --out "$OUT_DIR" --base-url "$BASE_URL"
ls -lh "$OUT_DIR/sc_knowledge.sqlite.gz" "$OUT_DIR/db_manifest.json"

if [[ "$DRY_RUN" -eq 1 ]]; then
  echo "==> Dry run complete; skipping GitHub Release upload."
  exit 0
fi

if ! command -v gh >/dev/null 2>&1; then
  echo "gh CLI not found; install GitHub CLI (https://cli.github.com/) or upload $OUT_DIR/* manually to release $TAG" >&2
  exit 1
fi

echo "==> Uploading to GitHub Release ${REPO}@${TAG}"
if ! gh release view "$TAG" --repo "$REPO" >/dev/null 2>&1; then
  gh release create "$TAG" --repo "$REPO" \
    --title "Knowledge DB Snapshot (${TAG})" \
    --notes "Rolling Star Citizen knowledge DB snapshot for \`sc-search update --db\`." \
    --latest=false \
    "$OUT_DIR/sc_knowledge.sqlite.gz" \
    "$OUT_DIR/db_manifest.json"
else
  gh release upload "$TAG" --repo "$REPO" --clobber \
    "$OUT_DIR/sc_knowledge.sqlite.gz" \
    "$OUT_DIR/db_manifest.json"
fi
echo "==> Published! Users can update with: sc-search update --db"

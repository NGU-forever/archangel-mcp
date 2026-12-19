#!/usr/bin/env bash
# 一键初始化并同步 SC Search 本地知识库（Go）
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

BIN="$ROOT/go/sc-search"
if [[ ! -x "$BIN" ]]; then
  if ! command -v go >/dev/null 2>&1; then
    echo "未找到 go 与 $BIN。请安装 Go 后重试。" >&2
    exit 1
  fi
  (cd "$ROOT/go" && go build -o sc-search ./cmd/sc-search)
fi

echo "==> 使用: $BIN"
echo "==> 项目: $ROOT"

if [[ ! -f "$ROOT/config/.env" && -f "$ROOT/config/.env.example" ]]; then
  cp "$ROOT/config/.env.example" "$ROOT/config/.env"
  echo "已创建 config/.env（可填入 UEX_API_TOKEN 以同步物价）"
fi

run() {
  echo ""
  echo "==> $*"
  "$BIN" "$@"
}

run_optional() {
  local label="$1"
  shift
  set +e
  run "$@"
  local ec=$?
  set -e
  if [[ "$ec" -ne 0 ]]; then
    echo "（跳过）$label"
  fi
}

run ingest init

# Source order matters for first-time builds: scmdb/sccraft/scw establish the
# ship and blueprint anchors before uex prices attach to them. Each stage only
# writes its own source rows, then the local consolidation pass merges everything.
SCCRAFT_OK=0
if [[ "${SYNC_BEST_EFFORT:-0}" == "1" ]]; then
  run_optional "scmdb 同步失败" ingest sync scmdb live
  if run ingest sync sccraft live; then
    SCCRAFT_OK=1
  else
    echo "（跳过）sccraft 同步失败，将回退使用 scw-blueprints"
  fi
  run_optional "scw 同步失败" ingest sync scw
  run_optional "scw-items 同步失败" ingest sync scw-items
  if [[ "$SCCRAFT_OK" != "1" || "${FORCE_SCW_BLUEPRINTS:-0}" == "1" ]]; then
    run_optional "scw-blueprints 同步失败" ingest sync scw-blueprints
  else
    echo "（跳过）scw-blueprints（已由 sccraft 提供最新蓝图数据；如需强制同步可设 FORCE_SCW_BLUEPRINTS=1）"
  fi
else
  run ingest sync scmdb live
  set +e
  run ingest sync sccraft live
  SC_EC=$?
  set -e
  if [[ "$SC_EC" -eq 0 ]]; then
    SCCRAFT_OK=1
  else
    echo "（回退）sccraft 同步失败，改用 scw-blueprints"
  fi
  run ingest sync scw
  run ingest sync scw-items
  if [[ "$SCCRAFT_OK" != "1" || "${FORCE_SCW_BLUEPRINTS:-0}" == "1" ]]; then
    run ingest sync scw-blueprints
  else
    echo "（跳过）scw-blueprints（已由 sccraft 提供最新蓝图数据；如需强制同步可设 FORCE_SCW_BLUEPRINTS=1）"
  fi
fi

set +e
SC_SEARCH_UEX_PRUNE_OTHER_VERSIONS=1 run ingest sync uex
UEX_EC=$?
set -e
if [[ "$UEX_EC" -ne 0 ]]; then
  echo "（跳过）uex 同步失败——若只需任务/飞船/中文，可忽略；查物价请配置 config/.env 中 UEX_API_TOKEN"
fi

if [[ "${SYNC_BEST_EFFORT:-0}" == "1" ]]; then
  run_optional "wiki 同步失败" ingest sync wiki
  run_optional "patch-notes 同步失败" ingest sync patch-notes
else
  run ingest sync wiki
  run ingest sync patch-notes
fi

run_optional "localization 同步失败——可稍后重试；若 data/raw 已有 global.*.ini 缓存，一般会自动回退使用" ingest sync localization

run ingest sync aliases
run_optional "sources 同步失败" ingest sync sources

echo ""
echo "==> 本地整合（去重 / 清洗 / 宽表物化）："
run ingest consolidate --report

if [[ "${SKIP_OFFLINE_ENHANCE:-0}" != "1" && -d "$ROOT/tools/offline/sc_offline" ]]; then
  PY_BIN=""
  if [[ -x "$ROOT/tools/offline/.venv/bin/python" ]]; then
    PY_BIN="$ROOT/tools/offline/.venv/bin/python"
  elif command -v python3 >/dev/null 2>&1; then
    PY_BIN="python3"
  fi
  if [[ -n "$PY_BIN" ]]; then
    echo ""
    echo "==> 离线检索增强（空间拓扑 / 拼音 / 向量）："
    set +e
    PYTHONPATH="$ROOT/tools/offline" "$PY_BIN" -m sc_offline.cli enhance-all --db "$ROOT/data/sc_knowledge.sqlite"
    OFF_EC=$?
    set -e
    if [[ "$OFF_EC" -ne 0 ]]; then
      echo "（跳过）离线增强失败——Go 查询仍可正常回退至 SQL 检索"
    fi
  fi
fi

echo ""
echo "==> 同步完成，最近状态："
run ingest status

echo ""
echo "完成。请在 Cursor 中重载 MCP（sc-search）后再提问。"

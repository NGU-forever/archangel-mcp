"""Canary smoke test for the shipped SQLite DB via the real MCP stdio server.
Zero third-party dependencies.
"""

from __future__ import annotations

import json
import os
import subprocess
import time
from pathlib import Path
from typing import Any

DEFAULT_CALLS: list[tuple[str, dict[str, Any], list[str]]] = [
    ("sc_entity_facts", {"name_or_id": "卡拉克", "kind": "ship"}, ["Carrack"]),
    ("sc_entity_facts", {"name_or_id": "Quantanium"}, ["Quantanium"]),
    ("sc_best_prices", {"commodity": "Gold", "side": "buy", "limit": 3}, ["Gold"]),
    ("sc_filter_entities", {"kind": "ship", "min_cargo_scu": 100, "sort_by": "cargo_scu", "limit": 5}, ["Hull", "C2", "Caterpillar", "Kraken", "Merchantman", "cargo_scu"]),
    ("sc_filter_entities", {"kind": "item", "item_type": "Shield", "size": 2, "limit": 5}, ["FR-76", "Rampart", "FullStop", "Sukoran", "Shield"]),
    ("sc_filter_entities", {"kind": "mission", "system": "Stanton", "limit": 3}, ["Stanton", "reward"]),
    ("sc_filter_entities", {"kind": "location", "system": "Stanton", "limit": 3}, ["Stanton"]),
    ("sc_mechanics", {"topic": "mining_and_crafting"}, ["mining"]),
]


def _send(proc: subprocess.Popen[str], payload: dict[str, Any]) -> None:
    assert proc.stdin is not None
    proc.stdin.write(json.dumps(payload, ensure_ascii=False) + "\n")
    proc.stdin.flush()


def _recv(proc: subprocess.Popen[str], req_id: int, timeout: float = 15.0) -> dict[str, Any]:
    assert proc.stdout is not None
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        line = proc.stdout.readline()
        if not line:
            stderr = proc.stderr.read() if proc.stderr else ""
            raise RuntimeError(f"MCP server exited unexpectedly while waiting for id={req_id}: {stderr[:400]}")
        line = line.strip()
        if not line:
            continue
        msg = json.loads(line)
        if msg.get("id") == req_id:
            return msg
    raise TimeoutError(f"timed out waiting for MCP response id={req_id}")


def run_smoke(
    binary: str | Path,
    db_path: str | Path,
    calls: list[tuple[str, dict[str, Any], list[str]]] | None = None,
    timeout: float = 15.0,
) -> dict[str, Any]:
    calls = calls or DEFAULT_CALLS
    env = os.environ.copy()
    env["SC_SEARCH_DB"] = str(Path(db_path).resolve())
    proc = subprocess.Popen(
        [str(binary), "mcp"],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        encoding="utf-8",
        env=env,
    )
    results: list[dict[str, Any]] = []
    failures: list[str] = []
    try:
        _send(
            proc,
            {
                "jsonrpc": "2.0",
                "id": 1,
                "method": "initialize",
                "params": {
                    "protocolVersion": "2024-11-05",
                    "capabilities": {},
                    "clientInfo": {"name": "sc-offline-smoke", "version": "1.0"},
                },
            },
        )
        init_resp = _recv(proc, 1, timeout=timeout)
        if "error" in init_resp:
            raise RuntimeError(f"MCP initialize failed: {init_resp['error']}")
        _send(proc, {"jsonrpc": "2.0", "method": "notifications/initialized"})

        for idx, (tool, arguments, expect_any) in enumerate(calls, start=2):
            t0 = time.monotonic()
            _send(
                proc,
                {
                    "jsonrpc": "2.0",
                    "id": idx,
                    "method": "tools/call",
                    "params": {"name": tool, "arguments": arguments},
                },
            )
            resp = _recv(proc, idx, timeout=timeout)
            ms = round((time.monotonic() - t0) * 1000, 1)
            body = json.dumps(resp, ensure_ascii=False)
            is_err = "error" in resp or bool(resp.get("result", {}).get("isError"))
            matched = (not expect_any) or any(tok.lower() in body.lower() for tok in expect_any)
            passed = (not is_err) and matched
            results.append({"tool": tool, "args": arguments, "ms": ms, "ok": passed})
            if not passed:
                reason = "isError/rpc error" if is_err else f"none of {expect_any} found"
                failures.append(f"{tool}({arguments}): {reason}")
    finally:
        if proc.stdin:
            proc.stdin.close()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()

    return {
        "ok": len(failures) == 0,
        "passed": sum(1 for r in results if r["ok"]),
        "total": len(results),
        "failures": failures,
        "results": results,
    }

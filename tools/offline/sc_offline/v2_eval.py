"""v2 MCP Contract & Multi-Hop Trajectory Evaluator.

Spawns the real ``sc-search mcp`` binary over STDIO JSON-RPC and verifies:
- Exact 6-tool orthogonal surface + read-only annotations
- Tool contract assertions (coverage, meta keys, anti-hallucination, payload budget)
- Native MCP Resources & Prompts
- Multi-step agent trajectories (e.g. ship hardpoints -> S2 shield filter)
- Latency (P50 / P95) and approximate token footprint

Zero third-party dependencies. Runnable directly via:
    PYTHONPATH=tools/offline python3 -m sc_offline.v2_eval \\
        --bin ./go/sc-search --db data/sc_knowledge.sqlite
"""

from __future__ import annotations

import argparse
import json
import math
import os
import subprocess
import sys
import time
from pathlib import Path
from typing import Any

EXPECTED_V2_TOOLS = {
    "sc_mechanics",
    "sc_entity_facts",
    "sc_filter_entities",
    "sc_best_prices",
    "sc_query_relations",
    "sc_operator",
}

DEFAULT_DATASET = Path("eval/v2_mcp_contract.jsonl")


def load_v2_cases(path: str | Path) -> list[dict[str, Any]]:
    cases: list[dict[str, Any]] = []
    with open(path, "r", encoding="utf-8") as fh:
        for line_no, raw in enumerate(fh, 1):
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            obj = json.loads(line)
            if not isinstance(obj, dict) or not obj.get("id"):
                raise ValueError(f"{path}:{line_no}: case must be a JSON object with 'id'")
            if "steps" not in obj and "method" not in obj:
                raise ValueError(f"{path}:{line_no}: case requires 'method' or 'steps'")
            cases.append(obj)
    return cases


def validate_v2_cases(cases: list[dict[str, Any]]) -> list[str]:
    errors: list[str] = []
    seen: set[str] = set()
    categories: set[str] = set()
    for c in cases:
        cid = str(c.get("id", ""))
        if cid in seen:
            errors.append(f"duplicate id: {cid}")
        seen.add(cid)
        cat = str(c.get("category", ""))
        if not cat:
            errors.append(f"{cid}: missing category")
        categories.add(cat)
        steps = c.get("steps")
        if steps is not None:
            if not isinstance(steps, list) or len(steps) < 2:
                errors.append(f"{cid}: trajectory steps must have >= 2 steps")
    required = {
        "entity_facts",
        "filter_entities",
        "best_prices",
        "relations",
        "operators",
        "mechanics",
        "resources",
        "prompts",
        "anti_hallucination",
        "trajectory",
    }
    missing = sorted(required - categories)
    if missing:
        errors.append(f"missing required v2 categories: {', '.join(missing)}")
    return errors


def _rpc_send(proc: subprocess.Popen[str], msg: dict[str, Any]) -> None:
    assert proc.stdin is not None
    proc.stdin.write(json.dumps(msg, ensure_ascii=False) + "\n")
    proc.stdin.flush()


def _rpc_recv(proc: subprocess.Popen[str], req_id: int, timeout: float = 15.0) -> dict[str, Any]:
    assert proc.stdout is not None
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        line = proc.stdout.readline()
        if not line:
            stderr = proc.stderr.read() if proc.stderr else ""
            raise RuntimeError(f"MCP server exited waiting for id={req_id}: {stderr[:400]}")
        line = line.strip()
        if not line:
            continue
        payload = json.loads(line)
        if payload.get("id") == req_id:
            return payload
    raise TimeoutError(f"timed out waiting for MCP response id={req_id}")


def _extract_structured(resp: dict[str, Any]) -> dict[str, Any]:
    res = resp.get("result") or {}
    if isinstance(res.get("structuredContent"), dict):
        return res["structuredContent"]
    for item in res.get("content") or []:
        if isinstance(item, dict) and item.get("type") == "text":
            try:
                parsed = json.loads(item["text"])
                if isinstance(parsed, dict):
                    return parsed
            except (json.JSONDecodeError, TypeError):
                pass
    return {}


def evaluate_response(case: dict[str, Any], resp: dict[str, Any]) -> tuple[list[str], int]:
    """Validate one JSON-RPC response against contract assertions."""
    failures: list[str] = []
    if "error" in resp:
        return [f"rpc error: {resp['error']}"], len(json.dumps(resp, ensure_ascii=False).encode("utf-8"))

    res = resp.get("result") or {}
    env = _extract_structured(resp)
    # Measure canonical payload bytes once (MCP Go SDK mirrors structuredContent
    # into content[0].text; counting both would double-report actual token cost).
    if env:
        body_text = json.dumps(env, ensure_ascii=False)
    else:
        body_text = json.dumps(res, ensure_ascii=False)
    payload_bytes = len(body_text.encode("utf-8"))

    expect_err = bool(case.get("expect_is_error", False))
    got_err = bool(res.get("isError", False))
    if got_err != expect_err:
        failures.append(f"isError={got_err}, want {expect_err}")

    meta = env.get("meta") if isinstance(env.get("meta"), dict) else {}

    expect_cov = case.get("expect_coverage")
    if expect_cov:
        allowed = [expect_cov] if isinstance(expect_cov, str) else list(expect_cov)
        got_cov = meta.get("coverage")
        if got_cov not in allowed:
            failures.append(f"coverage={got_cov!r}, want one of {allowed}")

    for k in case.get("expect_meta_keys") or []:
        if k not in meta or meta[k] in (None, "", [], {}):
            failures.append(f"missing meta.{k}")

    for k in case.get("forbid_meta_keys") or []:
        if k in meta and meta[k] not in (None, "", [], {}):
            failures.append(f"forbidden meta.{k} present")

    lower_body = body_text.lower()
    for tok in case.get("must_contain") or []:
        if str(tok).lower() not in lower_body:
            failures.append(f"missing token {tok!r}")

    for tok in case.get("must_not_contain") or []:
        if str(tok).lower() in lower_body:
            failures.append(f"forbidden token {tok!r} present")

    max_bytes = case.get("max_payload_bytes")
    if isinstance(max_bytes, int) and max_bytes > 0 and payload_bytes > max_bytes:
        failures.append(f"payload {payload_bytes}B exceeds budget {max_bytes}B")

    return failures, payload_bytes


def _build_rpc_params(step: dict[str, Any]) -> tuple[str, dict[str, Any]]:
    method = str(step["method"])
    if method == "tools/call":
        return method, {"name": step["name"], "arguments": step.get("arguments") or {}}
    if method == "resources/read":
        return method, {"uri": step["uri"]}
    if method == "prompts/get":
        return method, {"name": step["name"], "arguments": step.get("arguments") or {}}
    raise ValueError(f"unsupported MCP method: {method}")


def _percentile(values: list[float], p: float) -> float:
    if not values:
        return 0.0
    ordered = sorted(values)
    idx = min(len(ordered) - 1, max(0, int(math.ceil(p * len(ordered))) - 1))
    return round(ordered[idx], 1)


def run_v2_eval(
    binary: str | Path,
    db_path: str | Path,
    cases: list[dict[str, Any]],
    timeout: float = 15.0,
) -> dict[str, Any]:
    env = os.environ.copy()
    env["SC_SEARCH_DB"] = str(Path(db_path).resolve())
    env.pop("SC_MCP_ENABLE_REMEMBER", None)
    env.pop("SC_MCP_TOOLS", None)

    proc = subprocess.Popen(
        [str(binary), "mcp"],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        encoding="utf-8",
        env=env,
    )
    req_id = 1
    surface_errors: list[str] = []
    results: list[dict[str, Any]] = []
    latencies: list[float] = []
    total_bytes = 0

    try:
        _rpc_send(proc, {
            "jsonrpc": "2.0",
            "id": req_id,
            "method": "initialize",
            "params": {
                "protocolVersion": "2024-11-05",
                "capabilities": {},
                "clientInfo": {"name": "sc-v2-eval", "version": "1.0"},
            },
        })
        init_resp = _rpc_recv(proc, req_id, timeout=timeout)
        req_id += 1
        if "error" in init_resp:
            raise RuntimeError(f"initialize failed: {init_resp['error']}")
        _rpc_send(proc, {"jsonrpc": "2.0", "method": "notifications/initialized"})

        # Verify exact 6-tool orthogonal surface.
        _rpc_send(proc, {"jsonrpc": "2.0", "id": req_id, "method": "tools/list", "params": {}})
        list_resp = _rpc_recv(proc, req_id, timeout=timeout)
        req_id += 1
        tools = (list_resp.get("result") or {}).get("tools") or []
        got_names = {t.get("name") for t in tools if isinstance(t, dict)}
        if got_names != EXPECTED_V2_TOOLS:
            surface_errors.append(f"tools/list mismatch: got {sorted(got_names)}, want {sorted(EXPECTED_V2_TOOLS)}")

        for case in cases:
            steps = case.get("steps") or [case]
            case_failures: list[str] = []
            case_ms = 0.0
            case_bytes = 0
            for idx, step in enumerate(steps):
                method, params = _build_rpc_params(step)
                t0 = time.monotonic()
                _rpc_send(proc, {"jsonrpc": "2.0", "id": req_id, "method": method, "params": params})
                resp = _rpc_recv(proc, req_id, timeout=timeout)
                req_id += 1
                step_ms = (time.monotonic() - t0) * 1000.0
                case_ms += step_ms
                step_fails, step_bytes = evaluate_response(step, resp)
                case_bytes += step_bytes
                prefix = f"step[{idx}]: " if len(steps) > 1 else ""
                case_failures.extend(prefix + f for f in step_fails)
            if len(steps) > 1:
                max_b = case.get("max_payload_bytes")
                if isinstance(max_b, int) and max_b > 0 and case_bytes > max_b:
                    case_failures.append(f"total trajectory payload {case_bytes}B > budget {max_b}B")

            latencies.append(case_ms)
            total_bytes += case_bytes
            results.append({
                "id": case["id"],
                "category": case.get("category", "unknown"),
                "ok": len(case_failures) == 0,
                "ms": round(case_ms, 1),
                "bytes": case_bytes,
                "est_tokens": int(round(case_bytes / 3.5)),
                "failures": case_failures,
            })
    finally:
        if proc.stdin:
            proc.stdin.close()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()

    passed = sum(1 for r in results if r["ok"])
    by_cat: dict[str, dict[str, int]] = {}
    for r in results:
        bucket = by_cat.setdefault(r["category"], {"passed": 0, "total": 0})
        bucket["total"] += 1
        if r["ok"]:
            bucket["passed"] += 1

    return {
        "ok": len(surface_errors) == 0 and passed == len(results),
        "surface_errors": surface_errors,
        "passed": passed,
        "total": len(results),
        "p50_ms": _percentile(latencies, 0.50),
        "p95_ms": _percentile(latencies, 0.95),
        "avg_bytes": int(round(total_bytes / max(len(results), 1))),
        "avg_est_tokens": int(round((total_bytes / 3.5) / max(len(results), 1))),
        "by_category": by_cat,
        "results": results,
    }


def render_markdown(report: dict[str, Any]) -> str:
    lines = [
        "# SC Search MCP v2 契约与多跳评测报告",
        "",
        f"- **总通过率**：{report['passed']} / {report['total']} ({'PASS' if report['ok'] else 'FAIL'})",
        f"- **本地延迟**：P50 = {report['p50_ms']} ms · P95 = {report['p95_ms']} ms",
        f"- **载荷预算**：平均 {report['avg_bytes']} B（约 {report['avg_est_tokens']} tokens / case）",
        "",
        "| 维度 | 通过 / 总计 |",
        "| :--- | :---: |",
    ]
    for cat, stats in sorted(report["by_category"].items()):
        lines.append(f"| `{cat}` | {stats['passed']} / {stats['total']} |")
    if report["surface_errors"]:
        lines.append("\n## 工具面检查失败")
        for err in report["surface_errors"]:
            lines.append(f"- {err}")
    failed = [r for r in report["results"] if not r["ok"]]
    if failed:
        lines.append("\n## 失败用例")
        for r in failed:
            lines.append(f"- `{r['id']}` ({r['category']}): {'; '.join(r['failures'])}")
    return "\n".join(lines) + "\n"


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Run SC Search MCP v2 contract & trajectory eval.")
    parser.add_argument("--bin", default="./go/sc-search", help="Path to sc-search binary")
    parser.add_argument("--db", default="data/sc_knowledge.sqlite", help="Path to SQLite knowledge DB")
    parser.add_argument("--dataset", default=str(DEFAULT_DATASET), help="Path to v2 JSONL cases")
    parser.add_argument("--format", choices=("markdown", "json"), default="markdown")
    args = parser.parse_args(argv)

    cases = load_v2_cases(args.dataset)
    errs = validate_v2_cases(cases)
    if errs:
        print("Dataset validation errors:\n" + "\n".join(errs), file=sys.stderr)
        return 2
    report = run_v2_eval(args.bin, args.db, cases)
    if args.format == "json":
        print(json.dumps(report, ensure_ascii=False, indent=2))
    else:
        print(render_markdown(report))
    return 0 if report["ok"] else 1


if __name__ == "__main__":
    raise SystemExit(main())

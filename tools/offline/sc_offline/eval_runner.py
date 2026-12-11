"""Deterministic 120+ question benchmark harness.

Checks recall (must_contain / must_not_contain), single-turn convergence
(``next_calls == 0``), audit transparency, payload size and token cost, and
P50/P95/P99 local latency. The report is Markdown so CI can paste it into a PR.
"""

from __future__ import annotations

import json
import math
import os
import subprocess
import time
from pathlib import Path
from typing import Any, Iterable

BUCKET_MINIMUMS = {
    "standard_facts": 35,
    "colloquial_typo": 25,
    "items": 20,
    "topology": 15,
    "compare_trade": 15,
    "anti_hallucination": 10,
}

BUCKET_LABELS = {
    "standard_facts": "标准事实回归",
    "colloquial_typo": "口语/谐音错字",
    "items": "配件/FPS 装备",
    "topology": "空间拓扑子树",
    "compare_trade": "多船对比/跑商",
    "anti_hallucination": "抗幻觉/审计",
}


def load_cases(path: str | Path) -> list[dict[str, Any]]:
    cases: list[dict[str, Any]] = []
    with open(path, "r", encoding="utf-8") as handle:
        for line_no, line in enumerate(handle, 1):
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            try:
                case = json.loads(line)
            except json.JSONDecodeError as exc:
                raise ValueError(f"{path}:{line_no}: invalid JSON: {exc}") from exc
            if not isinstance(case, dict) or not str(case.get("question", "")).strip():
                raise ValueError(f"{path}:{line_no}: question is required")
            case.setdefault("id", f"q{len(cases) + 1:03d}")
            case.setdefault("bucket", "standard_facts")
            cases.append(case)
    return cases


def validate_cases(cases: list[dict[str, Any]]) -> list[str]:
    errors: list[str] = []
    seen: set[str] = set()
    counts: dict[str, int] = {}
    for case in cases:
        cid = str(case.get("id"))
        if cid in seen:
            errors.append(f"duplicate id: {cid}")
        seen.add(cid)
        bucket = str(case.get("bucket"))
        if bucket not in BUCKET_MINIMUMS:
            errors.append(f"{cid}: unknown bucket {bucket!r}")
        counts[bucket] = counts.get(bucket, 0) + 1
    if len(cases) < 120:
        errors.append(f"benchmark has {len(cases)} questions; need >= 120")
    for bucket, minimum in BUCKET_MINIMUMS.items():
        got = counts.get(bucket, 0)
        if got < minimum:
            errors.append(f"bucket {bucket} has {got}; need >= {minimum}")
    return errors


def bucket_counts(cases: list[dict[str, Any]]) -> dict[str, int]:
    out: dict[str, int] = {}
    for case in cases:
        out[case["bucket"]] = out.get(case["bucket"], 0) + 1
    return out


def _as_text(value: Any) -> str:
    if value is None:
        return ""
    if isinstance(value, str):
        return value
    return json.dumps(value, ensure_ascii=False, sort_keys=True)


def result_text(result: dict[str, Any]) -> str:
    """Visible answer surface used by must_contain/must_not_contain checks."""
    parts: list[str] = []
    parts.append(_as_text(result.get("answer_draft")))
    blocks = result.get("answer_blocks") or {}
    if isinstance(blocks, dict):
        parts.append(_as_text(blocks.get("headline")))
        for fact in blocks.get("facts") or []:
            if isinstance(fact, dict):
                parts.append(f"{_as_text(fact.get('label'))} {_as_text(fact.get('value'))}")
        parts.append(" ".join(_as_text(w) for w in blocks.get("warnings") or []))
    audit = result.get("audit") or {}
    if isinstance(audit, dict):
        for binding in audit.get("bound_entities") or []:
            if isinstance(binding, dict):
                parts.append(_as_text(binding.get("canonical_name")))
                parts.append(_as_text(binding.get("raw_term")))
    return "\n".join(part for part in parts if part)


def _contains(haystack: str, needle: str) -> bool:
    return needle.lower() in haystack.lower()


def check_case(case: dict[str, Any], result: dict[str, Any]) -> list[str]:
    """Return human-readable failures (empty = pass)."""
    failures: list[str] = []
    text = result_text(result)
    payload = json.dumps(result, ensure_ascii=False).encode("utf-8")

    expected_status = case.get("expected_status")
    if expected_status and result.get("status") != expected_status:
        failures.append(f"status={result.get('status')} want {expected_status}")
    expected_primary = case.get("expected_primary")
    if expected_primary and result.get("primary") != expected_primary:
        failures.append(f"primary={result.get('primary')} want {expected_primary}")
    for needle in case.get("must_contain") or []:
        if not _contains(text, str(needle)):
            failures.append(f"missing {needle!r}")
    for needle in case.get("must_not_contain") or []:
        if _contains(text, str(needle)):
            failures.append(f"forbidden {needle!r}")

    blocks = result.get("answer_blocks") or {}
    labels = {
        _as_text(f.get("label"))
        for f in (blocks.get("facts") if isinstance(blocks, dict) else []) or []
        if isinstance(f, dict)
    }
    for label in case.get("must_have_fact_labels") or []:
        if not any(_contains(item, str(label)) for item in labels):
            failures.append(f"missing fact label {label!r}")

    audit = result.get("audit") or {}
    if not isinstance(audit, dict):
        audit = {}
    gaps = " ".join(_as_text(g) for g in audit.get("claim_gaps") or [])
    for gap in case.get("must_have_claim_gaps") or []:
        if not _contains(gaps, str(gap)):
            failures.append(f"missing claim gap {gap!r}")
    relaxed = " ".join(
        _as_text(r)
        for r in ((audit.get("filter_audit") or {}).get("relaxed_or_dropped") or [])
    )
    for item in case.get("must_relax_filter") or []:
        if not _contains(relaxed, str(item)):
            failures.append(f"missing relaxed filter {item!r}")
    freshness = audit.get("freshness_gate") or {}
    if case.get("must_need_live_verify") and not freshness.get("needs_live_verify"):
        failures.append("needs_live_verify is not set")
    if case.get("must_have_verify_sources") and not audit.get("verify_sources"):
        failures.append("verify_sources is empty")

    bindings = audit.get("bound_entities") or []
    if case.get("must_bind_kind"):
        wanted = str(case["must_bind_kind"])
        if not any(str(b.get("kind")) == wanted for b in bindings if isinstance(b, dict)):
            failures.append(f"no bound entity of kind {wanted}")
    if case.get("must_match_source"):
        wanted = str(case["must_match_source"])
        if not any(str(b.get("match_source")) == wanted for b in bindings if isinstance(b, dict)):
            failures.append(f"no bound entity with match_source {wanted}")

    max_latency = case.get("max_latency_ms")
    if max_latency is not None and float(result.get("_elapsed_ms", 0)) > float(max_latency):
        failures.append(f"latency {result.get('_elapsed_ms')}ms > {max_latency}ms")
    max_payload = case.get("max_payload_bytes")
    if max_payload is not None and len(payload) > int(max_payload):
        failures.append(f"payload {len(payload)}B > {max_payload}B")
    return failures


def is_single_turn(result: dict[str, Any]) -> bool:
    if result.get("status") != "completed":
        return False
    audit = result.get("audit") or {}
    if not isinstance(audit, dict):
        return True
    return len(audit.get("next_calls") or []) == 0


def estimate_tokens(text: str) -> int:
    try:
        import tiktoken  # type: ignore

        enc = tiktoken.get_encoding("cl100k_base")
        return len(enc.encode(text))
    except Exception:
        # Stable approximation used when tiktoken is unavailable.
        return max(1, math.ceil(len(text) / 4))


def percentile(values: list[float], pct: float) -> float:
    if not values:
        return 0.0
    ordered = sorted(values)
    index = min(len(ordered) - 1, max(0, math.ceil(pct / 100 * len(ordered)) - 1))
    return ordered[index]


def summarize(entries: Iterable[dict[str, Any]]) -> dict[str, Any]:
    """Aggregate per-case results into bucket + overall metrics."""
    entries = list(entries)
    buckets: dict[str, dict[str, Any]] = {}
    latencies: list[float] = []
    payloads: list[int] = []
    tokens: list[int] = []
    single_turn = 0
    passed = 0
    for entry in entries:
        case = entry["case"]
        result = entry["result"]
        bucket = case["bucket"]
        info = buckets.setdefault(
            bucket,
            {"total": 0, "passed": 0, "single_turn": 0, "latencies": [], "failures": []},
        )
        info["total"] += 1
        failures = check_case(case, result)
        if failures:
            info["failures"].append({"id": case["id"], "question": case["question"], "reasons": failures})
        else:
            info["passed"] += 1
            passed += 1
        if is_single_turn(result):
            info["single_turn"] += 1
            single_turn += 1
        latency = float(entry.get("elapsed_ms", result.get("_elapsed_ms", 0)) or 0)
        info["latencies"].append(latency)
        latencies.append(latency)
        payload = len(json.dumps(result, ensure_ascii=False).encode("utf-8"))
        payloads.append(payload)
        tokens.append(estimate_tokens(result_text(result)))

    report_buckets: dict[str, Any] = {}
    for bucket, info in buckets.items():
        report_buckets[bucket] = {
            "label": BUCKET_LABELS.get(bucket, bucket),
            "total": info["total"],
            "passed": info["passed"],
            "accuracy": round(info["passed"] / info["total"], 4) if info["total"] else 0.0,
            "single_turn_rate": round(info["single_turn"] / info["total"], 4) if info["total"] else 0.0,
            "p50_ms": round(percentile(info["latencies"], 50), 3),
            "p95_ms": round(percentile(info["latencies"], 95), 3),
            "failures": info["failures"],
        }
    total = len(entries)
    return {
        "total": total,
        "passed": passed,
        "accuracy": round(passed / total, 4) if total else 0.0,
        "single_turn_rate": round(single_turn / total, 4) if total else 0.0,
        "payload_bytes_avg": round(sum(payloads) / len(payloads), 1) if payloads else 0.0,
        "payload_bytes_p95": round(percentile([float(p) for p in payloads], 95), 1),
        "tokens_avg": round(sum(tokens) / len(tokens), 1) if tokens else 0.0,
        "tokens_p95": round(percentile([float(t) for t in tokens], 95), 1),
        "latency_p50_ms": round(percentile(latencies, 50), 3),
        "latency_p95_ms": round(percentile(latencies, 95), 3),
        "latency_p99_ms": round(percentile(latencies, 99), 3),
        "buckets": report_buckets,
    }


def render_report(summary: dict[str, Any], *, title: str = "SC Search v0.2 Benchmark") -> str:
    lines = [
        f"# {title}",
        "",
        f"- 题目数：**{summary['total']}**",
        f"- 综合准确率：**{summary['accuracy'] * 100:.1f}%**（{summary['passed']}/{summary['total']}）",
        f"- 单轮收敛率：**{summary['single_turn_rate'] * 100:.1f}%**",
        f"- 平均载荷：**{summary['payload_bytes_avg']:.0f} B**（P95 {summary['payload_bytes_p95']:.0f} B）",
        f"- 平均 Token：**{summary['tokens_avg']:.0f}**（P95 {summary['tokens_p95']:.0f}）",
        f"- 延迟：P50 **{summary['latency_p50_ms']:.2f} ms** / P95 **{summary['latency_p95_ms']:.2f} ms** / P99 **{summary['latency_p99_ms']:.2f} ms**",
        "",
        "| 分桶 | 题数 | 通过 | 准确率 | 单轮收敛 | P95 延迟 |",
        "| :--- | ---: | ---: | ---: | ---: | ---: |",
    ]
    for bucket, info in summary["buckets"].items():
        lines.append(
            f"| {info['label']} | {info['total']} | {info['passed']} | "
            f"{info['accuracy'] * 100:.1f}% | {info['single_turn_rate'] * 100:.1f}% | {info['p95_ms']:.2f} ms |"
        )
    if summary.get("dry_run"):
        lines.extend(["", "演练模式：仅校验 120+ 题结构与分桶，未执行二进制。", ""])
        return "\n".join(lines)
    failures = [
        (bucket, item)
        for bucket, info in summary["buckets"].items()
        for item in info["failures"]
    ]
    if failures:
        lines.extend(["", "## 失败明细", ""])
        for bucket, item in failures:
            lines.append(f"- `{bucket}` / `{item['id']}` {item['question']}")
            for reason in item["reasons"]:
                lines.append(f"  - {reason}")
    else:
        lines.extend(["", "全部题目通过。✅"])
    lines.append("")
    return "\n".join(lines)


def _run_batch(binary: str, db: str, cases: list[dict[str, Any]], timeout: float) -> list[dict[str, Any]]:
    payload = "".join(
        json.dumps({"question": c["question"], "primary": c.get("expected_primary", "")}, ensure_ascii=False) + "\n"
        for c in cases
    )
    env = dict(os.environ)
    env["SC_SEARCH_DB"] = db
    proc = subprocess.run(
        [binary, "ask", "--jsonl", "--trace", "none"],
        input=payload,
        capture_output=True,
        text=True,
        timeout=timeout,
        env=env,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"ask --jsonl failed ({proc.returncode}): {proc.stderr.strip()[:500]}")
    results: list[dict[str, Any]] = []
    for line in proc.stdout.splitlines():
        line = line.strip()
        if line:
            results.append(json.loads(line))
    return results


def _run_single(binary: str, db: str, question: str, primary: str, timeout: float) -> dict[str, Any]:
    env = dict(os.environ)
    env["SC_SEARCH_DB"] = db
    cmd = [binary, "ask", "--json", "--trace", "none", question]
    if primary:
        cmd[3:3] = ["--primary", primary]
    proc = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout, env=env, check=False)
    if proc.returncode != 0:
        raise RuntimeError(f"ask failed ({proc.returncode}): {proc.stderr.strip()[:500]}")
    return json.loads(proc.stdout)


def run_binary(
    binary: str,
    db: str,
    cases: list[dict[str, Any]],
    *,
    timeout: float = 120.0,
) -> list[dict[str, Any]]:
    if not Path(binary).exists():
        raise FileNotFoundError(binary)
    batch_started = time.perf_counter()
    try:
        raw_results = _run_batch(binary, db, cases, timeout)
    except Exception:
        raw_results = []
    entries: list[dict[str, Any]] = []
    if len(raw_results) == len(cases):
        for case, result in zip(cases, raw_results):
            entries.append({"case": case, "result": result,
                            "elapsed_ms": result.get("elapsed_ms", 0)})
        return entries
    # Fall back to one process per question; keeps the harness usable even on
    # an older binary without the JSONL helper.
    for case in cases:
        started = time.perf_counter()
        result = _run_single(
            binary, db, case["question"], str(case.get("expected_primary", "")), timeout
        )
        elapsed = (time.perf_counter() - started) * 1000
        result.setdefault("_elapsed_ms", elapsed)
        entries.append({"case": case, "result": result, "elapsed_ms": result["_elapsed_ms"]})
    _ = batch_started
    return entries


def run_from_results(cases: list[dict[str, Any]], results_path: str | Path) -> list[dict[str, Any]]:
    """Build entries from a precomputed results JSONL (used by tests/CI)."""
    by_id: dict[str, Any] = {}
    ordered: list[Any] = []
    with open(results_path, "r", encoding="utf-8") as handle:
        for line in handle:
            line = line.strip()
            if not line:
                continue
            payload = json.loads(line)
            if "result" in payload and isinstance(payload["result"], dict):
                result = payload["result"]
                case_id = payload.get("id")
            else:
                result = payload
                case_id = payload.get("id")
            if case_id:
                by_id[str(case_id)] = result
            ordered.append(result)
    entries = []
    for index, case in enumerate(cases):
        result = by_id.get(str(case["id"]))
        if result is None and index < len(ordered):
            result = ordered[index]
        if result is None:
            result = {"status": "failed", "answer_draft": "", "audit": {}, "_elapsed_ms": 0}
        entries.append({
            "case": case,
            "result": result,
            "elapsed_ms": result.get("elapsed_ms", result.get("_elapsed_ms", 0)),
        })
    return entries


def dry_run_summary(cases: list[dict[str, Any]]) -> dict[str, Any]:
    return {
        "dry_run": True,
        "total": len(cases),
        "passed": 0,
        "accuracy": 0.0,
        "single_turn_rate": 0.0,
        "payload_bytes_avg": 0.0,
        "payload_bytes_p95": 0.0,
        "tokens_avg": 0.0,
        "tokens_p95": 0.0,
        "latency_p50_ms": 0.0,
        "latency_p95_ms": 0.0,
        "latency_p99_ms": 0.0,
        "buckets": {
            bucket: {
                "label": BUCKET_LABELS[bucket],
                "total": count,
                "passed": 0,
                "accuracy": 0.0,
                "single_turn_rate": 0.0,
                "p50_ms": 0.0,
                "p95_ms": 0.0,
                "failures": [],
            }
            for bucket, count in bucket_counts(cases).items()
        },
    }

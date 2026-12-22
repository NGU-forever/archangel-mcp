"""Unified offline factory entry point.

Examples:
    uv run sc-offline enhance-all --db ../../data/sc_knowledge.sqlite
    uv run sc-offline phonetics --db ../../data/sc_knowledge.sqlite
    uv run sc-offline vectors --db ../../data/sc_knowledge.sqlite --dim 128
    uv run sc-offline eval --bin ../../go/sc-search --db ../../data/sc_knowledge.sqlite
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

from . import db as dbmod
from . import (
    eval_runner,
    gate,
    items_sync,
    phonetics_builder,
    smoke,
    source_probe,
    topology_builder,
    vector_baker,
)


def _load_rows(path: str | None) -> list[dict]:
    if not path:
        return []
    return items_sync.load_jsonl(path)


def cmd_items(args: argparse.Namespace) -> dict:
    conn = dbmod.connect(args.db)
    try:
        dbmod.ensure_schema(conn)
        rows = _load_rows(args.input)
        if not rows and args.fetch:
            rows = items_sync.fetch_scw_items(limit=args.limit)
        result = items_sync.sync_items(conn, rows)
        result.update(items_sync.reclassify_equipment_commodities(conn))
        result.update(items_sync.bootstrap_from_entities(conn))
        return result
    finally:
        conn.close()


def cmd_topology(args: argparse.Namespace) -> dict:
    conn = dbmod.connect(args.db)
    try:
        dbmod.ensure_schema(conn)
        rows = _load_rows(args.input)
        result: dict[str, object] = {}
        if rows:
            result.update(topology_builder.build_from_terminals(conn, rows))
        result.update(topology_builder.rebuild_from_directory(conn))
        result["coverage"] = topology_builder.ancestry_coverage(conn)
        return result
    finally:
        conn.close()


def cmd_phonetics(args: argparse.Namespace) -> dict:
    conn = dbmod.connect(args.db)
    try:
        dbmod.ensure_schema(conn)
        result = phonetics_builder.build_alias_phonetics(conn)
        result["coverage"] = phonetics_builder.coverage(conn)
        return result
    finally:
        conn.close()


def cmd_vectors(args: argparse.Namespace) -> dict:
    conn = dbmod.connect(args.db)
    try:
        dbmod.ensure_schema(conn)
        encoder = None
        if args.model:
            encoder = vector_baker.OnnxTokenEncoder(args.model, dim=args.dim)
        return vector_baker.bake_vectors(conn, dim=args.dim, encoder=encoder)
    finally:
        conn.close()


def cmd_enhance_all(args: argparse.Namespace) -> dict:
    conn = dbmod.connect(args.db)
    try:
        dbmod.ensure_schema(conn)
        result: dict[str, object] = {}
        items = _load_rows(args.items)
        if items:
            result["items"] = items_sync.sync_items(conn, items)
        result["reclassify"] = items_sync.reclassify_equipment_commodities(conn)
        result["bootstrap_items"] = items_sync.bootstrap_from_entities(conn)
        topology = _load_rows(args.terminals)
        if topology:
            result["topology"] = topology_builder.build_from_terminals(conn, topology)
        result["topology_rebuild"] = topology_builder.rebuild_from_directory(conn)
        result["phonetics"] = phonetics_builder.build_alias_phonetics(conn)
        result["vectors"] = vector_baker.bake_vectors(conn, dim=args.dim)
        result["coverage"] = {
            "topology": topology_builder.ancestry_coverage(conn),
            "phonetics": phonetics_builder.coverage(conn),
            "items": _item_count(conn),
        }
        return result
    finally:
        conn.close()


def _item_count(conn) -> int:
    if not dbmod.table_exists(conn, "item_profiles"):
        return 0
    return int(conn.execute("SELECT COUNT(*) AS n FROM item_profiles").fetchone()["n"])


def cmd_eval(args: argparse.Namespace) -> dict:
    cases = eval_runner.load_cases(args.benchmark)
    errors = eval_runner.validate_cases(cases)
    if errors and not args.allow_invalid:
        return {"ok": False, "errors": errors}
    if args.dry_run:
        summary = eval_runner.dry_run_summary(cases)
    elif args.results:
        entries = eval_runner.run_from_results(cases, args.results)
        summary = eval_runner.summarize(entries)
    else:
        if not args.bin or not args.db:
            return {"ok": False, "errors": ["--bin and --db are required to run the benchmark"]}
        entries = eval_runner.run_binary(args.bin, args.db, cases, timeout=args.timeout)
        summary = eval_runner.summarize(entries)
    report = eval_runner.render_report(summary)
    if args.out:
        Path(args.out).write_text(report, encoding="utf-8")
    summary["ok"] = not errors and (args.dry_run or summary["accuracy"] >= args.min_accuracy)
    summary["errors"] = errors
    summary["report"] = report
    return summary


def cmd_status(args: argparse.Namespace) -> dict:
    conn = dbmod.connect(args.db)
    try:
        out: dict[str, object] = {"db": str(args.db)}
        out["entities"] = dbmod.entity_count(conn)
        for table in ("item_profiles", "location_directory", "alias_phonetics",
                      "vocab_embeddings", "entity_embeddings"):
            if dbmod.table_exists(conn, table):
                out[table] = int(
                    conn.execute(f"SELECT COUNT(*) AS n FROM {table}").fetchone()["n"]
                )
            else:
                out[table] = None
        out["topology_coverage"] = topology_builder.ancestry_coverage(conn)
        return out
    finally:
        conn.close()


def cmd_gate(args: argparse.Namespace) -> dict:
    report = gate.run_gate(
        args.db,
        prev_path=args.prev,
        mechanics_dir=args.mechanics_dir,
        allow_drop=args.allow_drop,
        transition_mode=args.transition_mode,
    )
    if args.summary_out:
        out_path = Path(args.summary_out)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(gate.render_markdown(report), encoding="utf-8")
    return report


def cmd_probe(args: argparse.Namespace) -> dict:
    return source_probe.run_probe(
        prev_path=args.prev,
        out_path=args.out,
        summary_out=args.summary_out,
        force_reason=args.force_reason,
        max_age_hours=args.max_age_days * 24.0,
    )


def cmd_reconcile_probe(args: argparse.Namespace) -> dict:
    return source_probe.reconcile_probe_state(
        args.db,
        args.state,
        prev_path=args.prev,
        summary_out=args.summary_out,
    )


def cmd_smoke(args: argparse.Namespace) -> dict:
    return smoke.run_smoke(args.bin, args.db, timeout=args.timeout)


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(prog="sc-offline", description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)

    p_items = sub.add_parser("items", help="sync raw items into item_profiles")
    p_items.add_argument("--db", required=True)
    p_items.add_argument("--input", help="JSONL of raw items")
    p_items.add_argument("--fetch", action="store_true", help="fetch SCW v2 items via httpx")
    p_items.add_argument("--limit", type=int, default=0)
    p_items.set_defaults(func=cmd_items)

    p_topo = sub.add_parser("topology", help="build ancestry_path/depth tree")
    p_topo.add_argument("--db", required=True)
    p_topo.add_argument("--input", help="JSONL of UEX terminal rows")
    p_topo.set_defaults(func=cmd_topology)

    p_ph = sub.add_parser("phonetics", help="bake alias_phonetics")
    p_ph.add_argument("--db", required=True)
    p_ph.set_defaults(func=cmd_phonetics)

    p_vec = sub.add_parser("vectors", help="bake int8 vector tables")
    p_vec.add_argument("--db", required=True)
    p_vec.add_argument("--dim", type=int, default=vector_baker.DEFAULT_DIM)
    p_vec.add_argument("--model", help="optional ONNX model path")
    p_vec.set_defaults(func=cmd_vectors)

    p_all = sub.add_parser("enhance-all", help="run items + topology + phonetics + vectors")
    p_all.add_argument("--db", required=True)
    p_all.add_argument("--items", help="JSONL of raw items")
    p_all.add_argument("--terminals", help="JSONL of UEX terminal rows")
    p_all.add_argument("--dim", type=int, default=vector_baker.DEFAULT_DIM)
    p_all.set_defaults(func=cmd_enhance_all)

    p_eval = sub.add_parser("eval", help="run the 120+ question benchmark")
    p_eval.add_argument("--benchmark", default="../../eval/v02_benchmark.jsonl")
    p_eval.add_argument("--bin", default="../../go/sc-search")
    p_eval.add_argument("--db", default="../../data/sc_knowledge.sqlite")
    p_eval.add_argument("--out", help="write the Markdown report here")
    p_eval.add_argument("--results", help="precomputed results JSONL")
    p_eval.add_argument("--dry-run", action="store_true")
    p_eval.add_argument("--timeout", type=float, default=120.0)
    p_eval.add_argument("--min-accuracy", type=float, default=0.90)
    p_eval.add_argument("--allow-invalid", action="store_true")
    p_eval.set_defaults(func=cmd_eval)

    p_status = sub.add_parser("status", help="show offline table coverage")
    p_status.add_argument("--db", required=True)
    p_status.set_defaults(func=cmd_status)

    p_gate = sub.add_parser("gate", help="run data contract, snapshot diff, and drop breaker")
    p_gate.add_argument("--db", required=True)
    p_gate.add_argument("--prev", help="previous snapshot SQLite for diff and drop checks")
    p_gate.add_argument("--mechanics-dir", default="data/mechanics")
    p_gate.add_argument("--allow-drop", action="store_true")
    p_gate.add_argument(
        "--transition-mode",
        action="store_true",
        help="soften minor ZH coverage dips (still blocking <60%%) during major patch rollouts",
    )
    p_gate.add_argument("--summary-out", help="write Markdown gate report here")
    p_gate.set_defaults(func=cmd_gate)

    p_probe = sub.add_parser("probe", help="lightweight upstream version probe for staggered rollouts")
    p_probe.add_argument("--prev", help="previous sources_state.json for change detection")
    p_probe.add_argument("--out", help="write updated sources_state.json here")
    p_probe.add_argument("--summary-out", help="write Markdown source alignment summary here")
    p_probe.add_argument("--force-reason", default="", help="optional reason to force sync (e.g. weekly refresh)")
    p_probe.add_argument(
        "--max-age-days",
        type=float,
        default=0.0,
        help="trigger periodic refresh when previous sync is at least N days old (immune to cron jitter)",
    )
    p_probe.set_defaults(func=cmd_probe)

    p_rec = sub.add_parser(
        "reconcile-probe",
        help="revert failed/skipped sources in sources_state.json against actual DB ingest_runs",
    )
    p_rec.add_argument("--db", required=True, help="built SQLite DB path")
    p_rec.add_argument("--state", required=True, help="probed sources_state.json to update in place")
    p_rec.add_argument("--prev", help="previous sources_state.json baseline for fallback")
    p_rec.add_argument("--summary-out", help="optional Markdown summary output to refresh")
    p_rec.set_defaults(func=cmd_reconcile_probe)

    p_smoke = sub.add_parser("smoke", help="run canary MCP stdio queries against a SQLite DB")
    p_smoke.add_argument("--bin", default="go/sc-search")
    p_smoke.add_argument("--db", required=True)
    p_smoke.add_argument("--timeout", type=float, default=15.0)
    p_smoke.set_defaults(func=cmd_smoke)
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    result = args.func(args)
    print(json.dumps(result, ensure_ascii=False, indent=2, default=str))
    ok = result.get("ok", True)
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())

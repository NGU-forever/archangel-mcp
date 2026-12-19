"""Database quality gate: data contracts, snapshot diff, drop breaker, and
mechanics-card staleness check. Zero third-party dependencies.
"""

from __future__ import annotations

import hashlib
import json
import re
import sqlite3
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

STABLE_KINDS = ("ship", "item", "location")
VOLATILE_KINDS = ("mission", "blueprint")

SEMVER_RE = re.compile(r"^(\d+)\.(\d+)(?:\.(\d+))?")
FM_VERSION_RE = re.compile(r"(?m)^version:\s*([^\s#]+)")


def _parse_major(version: str) -> int | None:
    m = SEMVER_RE.match((version or "").strip())
    return int(m.group(1)) if m else None


def _connect_ro(path: str | Path) -> sqlite3.Connection:
    conn = sqlite3.connect(f"file:{Path(path).resolve()}?mode=ro", uri=True)
    conn.row_factory = sqlite3.Row
    return conn


def _table_exists(conn: sqlite3.Connection, name: str) -> bool:
    row = conn.execute(
        "SELECT 1 FROM sqlite_master WHERE type='table' AND name=?", (name,)
    ).fetchone()
    return row is not None


def _scalar(conn: sqlite3.Connection, sql: str, default: Any = 0) -> Any:
    try:
        row = conn.execute(sql).fetchone()
        return row[0] if row is not None and row[0] is not None else default
    except sqlite3.Error:
        return default


def inspect_snapshot(db_path: str | Path) -> dict[str, Any]:
    conn = _connect_ro(db_path)
    try:
        qc = [r[0] for r in conn.execute("PRAGMA quick_check").fetchall()]
        fk_errors = len(conn.execute("PRAGMA foreign_key_check").fetchall())
        user_version = int(_scalar(conn, "PRAGMA user_version", 0))

        active_ver = ""
        if _table_exists(conn, "db_meta"):
            active_ver = str(
                _scalar(conn, "SELECT value FROM db_meta WHERE key='active_game_version'", "")
            ).strip()
        if not active_ver and _table_exists(conn, "ingest_runs"):
            active_ver = str(
                _scalar(
                    conn,
                    "SELECT game_version FROM ingest_runs WHERE status='ok' AND source='scmdb' ORDER BY id DESC LIMIT 1",
                    "",
                )
            ).strip()

        kind_counts: dict[str, int] = {}
        zh_counts: dict[str, int] = {}
        for r in conn.execute(
            "SELECT kind, COUNT(*) AS n, SUM(CASE WHEN display_zh IS NOT NULL AND display_zh != '' THEN 1 ELSE 0 END) AS zh "
            "FROM entities GROUP BY kind"
        ):
            kind_counts[str(r["kind"])] = int(r["n"])
            zh_counts[str(r["kind"])] = int(r["zh"] or 0)

        entities_total = sum(kind_counts.values())
        zh_total = sum(zh_counts.values())

        facts_total = int(_scalar(conn, "SELECT COUNT(*) FROM facts", 0))
        relations_total = int(_scalar(conn, "SELECT COUNT(*) FROM relations", 0))
        documents_total = int(_scalar(conn, "SELECT COUNT(*) FROM documents", 0))
        prices_total = int(_scalar(conn, "SELECT COUNT(*) FROM prices", 0))
        prices_with_ts = int(
            _scalar(
                conn,
                "SELECT COUNT(*) FROM prices WHERE reported_at IS NOT NULL AND reported_at != ''",
                0,
            )
        )
        prices_max_ts = str(_scalar(conn, "SELECT MAX(reported_at) FROM prices", "")).strip()

        ship_total = int(_scalar(conn, "SELECT COUNT(*) FROM ship_profiles", 0))
        ship_cargo = int(
            _scalar(conn, "SELECT COUNT(*) FROM ship_profiles WHERE cargo_scu IS NOT NULL", 0)
        )
        mission_total = int(_scalar(conn, "SELECT COUNT(*) FROM mission_profiles", 0))
        mission_reward = int(
            _scalar(conn, "SELECT COUNT(*) FROM mission_profiles WHERE reward_uec IS NOT NULL", 0)
        )
        item_total = int(_scalar(conn, "SELECT COUNT(*) FROM item_profiles", 0))
        item_typed = int(
            _scalar(
                conn,
                "SELECT COUNT(*) FROM item_profiles WHERE item_type IS NOT NULL AND item_type != ''",
                0,
            )
        )
        loc_total = int(_scalar(conn, "SELECT COUNT(*) FROM location_directory", 0))
        loc_ancestry = int(
            _scalar(
                conn,
                "SELECT COUNT(*) FROM location_directory WHERE ancestry_path IS NOT NULL AND ancestry_path != ''",
                0,
            )
        )

        fp_payload = json.dumps(
            {
                "active_game_version": active_ver,
                "user_version": user_version,
                "kinds": sorted(kind_counts.items()),
                "zh": sorted(zh_counts.items()),
                "facts": facts_total,
                "relations": relations_total,
                "documents": documents_total,
                "prices": prices_total,
                "prices_max_ts": prices_max_ts,
                "loc_ancestry": loc_ancestry,
            },
            sort_keys=True,
        )
        fingerprint = hashlib.sha256(fp_payload.encode("utf-8")).hexdigest()[:16]

        return {
            "path": str(db_path),
            "quick_check": qc,
            "fk_errors": fk_errors,
            "user_version": user_version,
            "active_game_version": active_ver,
            "entities_total": entities_total,
            "zh_total": zh_total,
            "zh_ratio": (zh_total / entities_total) if entities_total else 0.0,
            "kind_counts": kind_counts,
            "zh_counts": zh_counts,
            "facts_total": facts_total,
            "relations_total": relations_total,
            "documents_total": documents_total,
            "prices_total": prices_total,
            "prices_with_ts": prices_with_ts,
            "prices_max_ts": prices_max_ts,
            "ship_total": ship_total,
            "ship_cargo": ship_cargo,
            "mission_total": mission_total,
            "mission_reward": mission_reward,
            "item_total": item_total,
            "item_typed": item_typed,
            "loc_total": loc_total,
            "loc_ancestry": loc_ancestry,
            "content_fingerprint": fingerprint,
        }
    finally:
        conn.close()


def _ratio(num: int, den: int) -> float:
    return (num / den) if den > 0 else 1.0


def check_contracts(
    stats: dict[str, Any],
    *,
    now: datetime | None = None,
    require_ancestry: bool = True,
    transition_mode: bool = False,
) -> tuple[list[str], list[str]]:
    errors: list[str] = []
    warnings: list[str] = []
    now = now or datetime.now(timezone.utc)

    if stats["quick_check"] != ["ok"]:
        errors.append(f"PRAGMA quick_check failed: {stats['quick_check']}")
    if stats["fk_errors"] != 0:
        errors.append(f"foreign_key_check found {stats['fk_errors']} violations")
    if stats["entities_total"] < 1000:
        errors.append(f"entities_total={stats['entities_total']} < 1000")

    if stats["prices_total"] < 1000:
        errors.append(f"prices_total={stats['prices_total']} < 1000")
    else:
        ts_cov = _ratio(stats["prices_with_ts"], stats["prices_total"])
        if ts_cov < 0.99:
            errors.append(f"prices.reported_at coverage {ts_cov:.1%} < 99%")
        max_ts = stats["prices_max_ts"]
        if max_ts:
            try:
                dt = datetime.fromisoformat(max_ts.replace("Z", "+00:00"))
                age_days = (now - dt).total_seconds() / 86400.0
                if age_days > 14:
                    errors.append(f"latest prices.reported_at is {age_days:.1f}d old ({max_ts})")
            except ValueError:
                warnings.append(f"unparseable prices.reported_at max={max_ts!r}")

    if stats["ship_total"] > 0:
        cov = _ratio(stats["ship_cargo"], stats["ship_total"])
        if cov < 0.45:
            errors.append(f"ship_profiles.cargo_scu coverage {cov:.1%} < 45%")
    if stats["mission_total"] > 0:
        cov = _ratio(stats["mission_reward"], stats["mission_total"])
        if cov < 0.55:
            errors.append(f"mission_profiles.reward_uec coverage {cov:.1%} < 55%")
    if stats["item_total"] > 0 and stats["item_typed"] < stats["item_total"]:
        errors.append(f"item_profiles.item_type missing on {stats['item_total'] - stats['item_typed']} rows")

    for kind, min_cov in (("ship", 0.85), ("item", 0.85), ("blueprint", 0.80)):
        tot = stats["kind_counts"].get(kind, 0)
        zh = stats["zh_counts"].get(kind, 0)
        if tot >= 50:
            cov = _ratio(zh, tot)
            if cov < min_cov:
                msg = f"{kind} display_zh coverage {cov:.1%} ({zh}/{tot}) < {min_cov:.0%}"
                if transition_mode and cov >= 0.60:
                    warnings.append(f"[transition] {msg}")
                else:
                    errors.append(msg)

    if require_ancestry and stats["loc_total"] > 0:
        cov = _ratio(stats["loc_ancestry"], stats["loc_total"])
        if cov < 0.99:
            warnings.append(f"location_directory.ancestry_path coverage {cov:.1%} < 99%")

    return errors, warnings


def diff_snapshots(
    prev_path: str | Path,
    curr_path: str | Path,
    prev_stats: dict[str, Any],
    curr_stats: dict[str, Any],
    *,
    allow_drop: bool = False,
    transition_mode: bool = False,
) -> tuple[dict[str, Any], list[str], list[str]]:
    errors: list[str] = []
    warnings: list[str] = []
    record = warnings.append if allow_drop else errors.append

    all_kinds = sorted(set(prev_stats["kind_counts"]) | set(curr_stats["kind_counts"]))
    kind_deltas: list[dict[str, Any]] = []
    for k in all_kinds:
        old_n = prev_stats["kind_counts"].get(k, 0)
        new_n = curr_stats["kind_counts"].get(k, 0)
        delta = new_n - old_n
        pct = (delta / old_n) if old_n > 0 else 0.0
        kind_deltas.append({"kind": k, "prev": old_n, "curr": new_n, "delta": delta, "pct": pct})
        if old_n >= 20 and delta < 0:
            drop = -pct
            if k in STABLE_KINDS and drop > 0.10:
                record(f"stable kind '{k}' dropped {drop:.1%} ({old_n} -> {new_n})")
            elif k in VOLATILE_KINDS and drop > 0.30:
                record(f"kind '{k}' dropped {drop:.1%} ({old_n} -> {new_n})")

    old_p, new_p = prev_stats["prices_total"], curr_stats["prices_total"]
    if old_p >= 1000 and new_p < old_p:
        drop = (old_p - new_p) / old_p
        if drop > 0.30:
            record(f"prices dropped {drop:.1%} ({old_p} -> {new_p})")

    zh_drop = prev_stats["zh_ratio"] - curr_stats["zh_ratio"]
    if prev_stats["entities_total"] >= 100 and zh_drop > 0.10:
        msg = f"display_zh ratio dropped {zh_drop:.1%} ({prev_stats['zh_ratio']:.1%} -> {curr_stats['zh_ratio']:.1%})"
        if transition_mode and curr_stats["zh_ratio"] >= 0.60:
            warnings.append(f"[transition] {msg}")
        else:
            record(msg)

    # Sample added/removed entities and >=50% price swings using canonical keys.
    added: list[str] = []
    removed: list[str] = []
    price_swings: list[dict[str, Any]] = []
    prev_conn = _connect_ro(prev_path)
    curr_conn = _connect_ro(curr_path)
    try:
        prev_keys = {
            (str(r["kind"]), str(r["canonical_key"])): str(r["canonical_name"])
            for r in prev_conn.execute("SELECT kind, canonical_key, canonical_name FROM entities WHERE canonical_key != ''")
        }
        curr_keys = {
            (str(r["kind"]), str(r["canonical_key"])): str(r["canonical_name"])
            for r in curr_conn.execute("SELECT kind, canonical_key, canonical_name FROM entities WHERE canonical_key != ''")
        }
        for key in sorted(set(curr_keys) - set(prev_keys))[:20]:
            added.append(f"{key[0]}: {curr_keys[key]}")
        for key in sorted(set(prev_keys) - set(curr_keys))[:20]:
            removed.append(f"{key[0]}: {prev_keys[key]}")

        def load_prices(conn: sqlite3.Connection) -> dict[tuple[str, str, str], float]:
            out: dict[tuple[str, str, str], float] = {}
            for r in conn.execute(
                "SELECT c.canonical_name AS cn, t.canonical_name AS tn, p.side, p.price "
                "FROM prices p "
                "JOIN entities c ON c.id = p.commodity_entity_id "
                "JOIN entities t ON t.id = p.terminal_entity_id "
                "WHERE p.price > 0"
            ):
                out[(str(r["cn"]), str(r["tn"]), str(r["side"]))] = float(r["price"])
            return out

        p_old = load_prices(prev_conn)
        p_new = load_prices(curr_conn)
        swings = []
        for slot, old_v in p_old.items():
            new_v = p_new.get(slot)
            if new_v is None or old_v <= 0:
                continue
            pct = (new_v - old_v) / old_v
            if abs(pct) >= 0.50:
                swings.append((abs(pct), slot, old_v, new_v, pct))
        swings.sort(reverse=True)
        for _, (cn, tn, side), old_v, new_v, pct in swings[:15]:
            price_swings.append(
                {"commodity": cn, "terminal": tn, "side": side, "prev": old_v, "curr": new_v, "pct": pct}
            )
    finally:
        prev_conn.close()
        curr_conn.close()

    diff = {
        "prev_version": prev_stats["active_game_version"],
        "curr_version": curr_stats["active_game_version"],
        "unchanged": prev_stats["content_fingerprint"] == curr_stats["content_fingerprint"],
        "kind_deltas": kind_deltas,
        "added_count": len(set(curr_keys) - set(prev_keys)),
        "removed_count": len(set(prev_keys) - set(curr_keys)),
        "added_sample": added,
        "removed_sample": removed,
        "price_swings": price_swings,
    }
    return diff, errors, warnings


def check_mechanics_cards(mechanics_dir: str | Path | None, active_version: str) -> list[str]:
    if not mechanics_dir:
        return []
    root = Path(mechanics_dir)
    if not root.is_dir():
        return []
    active_maj = _parse_major(active_version)
    if active_maj is None:
        return []
    stale: list[str] = []
    for md in sorted(root.glob("*.md")):
        text = md.read_text(encoding="utf-8", errors="ignore")[:1000]
        m = FM_VERSION_RE.search(text)
        if not m:
            continue
        card_ver = m.group(1).strip()
        card_maj = _parse_major(card_ver)
        if card_maj is not None and card_maj < active_maj:
            stale.append(f"{md.name} (version {card_ver} < active {active_version})")
    return stale


def render_markdown(report: dict[str, Any]) -> str:
    s = report["stats"]
    status = "PASS" if report["ok"] else "FAIL"
    lines = [
        f"## Knowledge DB Gate: {status}",
        "",
        f"- **Game Version**: `{s['active_game_version'] or 'unknown'}` | **Schema**: `user_version={s['user_version']}` | **Fingerprint**: `{s['content_fingerprint']}`",
        f"- **Entities**: {s['entities_total']} (ZH: {s['zh_total']}, {s['zh_ratio']:.1%}) | **Prices**: {s['prices_total']} (latest: `{s['prices_max_ts'] or 'n/a'}`)",
        f"- **Facts**: {s['facts_total']} | **Relations**: {s['relations_total']} | **Documents**: {s['documents_total']}",
        f"- **Topology**: {s['loc_ancestry']}/{s['loc_total']}",
    ]
    if report["errors"]:
        lines += ["", "### Errors (Blocking)"] + [f"- {e}" for e in report["errors"]]
    if report["warnings"]:
        lines += ["", "### Warnings"] + [f"- {w}" for w in report["warnings"]]
    if report["stale_mechanics_cards"]:
        lines += ["", "### Stale Mechanics Cards (Review Recommended)"] + [
            f"- {c}" for c in report["stale_mechanics_cards"]
        ]
    diff = report.get("diff")
    if diff:
        lines += [
            "",
            f"### Snapshot Diff (`{diff['prev_version']}` -> `{diff['curr_version']}`, unchanged=`{diff['unchanged']}`)",
            "",
            "| Kind | Prev | Curr | Delta |",
            "| :--- | ---: | ---: | ---: |",
        ]
        for row in diff["kind_deltas"]:
            lines.append(f"| `{row['kind']}` | {row['prev']} | {row['curr']} | {row['delta']:+d} ({row['pct']:+.1%}) |")
        if diff["added_sample"]:
            lines += ["", f"**Added ({diff['added_count']} total, sample)**: " + ", ".join(diff["added_sample"][:10])]
        if diff["removed_sample"]:
            lines += ["", f"**Removed ({diff['removed_count']} total, sample)**: " + ", ".join(diff["removed_sample"][:10])]
        if diff["price_swings"]:
            lines += ["", "**Large Price Swings (>= 50%)**:"]
            for sw in diff["price_swings"][:10]:
                lines.append(
                    f"- {sw['commodity']} @ {sw['terminal']} ({sw['side']}): {sw['prev']:g} -> {sw['curr']:g} ({sw['pct']:+.0%})"
                )
    return "\n".join(lines) + "\n"


def run_gate(
    db_path: str | Path,
    *,
    prev_path: str | Path | None = None,
    mechanics_dir: str | Path | None = None,
    allow_drop: bool = False,
    transition_mode: bool = False,
    now: datetime | None = None,
) -> dict[str, Any]:
    stats = inspect_snapshot(db_path)
    prev_stats = None
    if prev_path and Path(prev_path).is_file():
        prev_stats = inspect_snapshot(prev_path)
        prev_maj = _parse_major(prev_stats.get("active_game_version", ""))
        curr_maj = _parse_major(stats.get("active_game_version", ""))
        if prev_maj is not None and curr_maj is not None and curr_maj > prev_maj:
            transition_mode = True
    errors, warnings = check_contracts(stats, now=now, transition_mode=transition_mode)
    diff = None
    unchanged = False
    if prev_path and prev_stats is not None:
        diff, d_err, d_warn = diff_snapshots(
            prev_path,
            db_path,
            prev_stats,
            stats,
            allow_drop=allow_drop,
            transition_mode=transition_mode,
        )
        errors.extend(d_err)
        warnings.extend(d_warn)
        unchanged = bool(diff["unchanged"])
    stale_cards = check_mechanics_cards(mechanics_dir, stats["active_game_version"])
    return {
        "ok": len(errors) == 0,
        "unchanged": unchanged,
        "errors": errors,
        "warnings": warnings,
        "stale_mechanics_cards": stale_cards,
        "stats": stats,
        "diff": diff,
    }

"""Bake the ``alias_phonetics`` index (contract B, table 1).

Every Chinese entity name/alias of at least two Han characters gets a full
pinyin and an abbreviation, with heteronym expansion for characters such as
重/行/弹. Go uses this table for romanized typo matching and also compares Han
runes directly for same-length one-edit typos.
"""

from __future__ import annotations

import sqlite3
from typing import Iterable

from . import db
from .pinyin import PinyinEngine, han_count


def alias_sources(conn: sqlite3.Connection) -> list[tuple[int, str, str]]:
    """(entity_id, kind, alias_text) from entities, aliases and item_profiles."""
    rows: list[tuple[int, str, str]] = []
    seen: set[tuple[int, str]] = set()

    def add(entity_id: int, kind: str, text: str | None) -> None:
        text = (text or "").strip()
        if not text or han_count(text) < 2:
            return
        key = (entity_id, text)
        if key in seen:
            return
        seen.add(key)
        rows.append((entity_id, kind, text))

    for row in conn.execute(
        "SELECT id, kind, canonical_name, display_zh FROM entities"
    ):
        add(int(row["id"]), row["kind"], row["canonical_name"])
        add(int(row["id"]), row["kind"], row["display_zh"])
    for row in conn.execute(
        """
        SELECT a.entity_id, e.kind, a.alias
        FROM aliases a JOIN entities e ON e.id = a.entity_id
        """
    ):
        add(int(row["entity_id"]), row["kind"], row["alias"])
    if db.table_exists(conn, "item_profiles"):
        for row in conn.execute(
            "SELECT entity_id, canonical_name, zh_name FROM item_profiles"
        ):
            add(int(row["entity_id"]), "item", row["canonical_name"])
            add(int(row["entity_id"]), "item", row["zh_name"])
    return rows


def build_alias_phonetics(
    conn: sqlite3.Connection,
    engine: PinyinEngine | None = None,
) -> dict[str, int]:
    """Rebuild all phonetic rows in one transaction (idempotent)."""
    db.ensure_schema(conn)
    engine = engine or PinyinEngine()
    conn.execute("DELETE FROM alias_phonetics")
    written = 0
    for entity_id, kind, text in alias_sources(conn):
        pairs = engine.expand(text)
        if not pairs:
            continue
        # Keep the canonical reading first plus every heteronym variant, capped.
        for full, abbr in pairs[:8]:
            if not full or not abbr:
                continue
            try:
                conn.execute(
                    """
                    INSERT OR IGNORE INTO alias_phonetics
                      (entity_id, kind, alias_text, pinyin_full, pinyin_abbr)
                    VALUES (?, ?, ?, ?, ?)
                    """,
                    (entity_id, kind, text, full, abbr),
                )
                written += 1
            except sqlite3.IntegrityError:
                continue
    conn.commit()
    return {"written": written, "aliases": len(alias_sources(conn)), "backend": engine.backend}


def lookup_pinyin(conn: sqlite3.Connection, text: str, engine: PinyinEngine | None = None) -> list[str]:
    engine = engine or PinyinEngine()
    return [full for full, _ in engine.expand(text)]


def coverage(conn: sqlite3.Connection) -> dict[str, float]:
    total_chinese = len(alias_sources(conn))
    if not total_chinese:
        return {"phonetics": 0.0}
    indexed = conn.execute(
        "SELECT COUNT(DISTINCT entity_id || '|' || alias_text) AS n FROM alias_phonetics"
    ).fetchone()["n"]
    return {"phonetics": round(indexed / total_chinese, 4)}


def iter_phonetics(conn: sqlite3.Connection) -> Iterable[sqlite3.Row]:
    return conn.execute(
        "SELECT entity_id, kind, alias_text, pinyin_full, pinyin_abbr FROM alias_phonetics"
    )

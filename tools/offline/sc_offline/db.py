"""SQLite helpers shared by the offline builders.

The Go ingest layer owns the canonical schema (``go/internal/ingest/schema.sql``).
These statements mirror the subset that Python writes, so tests and standalone
databases work without a Go toolchain while real runs remain idempotent on top
of the full schema.
"""

from __future__ import annotations

import re
import sqlite3
from datetime import datetime, timezone
from pathlib import Path

SCHEMA_SQL = """
CREATE TABLE IF NOT EXISTS entities (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  kind TEXT NOT NULL,
  canonical_key TEXT NOT NULL DEFAULT '',
  canonical_name TEXT NOT NULL,
  display_zh TEXT,
  slug TEXT,
  uuid TEXT,
  primary_source TEXT NOT NULL DEFAULT '',
  game_version TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_entities_canonical_key ON entities(kind, canonical_key);

CREATE TABLE IF NOT EXISTS aliases (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  entity_id INTEGER NOT NULL REFERENCES entities(id),
  alias TEXT NOT NULL,
  lang TEXT NOT NULL,
  source TEXT NOT NULL,
  is_ambiguous INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_aliases_unique
  ON aliases(entity_id, alias, lang, source);

CREATE TABLE IF NOT EXISTS facts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  entity_id INTEGER NOT NULL REFERENCES entities(id),
  key TEXT NOT NULL,
  value_text TEXT,
  value_num REAL,
  unit TEXT,
  source TEXT NOT NULL,
  game_version TEXT NOT NULL,
  ingest_run_id INTEGER
);

CREATE TABLE IF NOT EXISTS entity_sources (
  entity_id INTEGER NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
  source TEXT NOT NULL,
  source_uid TEXT NOT NULL,
  raw_name TEXT NOT NULL,
  game_version TEXT NOT NULL,
  match_rule TEXT NOT NULL,
  PRIMARY KEY (entity_id, source, source_uid)
);

CREATE TABLE IF NOT EXISTS prices (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  commodity_entity_id INTEGER NOT NULL REFERENCES entities(id),
  terminal_entity_id INTEGER NOT NULL REFERENCES entities(id),
  side TEXT NOT NULL,
  price REAL NOT NULL,
  scu_available REAL,
  reported_at TEXT,
  source TEXT NOT NULL,
  game_version TEXT NOT NULL,
  ingest_run_id INTEGER
);

CREATE TABLE IF NOT EXISTS item_profiles (
  entity_id        INTEGER PRIMARY KEY REFERENCES entities(id) ON DELETE CASCADE,
  canonical_name   TEXT NOT NULL,
  zh_name          TEXT,
  item_type        TEXT NOT NULL,
  sub_type         TEXT,
  manufacturer     TEXT,
  size             INTEGER,
  grade            TEXT,
  class            TEXT,
  key_stats_json   TEXT,
  min_buy_price    REAL,
  min_buy_terminal TEXT,
  buy_shop_count   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_item_profiles_filter
  ON item_profiles(item_type, size, class, grade);

CREATE TABLE IF NOT EXISTS location_directory (
  entity_id INTEGER PRIMARY KEY REFERENCES entities(id) ON DELETE CASCADE,
  entity_kind TEXT NOT NULL,
  canonical_name TEXT NOT NULL,
  zh_name TEXT,
  location_type TEXT,
  system TEXT,
  planet TEXT,
  moon TEXT,
  parent_location_id INTEGER,
  has_trade_prices INTEGER NOT NULL DEFAULT 0,
  mission_count INTEGER NOT NULL DEFAULT 0,
  ancestry_path TEXT,
  depth INTEGER
);
CREATE INDEX IF NOT EXISTS idx_location_dir_ancestry
  ON location_directory(ancestry_path, entity_kind);

CREATE TABLE IF NOT EXISTS alias_phonetics (
  entity_id     INTEGER NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
  kind          TEXT NOT NULL,
  alias_text    TEXT NOT NULL,
  pinyin_full   TEXT NOT NULL,
  pinyin_abbr   TEXT NOT NULL,
  PRIMARY KEY (entity_id, alias_text)
);
CREATE INDEX IF NOT EXISTS idx_phonetics_full ON alias_phonetics(pinyin_full);
CREATE INDEX IF NOT EXISTS idx_phonetics_abbr ON alias_phonetics(pinyin_abbr);

CREATE TABLE IF NOT EXISTS vocab_embeddings (
  token         TEXT PRIMARY KEY,
  idf           REAL NOT NULL,
  vec_int8      BLOB NOT NULL
);

CREATE TABLE IF NOT EXISTS entity_embeddings (
  entity_id     INTEGER PRIMARY KEY REFERENCES entities(id) ON DELETE CASCADE,
  kind          TEXT NOT NULL,
  model_id      TEXT NOT NULL,
  dim           INTEGER NOT NULL DEFAULT 128,
  scale         REAL NOT NULL,
  vec_int8      BLOB NOT NULL
);
"""


def connect(path: str | Path) -> sqlite3.Connection:
    """Open a DB with row access by name and foreign keys enabled."""
    conn = sqlite3.connect(str(path))
    conn.row_factory = sqlite3.Row
    conn.execute("PRAGMA foreign_keys = ON")
    return conn


def ensure_schema(conn: sqlite3.Connection) -> None:
    conn.executescript(SCHEMA_SQL)
    _ensure_location_columns(conn)
    conn.commit()


def _ensure_location_columns(conn: sqlite3.Connection) -> None:
    cols = {row["name"] for row in conn.execute("PRAGMA table_info(location_directory)")}
    if "ancestry_path" not in cols:
        conn.execute("ALTER TABLE location_directory ADD COLUMN ancestry_path TEXT")
    if "depth" not in cols:
        conn.execute("ALTER TABLE location_directory ADD COLUMN depth INTEGER")


def table_exists(conn: sqlite3.Connection, name: str) -> bool:
    row = conn.execute(
        "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?", (name,)
    ).fetchone()
    return row is not None


def table_columns(conn: sqlite3.Connection, table: str) -> set[str]:
    return {row["name"] for row in conn.execute(f"PRAGMA table_info({table})")}


def normalize_key(text: str) -> str:
    """Normalize an entity name into the Go ``canonical_key`` shape.

    Same contract as Go ``NormalizeCanonicalKey``: lowercase, drop everything
    that is not a letter (incl. CJK) or digit.
    """
    return re.sub(r"[^0-9a-z\u4e00-\u9fff]+", "", (text or "").lower())


def now_iso() -> str:
    return datetime.now(timezone.utc).replace(microsecond=0).isoformat()


def find_entity(conn: sqlite3.Connection, kind: str, name: str) -> int | None:
    row = conn.execute(
        "SELECT id FROM entities WHERE kind = ? AND canonical_name = ? COLLATE NOCASE "
        "ORDER BY id LIMIT 1",
        (kind, name),
    ).fetchone()
    return int(row["id"]) if row else None


def upsert_entity(
    conn: sqlite3.Connection,
    kind: str,
    canonical_name: str,
    *,
    zh_name: str | None = None,
    source: str = "offline",
    game_version: str = "offline",
) -> int:
    """Create or update one canonical entity and return its id."""
    name = (canonical_name or "").strip()
    if not name:
        raise ValueError("canonical_name is required")
    eid = find_entity(conn, kind, name)
    if eid is not None:
        if zh_name:
            conn.execute(
                "UPDATE entities SET display_zh = COALESCE(NULLIF(display_zh, ''), ?) "
                "WHERE id = ?",
                (zh_name, eid),
            )
        return eid
    cur = conn.execute(
        """
        INSERT INTO entities
          (kind, canonical_key, canonical_name, display_zh, slug, uuid,
           primary_source, game_version, updated_at)
        VALUES (?, ?, ?, ?, ?, NULL, ?, ?, ?)
        """,
        (
            kind,
            normalize_key(name),
            name,
            zh_name or None,
            re.sub(r"[^0-9a-z\u4e00-\u9fff]+", "-", name.lower()).strip("-"),
            source,
            game_version,
            now_iso(),
        ),
    )
    return int(cur.lastrowid)


def upsert_alias(
    conn: sqlite3.Connection,
    entity_id: int,
    alias: str,
    lang: str = "zh",
    source: str = "offline",
) -> None:
    alias = (alias or "").strip()
    if not alias:
        return
    conn.execute(
        """
        INSERT OR IGNORE INTO aliases (entity_id, alias, lang, source, is_ambiguous)
        VALUES (?, ?, ?, ?, 0)
        """,
        (entity_id, alias, lang, source),
    )


def entity_count(conn: sqlite3.Connection) -> int:
    return int(conn.execute("SELECT COUNT(*) AS n FROM entities").fetchone()["n"])

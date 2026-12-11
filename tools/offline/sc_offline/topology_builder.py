"""Build the four-level spatial tree and synthetic Chinese terminal names.

UEX terminal rows carry a hierarchy (system -> planet -> moon/orbit ->
city/station/outpost) but the live DB only had ``parent_location_id`` for
15.5% of locations and almost no Chinese terminal names. This module fills
``ancestry_path`` / ``depth`` / ``parent_location_id`` so Go can roll up a
whole planet subtree with one prefix ``LIKE``.
"""

from __future__ import annotations

import re
import sqlite3
import unicodedata
from dataclasses import dataclass
from typing import Any, Iterable

from . import db
from .pinyin import han_count

TERMINAL_ZH_TEMPLATES: tuple[tuple[str, str], ...] = (
    ("tdd", "贸易发展局 (TDD)"),
    ("trade and development", "贸易发展局 (TDD)"),
    ("admin", "管理处 (Admin)"),
    ("platinum bay", "铂金湾 (Platinum Bay)"),
    ("commodity", "商品交易所 (Commodity)"),
    ("refinery", "精炼厂 (Refinery)"),
    ("cargo", "货运终端 (Cargo)"),
    ("ship", "飞船商店 (Ship)"),
    ("weapon", "武器店 (Weapon)"),
    ("armor", "护甲店 (Armor)"),
    ("clinic", "医疗站 (Clinic)"),
    ("bar", "酒吧 (Bar)"),
    ("rental", "租赁终端 (Rental)"),
    ("cbd", "中央商务区 (CBD)"),
    ("trade", "贸易终端 (Trade)"),
    ("dumpers depot", "废品站 (Dumper's Depot)"),
    ("dumper's depot", "废品站 (Dumper's Depot)"),
    ("centermass", "中心质量 (CenterMass)"),
    ("cubby blast", "Cubby Blast 武器店"),
    ("gun center", "枪械中心 (Gun Center)"),
    ("casaba", "卡萨巴 (Casaba)"),
    ("conscientious objects", "良知物品 (Conscientious Objects)"),
    ("io north", "IO 北站 (IO North)"),
    ("hospital", "医院 (Hospital)"),
    ("cargo deck", "货运甲板 (Cargo Deck)"),
)

DEPTH_SYSTEM = 0
DEPTH_PLANET = 1
DEPTH_MOON = 2
DEPTH_CITY = 3
DEPTH_TERMINAL = 4

HIERARCHY_FIELDS = (
    "star_system_name", "system", "system_name",
    "planet_name", "planet",
    "moon_name", "moon",
    "orbit_name",
    "city_name", "city",
    "space_station_name", "station_name", "station",
    "outpost_name", "outpost",
)


@dataclass
class Node:
    name: str
    kind: str
    level: int
    location_type: str
    zh_name: str | None = None


def slugify(name: str) -> str:
    text = unicodedata.normalize("NFKD", (name or "").strip().lower())
    text = re.sub(r"[^0-9a-z\u4e00-\u9fff]+", "_", text)
    return text.strip("_") or "unknown"


def _first(raw: dict[str, Any], *keys: str) -> str:
    for key in keys:
        value = raw.get(key)
        if isinstance(value, str) and value.strip():
            return value.strip()
    return ""


def split_prefix_terminal(name: str) -> tuple[str, str]:
    """``Admin - Grim HEX`` -> (``Admin``, ``Grim HEX``)."""
    text = (name or "").strip()
    for sep in (" - ", " – ", " — ", "-"):
        if sep in text:
            head, _, tail = text.partition(sep)
            if head.strip() and tail.strip():
                return head.strip(), tail.strip()
    return text, ""


def synth_terminal_zh(name: str, parent_zh: str | None = None) -> str | None:
    """Compose a readable Chinese terminal name from a known prefix template."""
    prefix, tail = split_prefix_terminal(name)
    lowered = prefix.lower()
    template = None
    for needle, zh in TERMINAL_ZH_TEMPLATES:
        if needle in lowered:
            template = zh
            break
    if template is None:
        if han_count(name) >= 1:
            return name
        if parent_zh:
            return f"{name}（{parent_zh}）"
        return None
    anchor = parent_zh or tail or name
    return f"{template} - {anchor}"


def hierarchy_from_record(raw: dict[str, Any]) -> list[Node]:
    """Return system -> ... -> terminal nodes for one UEX/SCMDB record."""
    system = _first(raw, "star_system_name", "system", "system_name")
    planet = _first(raw, "planet_name", "planet")
    moon = _first(raw, "moon_name", "moon", "orbit_name")
    station = _first(raw, "space_station_name", "station_name", "station")
    city = _first(raw, "city_name", "city")
    outpost = _first(raw, "outpost_name", "outpost")
    terminal = _first(raw, "terminal_name", "name", "display_name", "canonical_name")
    if not terminal and not station:
        return []

    nodes: list[Node] = []
    if system:
        nodes.append(Node(system, "location", DEPTH_SYSTEM, "System", None))
    if planet:
        nodes.append(Node(planet, "location", DEPTH_PLANET, "Planet", None))
    if moon:
        nodes.append(Node(moon, "location", DEPTH_MOON, "Moon", None))
    # A city/station/outpost is the physical hub. Prefer the widest label.
    hub = city or station or outpost
    hub_type = "City" if city else ("Station" if station else "Outpost")
    if hub:
        nodes.append(Node(hub, "location", DEPTH_CITY, hub_type, None))
    if terminal:
        nodes.append(Node(terminal, "terminal", DEPTH_TERMINAL, "Terminal", None))
    return nodes


def build_ancestry(nodes: list[Node]) -> list[tuple[Node, str, int]]:
    slugs: list[str] = []
    out: list[tuple[Node, str, int]] = []
    depth_by_kind = {
        "System": DEPTH_SYSTEM,
        "Planet": DEPTH_PLANET,
        "Moon": DEPTH_MOON,
        "Orbit": DEPTH_MOON,
        "City": DEPTH_CITY,
        "Station": DEPTH_CITY,
        "Outpost": DEPTH_CITY,
        "Terminal": DEPTH_TERMINAL,
    }
    for node in nodes:
        slugs.append(slugify(node.name))
        path = "/" + "/".join(slugs)
        if node.kind == "terminal":
            depth = DEPTH_TERMINAL
        else:
            depth = depth_by_kind.get(node.location_type, max(DEPTH_SYSTEM, len(slugs) - 1))
        out.append((node, path, depth))
    return out


def _ensure_node(
    conn: sqlite3.Connection,
    node: Node,
    *,
    parent_id: int | None,
    path: str,
    depth: int,
    system: str,
    planet: str,
    moon: str,
    zh_name: str | None = None,
) -> int:
    entity_id = db.find_entity(conn, node.kind, node.name)
    if entity_id is None:
        entity_id = db.upsert_entity(
            conn, node.kind, node.name, zh_name=zh_name,
            source="offline-topology", game_version="offline",
        )
    conn.execute(
        """
        INSERT INTO location_directory (
          entity_id, entity_kind, canonical_name, zh_name, location_type,
          system, planet, moon, parent_location_id, has_trade_prices,
          mission_count, ancestry_path, depth
        ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)
        ON CONFLICT(entity_id) DO UPDATE SET
          entity_kind=excluded.entity_kind,
          canonical_name=excluded.canonical_name,
          zh_name=COALESCE(NULLIF(excluded.zh_name, ''), location_directory.zh_name),
          location_type=COALESCE(NULLIF(excluded.location_type, ''), location_directory.location_type),
          system=COALESCE(NULLIF(excluded.system, ''), location_directory.system),
          planet=COALESCE(NULLIF(excluded.planet, ''), location_directory.planet),
          moon=COALESCE(NULLIF(excluded.moon, ''), location_directory.moon),
          parent_location_id=excluded.parent_location_id,
          ancestry_path=excluded.ancestry_path,
          depth=excluded.depth
        """,
        (
            entity_id, node.kind, node.name, zh_name, node.location_type,
            system, planet, moon, parent_id, path, depth,
        ),
    )
    return entity_id


def build_from_terminals(conn: sqlite3.Connection, rows: Iterable[dict[str, Any]]) -> dict[str, int]:
    """Create missing hierarchy nodes and fill ancestry for every terminal."""
    db.ensure_schema(conn)
    created = updated = 0
    for raw in rows:
        nodes = hierarchy_from_record(raw)
        if not nodes:
            continue
        system = nodes[0].name if nodes and nodes[0].location_type == "System" else ""
        planet = next((n.name for n in nodes if n.location_type == "Planet"), "")
        moon = next((n.name for n in nodes if n.location_type == "Moon"), "")
        parent_id: int | None = None
        for node, path, depth in build_ancestry(nodes):
            zh = None
            if node.kind == "terminal":
                parent_zh = _parent_zh(conn, parent_id)
                zh = synth_terminal_zh(node.name, parent_zh)
            existed = db.find_entity(conn, node.kind, node.name) is not None
            # Only carry the hierarchy fields that belong to this node; a
            # system row must not inherit planet=ArcCorp or a rebuild would
            # produce /stanton/arccorp/stanton.
            node_system, node_planet, node_moon = _node_context(node, system, planet, moon)
            node_id = _ensure_node(
                conn, node, parent_id=parent_id, path=path, depth=depth,
                system=node_system, planet=node_planet, moon=node_moon, zh_name=zh,
            )
            parent_id = node_id
            if existed:
                updated += 1
            else:
                created += 1
    conn.commit()
    return {"created": created, "updated": updated}


def _node_context(node: Node, system: str, planet: str, moon: str) -> tuple[str, str, str]:
    if node.location_type == "System":
        return system, "", ""
    if node.location_type == "Planet":
        return system, planet, ""
    return system, planet, moon


def _parent_zh(conn: sqlite3.Connection, parent_id: int | None) -> str | None:
    if not parent_id:
        return None
    row = conn.execute(
        "SELECT zh_name FROM location_directory WHERE entity_id = ?", (parent_id,)
    ).fetchone()
    return row["zh_name"] if row and row["zh_name"] else None


def rebuild_from_directory(conn: sqlite3.Connection) -> dict[str, int]:
    """Derive ancestry from existing parent links and system/planet/moon columns.

    Useful for databases built before UEX raw records were retained. Iterates
    until every resolvable row has a path; unresolvable rows are left with NULL
    ancestry (readers stay on the legacy parent_location_id behavior).
    """
    db.ensure_schema(conn)
    rows = {
        int(r["entity_id"]): r
        for r in conn.execute(
            "SELECT entity_id, entity_kind, canonical_name, zh_name, location_type,"
            " system, planet, moon, parent_location_id, ancestry_path, depth"
            " FROM location_directory"
        )
    }
    resolved: dict[int, tuple[str, int]] = {}

    def resolve(eid: int, trail: set[int]) -> tuple[str, int] | None:
        if eid in resolved:
            return resolved[eid]
        if eid in trail:
            return None
        row = rows.get(eid)
        if row is None:
            return None
        stored_depth = row["depth"] if row["depth"] is not None else -1
        if row["ancestry_path"] and int(stored_depth) >= 0:
            value = (str(row["ancestry_path"]), int(stored_depth))
            resolved[eid] = value
            return value
        slug = slugify(row["canonical_name"])
        parent = row["parent_location_id"]
        if parent and int(parent) in rows:
            parent_scope = resolve(int(parent), trail | {eid})
            if parent_scope:
                path, depth = parent_scope
                value = (f"{path}/{slug}", max(depth + 1, row_depth(row)))
                resolved[eid] = value
                return value
        # No usable parent: synthesize from system/planet/moon columns.
        segments = [slugify(s) for s in (row["system"], row["planet"], row["moon"]) if s]
        if not segments and (row["location_type"] or "").lower() != "system":
            segments = ["unknown"]
        segments.append(slug)
        value = ("/" + "/".join(segments), row_depth(row))
        resolved[eid] = value
        return value

    filled = 0
    for eid in rows:
        scope = resolve(eid, set())
        if not scope:
            continue
        path, depth = scope
        conn.execute(
            "UPDATE location_directory SET ancestry_path = ?, depth = ? WHERE entity_id = ?",
            (path, depth, eid),
        )
        filled += 1
    conn.commit()
    return {"filled": filled, "total": len(rows)}


def row_depth(row: sqlite3.Row) -> int:
    kind = (row["entity_kind"] or "").lower()
    loc_type = (row["location_type"] or "").lower()
    if kind == "terminal":
        return DEPTH_TERMINAL
    if loc_type == "system":
        return DEPTH_SYSTEM
    if loc_type == "planet":
        return DEPTH_PLANET
    if loc_type in ("moon", "orbit"):
        return DEPTH_MOON
    if loc_type in ("city", "station", "outpost", "landingzone"):
        return DEPTH_CITY
    return DEPTH_CITY


def ancestry_coverage(conn: sqlite3.Connection) -> dict[str, float]:
    total = conn.execute("SELECT COUNT(*) AS n FROM location_directory").fetchone()["n"]
    if not total:
        return {"ancestry": 0.0, "zh_terminals": 0.0}
    ancestry = conn.execute(
        "SELECT COUNT(*) AS n FROM location_directory WHERE ancestry_path IS NOT NULL AND ancestry_path != ''"
    ).fetchone()["n"]
    terminals = conn.execute(
        "SELECT COUNT(*) AS n FROM location_directory WHERE entity_kind = 'terminal'"
    ).fetchone()["n"]
    zh = conn.execute(
        "SELECT COUNT(*) AS n FROM location_directory WHERE entity_kind = 'terminal'"
        " AND zh_name IS NOT NULL AND zh_name != ''"
    ).fetchone()["n"]
    return {
        "ancestry": round(ancestry / total, 4),
        "zh_terminals": round(zh / terminals, 4) if terminals else 0.0,
    }


def subtree_ids(conn: sqlite3.Connection, ancestry_path: str) -> list[int]:
    """All location/terminal entity ids under (and including) one path."""
    if not ancestry_path:
        return []
    prefix = ancestry_path.rstrip("/") + "/%"
    rows = conn.execute(
        "SELECT entity_id FROM location_directory"
        " WHERE ancestry_path = ? OR ancestry_path LIKE ?",
        (ancestry_path, prefix),
    ).fetchall()
    return [int(r["entity_id"]) for r in rows]

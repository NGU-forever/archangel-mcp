"""Materialize ship components / FPS gear into ``item_profiles``.

The live DB historically mis-bucketed personal equipment and components as
commodities (``Ace Interceptor Helmet``, ``Cooler, Military Grade (S2)``,
``F55 LMG``). This module classifies raw SCW/UEX rows, drops placeholder names,
moves obvious equipment back to ``kind='item'`` and writes the serving table.
"""

from __future__ import annotations

import json
import re
import sqlite3
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Iterable

from . import db

DIRTY_NAME_RE = re.compile(r"^[0-9a-f]{8}$", re.IGNORECASE)
PLACEHOLDER_RE = re.compile(r"(<=+\s*PLACEHOLDER\s*=>+|^test_|placeholder|^none$)", re.IGNORECASE)

# Ordered so the first matching family wins.
ITEM_TYPE_RULES: tuple[tuple[tuple[str, ...], str], ...] = (
    (("shield", "护盾", "护罩"), "Shield"),
    (("quantumdrive", "quantum_drive", "quantum", "量子引擎", "量子驱动器", "量子驱动"), "QuantumDrive"),
    (("powerplant", "power_plant", "power plant", "发电机", "电源", "动力装置"), "PowerPlant"),
    (("cooler", "冷却器", "散热器"), "Cooler"),
    (("mininglaser", "mining_laser", "mining laser", "采矿激光", "采矿头"), "MiningLaser"),
    (("weapongun", "weapon_gun", "shipweapon", "ship_weapon", "舰炮", "机炮", "舰载武器"), "ShipWeapon"),
    (("weaponpersonal", "weapon_personal", "fpsweapon", "rifle", "lmg", "smg", "pistol", "步枪", "机枪", "冲锋枪", "手枪", "狙击"), "FPSWeapon"),
    (("char_armor", "armor", "helmet", "护甲", "头盔", "胸甲", "护腿", "臂甲"), "Armor"),
    (("gadget", "工具", "挂件", "配件"), "Gadget"),
    (("missile", "导弹", "鱼雷"), "Missile"),
    (("bomb", "炸弹"), "Bomb"),
)

CLASS_RULES: tuple[tuple[tuple[str, ...], str], ...] = (
    (("military", "军用", "军规"), "Military"),
    (("stealth", "隐身", "潜行"), "Stealth"),
    (("industrial", "工业"), "Industrial"),
    (("competition", "竞赛", "竞速"), "Competition"),
    (("civilian", "民用", "商用"), "Civilian"),
)

EQUIPMENT_HINTS = (
    "helmet", "core", "arms", "legs", "undersuit", "backpack",
    "cooler", "shield", "power plant", "powerplant", "quantum drive",
    "rifle", "lmg", "smg", "pistol", "sniper", "shotgun",
    "armor", "armour", "mining laser", "gadget", "missile", "turret",
    "护盾", "冷却器", "发电机", "量子", "步枪", "机枪", "手枪", "护甲", "头盔",
)

GRADE_RE = re.compile(r"(?:grade\s*([a-d])|([a-d])\s*级|\b([a-d])\s*grade)", re.IGNORECASE)
SIZE_RE = re.compile(r"(?:\bs\s*(\d{1,2})(?![0-9])|(\d{1,2})\s*级\s*(?:护盾|冷却|量子|发电机)?)", re.IGNORECASE)


@dataclass(frozen=True)
class ItemProfile:
    entity_id: int
    canonical_name: str
    zh_name: str | None
    item_type: str
    sub_type: str | None
    manufacturer: str | None
    size: int | None
    grade: str | None
    item_class: str | None
    key_stats_json: str | None
    min_buy_price: float | None
    min_buy_terminal: str | None
    buy_shop_count: int

    def row(self) -> tuple[Any, ...]:
        return (
            self.entity_id, self.canonical_name, self.zh_name, self.item_type,
            self.sub_type, self.manufacturer, self.size, self.grade,
            self.item_class, self.key_stats_json, self.min_buy_price,
            self.min_buy_terminal, self.buy_shop_count,
        )


def is_dirty_name(name: str | None) -> bool:
    text = (name or "").strip()
    if not text:
        return True
    if DIRTY_NAME_RE.match(text):
        return True
    return bool(PLACEHOLDER_RE.search(text))


def looks_like_equipment(name: str) -> bool:
    lowered = (name or "").lower()
    return any(hint in lowered for hint in EQUIPMENT_HINTS)


def normalize_item_type(raw_type: str | None, name: str = "") -> str | None:
    blob = f"{raw_type or ''} {name}".lower()
    for needles, item_type in ITEM_TYPE_RULES:
        if any(needle.lower() in blob for needle in needles):
            return item_type
    return None


def parse_size(value: Any) -> int | None:
    if value is None or value == "":
        return None
    if isinstance(value, (int, float)):
        return int(value)
    match = SIZE_RE.search(str(value))
    if not match:
        return None
    return int(next(group for group in match.groups() if group is not None))


def parse_grade(value: Any, name: str = "") -> str | None:
    if isinstance(value, str) and value.strip().upper() in {"A", "B", "C", "D"}:
        return value.strip().upper()
    match = GRADE_RE.search(f"{value or ''} {name or ''}")
    if not match:
        return None
    return next(group for group in match.groups() if group is not None).upper()


def parse_class(value: Any) -> str | None:
    blob = str(value or "").lower()
    for needles, item_class in CLASS_RULES:
        if any(needle in blob for needle in needles):
            return item_class
    return None


def _compact_stats(raw: dict[str, Any]) -> str | None:
    stats = raw.get("key_stats") or raw.get("stats")
    if isinstance(stats, str):
        return stats
    if isinstance(stats, dict) and stats:
        return json.dumps(stats, ensure_ascii=False, separators=(",", ":"), sort_keys=True)
    # Keep a few common scalar stats if the source flattens them.
    flat = {k: raw[k] for k in ("hp", "regen", "dps", "alpha", "speed", "range") if raw.get(k) is not None}
    return json.dumps(flat, ensure_ascii=False, separators=(",", ":"), sort_keys=True) if flat else None


def classify_item(raw: dict[str, Any]) -> dict[str, Any] | None:
    """Normalize one raw item row; returns None for dirty/placeholder rows."""
    name = (raw.get("canonical_name") or raw.get("name") or raw.get("game_name") or "").strip()
    if is_dirty_name(name):
        return None
    item_type = normalize_item_type(str(raw.get("item_type") or raw.get("type") or ""), name)
    if not item_type:
        return None
    return {
        "entity_id": raw.get("entity_id"),
        "canonical_name": name,
        "zh_name": (raw.get("zh_name") or raw.get("display_zh") or None),
        "item_type": item_type,
        "sub_type": raw.get("sub_type") or raw.get("type"),
        "manufacturer": raw.get("manufacturer") or raw.get("manufacturer_name"),
        "size": parse_size(raw.get("size")),
        "grade": parse_grade(raw.get("grade"), name),
        "class": parse_class(raw.get("class") or raw.get("grade") or name),
        "key_stats_json": _compact_stats(raw),
        "min_buy_price": _float_or_none(raw.get("min_buy_price") or raw.get("price")),
        "min_buy_terminal": raw.get("min_buy_terminal") or raw.get("terminal"),
        "buy_shop_count": int(raw.get("buy_shop_count") or 0),
    }


def _float_or_none(value: Any) -> float | None:
    if value is None or value == "":
        return None
    try:
        return float(value)
    except (TypeError, ValueError):
        return None


def upsert_item_profile(conn: sqlite3.Connection, profile: dict[str, Any]) -> int:
    entity_id = profile.get("entity_id")
    name = profile["canonical_name"]
    if not entity_id:
        entity_id = db.upsert_entity(
            conn, "item", name, zh_name=profile.get("zh_name"),
            source="scw-items", game_version="offline",
        )
    else:
        entity_id = int(entity_id)
    conn.execute(
        """
        INSERT INTO item_profiles (
          entity_id, canonical_name, zh_name, item_type, sub_type, manufacturer,
          size, grade, class, key_stats_json, min_buy_price, min_buy_terminal,
          buy_shop_count
        ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        ON CONFLICT(entity_id) DO UPDATE SET
          canonical_name=excluded.canonical_name,
          zh_name=excluded.zh_name,
          item_type=excluded.item_type,
          sub_type=excluded.sub_type,
          manufacturer=excluded.manufacturer,
          size=excluded.size,
          grade=excluded.grade,
          class=excluded.class,
          key_stats_json=excluded.key_stats_json,
          min_buy_price=excluded.min_buy_price,
          min_buy_terminal=excluded.min_buy_terminal,
          buy_shop_count=excluded.buy_shop_count
        """,
        (
            entity_id, name, profile.get("zh_name"), profile["item_type"],
            profile.get("sub_type"), profile.get("manufacturer"),
            profile.get("size"), profile.get("grade"), profile.get("class"),
            profile.get("key_stats_json"), profile.get("min_buy_price"),
            profile.get("min_buy_terminal"), profile.get("buy_shop_count") or 0,
        ),
    )
    if profile.get("zh_name"):
        db.upsert_alias(conn, entity_id, profile["zh_name"], "zh", "scw-items")
    return entity_id


def sync_items(conn: sqlite3.Connection, rows: Iterable[dict[str, Any]]) -> dict[str, int]:
    """Classify and upsert raw items. Returns simple counters."""
    written = skipped = 0
    db.ensure_schema(conn)
    for raw in rows:
        profile = classify_item(raw)
        if profile is None:
            skipped += 1
            continue
        upsert_item_profile(conn, profile)
        written += 1
    conn.commit()
    return {"written": written, "skipped": skipped}


def reclassify_equipment_commodities(conn: sqlite3.Connection) -> dict[str, int]:
    """Move equipment mis-filed as ``commodity`` back to ``item``.

    A commodity is only moved when it has no price rows at all and its name
    looks like personal gear / a ship component. Real trade goods are untouched.
    """
    db.ensure_schema(conn)
    rows = conn.execute(
        """
        SELECT e.id, e.canonical_name, e.display_zh
        FROM entities e
        WHERE e.kind = 'commodity'
          AND NOT EXISTS (SELECT 1 FROM prices p WHERE p.commodity_entity_id = e.id)
          AND NOT EXISTS (SELECT 1 FROM item_profiles ip WHERE ip.entity_id = e.id)
        """
    ).fetchall()
    moved = 0
    for row in rows:
        name = row["canonical_name"]
        if not looks_like_equipment(name) or is_dirty_name(name):
            continue
        item_type = normalize_item_type("", name)
        if not item_type:
            continue
        entity_id = int(row["id"])
        key = db.normalize_key(name)
        if conn.execute(
            "SELECT 1 FROM entities WHERE kind = 'item' AND canonical_key = ? LIMIT 1",
            (key,),
        ).fetchone():
            continue
        conn.execute(
            "UPDATE entities SET kind = 'item', canonical_key = ? WHERE id = ?",
            (key, entity_id),
        )
        upsert_item_profile(
            conn,
            {
                "entity_id": entity_id,
                "canonical_name": name,
                "zh_name": row["display_zh"],
                "item_type": item_type,
                "class": parse_class(name),
                "size": parse_size(name),
                "grade": parse_grade(None, name),
            },
        )
        moved += 1
    conn.commit()
    return {"moved": moved, "scanned": len(rows)}


def bootstrap_from_entities(conn: sqlite3.Connection) -> dict[str, int]:
    """Populate item_profiles from already-canonical item entities."""
    db.ensure_schema(conn)
    rows = conn.execute(
        """
        SELECT e.id, e.canonical_name, e.display_zh,
               (SELECT f.value_text FROM facts f
                 WHERE f.entity_id = e.id AND f.key = 'item_type' LIMIT 1) AS item_type,
               (SELECT f.value_text FROM facts f
                 WHERE f.entity_id = e.id AND f.key = 'manufacturer' LIMIT 1) AS manufacturer
        FROM entities e
        WHERE e.kind = 'item'
          AND NOT EXISTS (SELECT 1 FROM item_profiles ip WHERE ip.entity_id = e.id)
        """
    ).fetchall()
    written = 0
    for row in rows:
        item_type = normalize_item_type(row["item_type"], row["canonical_name"])
        if not item_type:
            continue
        upsert_item_profile(
            conn,
            {
                "entity_id": int(row["id"]),
                "canonical_name": row["canonical_name"],
                "zh_name": row["display_zh"],
                "item_type": item_type,
                "manufacturer": row["manufacturer"],
                "class": parse_class(row["canonical_name"]),
                "size": parse_size(row["canonical_name"]),
                "grade": parse_grade(None, row["canonical_name"]),
            },
        )
        written += 1
    conn.commit()
    return {"written": written, "scanned": len(rows)}


def load_jsonl(path: str | Path) -> list[dict[str, Any]]:
    rows: list[dict[str, Any]] = []
    with open(path, "r", encoding="utf-8") as handle:
        for line in handle:
            line = line.strip()
            if line:
                rows.append(json.loads(line))
    return rows


def fetch_scw_items(limit: int = 0, timeout: float = 30.0) -> list[dict[str, Any]]:
    """Best-effort SCW v2 items fetch; requires httpx at runtime."""
    try:
        import httpx  # type: ignore
    except ImportError as exc:  # pragma: no cover - environment dependent
        raise RuntimeError("httpx is required for online SCW sync; pass --input instead") from exc
    url = "https://api.star-citizen.wiki/api/v2/items"
    out: list[dict[str, Any]] = []
    with httpx.Client(timeout=timeout) as client:
        page = 1
        while True:
            resp = client.get(url, params={"page": page, "page[size]": 200})
            resp.raise_for_status()
            payload = resp.json()
            data = payload.get("data") or []
            if not data:
                break
            out.extend(data)
            if limit and len(out) >= limit:
                return out[:limit]
            meta = payload.get("meta") or {}
            if not meta.get("next_page_url"):
                break
            page += 1
    return out

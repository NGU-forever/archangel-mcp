import sqlite3
import tempfile
import unittest
from datetime import datetime, timezone
from pathlib import Path

from sc_offline import gate


def _make_min_db(path: Path, ships: int = 100, missions: int = 100, prices: int = 1000, zh_ships: int = 95, gv: str = "4.10.3") -> None:
    conn = sqlite3.connect(path)
    conn.executescript(
        """
        CREATE TABLE db_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
        CREATE TABLE entities (id INTEGER PRIMARY KEY, kind TEXT, canonical_key TEXT, canonical_name TEXT, display_zh TEXT);
        CREATE TABLE facts (id INTEGER PRIMARY KEY, entity_id INT, key TEXT, value_text TEXT);
        CREATE TABLE relations (id INTEGER PRIMARY KEY, from_id INT, to_id INT, rel_type TEXT);
        CREATE TABLE documents (id INTEGER PRIMARY KEY, title TEXT, body TEXT);
        CREATE TABLE prices (id INTEGER PRIMARY KEY, commodity_entity_id INT, terminal_entity_id INT, side TEXT, price REAL, reported_at TEXT);
        CREATE TABLE ship_profiles (entity_id INTEGER PRIMARY KEY, cargo_scu REAL);
        CREATE TABLE mission_profiles (entity_id INTEGER PRIMARY KEY, reward_uec REAL);
        CREATE TABLE item_profiles (entity_id INTEGER PRIMARY KEY, item_type TEXT);
        CREATE TABLE location_directory (entity_id INTEGER PRIMARY KEY, ancestry_path TEXT);
        PRAGMA user_version = 3;
        """
    )
    conn.execute("INSERT INTO db_meta VALUES ('active_game_version', ?)", (gv,))
    eid = 1
    for i in range(ships):
        zh = f"船{i}" if i < zh_ships else ""
        conn.execute("INSERT INTO entities VALUES (?, 'ship', ?, ?, ?)", (eid, f"ship{i}", f"Ship {i}", zh))
        conn.execute("INSERT INTO ship_profiles VALUES (?, ?)", (eid, 100.0 if i < 60 else None))
        eid += 1
    for i in range(missions):
        conn.execute("INSERT INTO entities VALUES (?, 'mission', ?, ?, ?)", (eid, f"m{i}", f"Mission {i}", f"任务{i}"))
        conn.execute("INSERT INTO mission_profiles VALUES (?, ?)", (eid, 5000.0 if i < 70 else None))
        eid += 1
    # Pad items so entities_total >= 1000
    for i in range(900):
        conn.execute("INSERT INTO entities VALUES (?, 'item', ?, ?, ?)", (eid, f"i{i}", f"Item {i}", f"物品{i}"))
        conn.execute("INSERT INTO item_profiles VALUES (?, 'Shield')", (eid,))
        eid += 1
    conn.execute("INSERT INTO entities VALUES (?, 'commodity', 'gold', 'Gold', '黄金')", (eid,))
    cid = eid
    eid += 1
    conn.execute("INSERT INTO entities VALUES (?, 'terminal', 'a18', 'Area18', '18区')", (eid,))
    tid = eid
    conn.execute("INSERT INTO location_directory VALUES (?, '/stanton/arccorp/area18')", (tid,))
    for i in range(prices):
        conn.execute(
            "INSERT INTO prices VALUES (?, ?, ?, 'buy', ?, '2026-12-17T00:00:00Z')",
            (i + 1, cid, tid, 100.0 + i),
        )
    conn.commit()
    conn.close()


class GateTests(unittest.TestCase):
    def test_gate_passes_healthy_db(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            db_path = Path(td) / "curr.sqlite"
            _make_min_db(db_path)
            now = datetime(2026, 12, 18, tzinfo=timezone.utc)
            rep = gate.run_gate(db_path, now=now)
            self.assertTrue(rep["ok"], rep["errors"])
            md = gate.render_markdown(rep)
            self.assertIn("PASS", md)

    def test_gate_trips_on_stable_kind_drop_unless_allowed(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            prev = Path(td) / "prev.sqlite"
            curr = Path(td) / "curr.sqlite"
            _make_min_db(prev, ships=100, zh_ships=95)
            _make_min_db(curr, ships=80, zh_ships=76)  # 20% drop > 10%
            now = datetime(2026, 12, 18, tzinfo=timezone.utc)
            rep = gate.run_gate(curr, prev_path=prev, now=now)
            self.assertFalse(rep["ok"])
            self.assertTrue(any("ship" in e for e in rep["errors"]))

            rep_ok = gate.run_gate(curr, prev_path=prev, allow_drop=True, now=now)
            self.assertTrue(rep_ok["ok"], rep_ok["errors"])
            self.assertTrue(any("ship" in w for w in rep_ok["warnings"]))

    def test_gate_detects_stale_mechanics_cards(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            mdir = Path(td) / "mechanics"
            mdir.mkdir()
            (mdir / "mining.md").write_text("---\ntopic: mining\nversion: 4.10\n---\n", encoding="utf-8")
            (mdir / "trade.md").write_text("---\ntopic: trade\nversion: 5.0\n---\n", encoding="utf-8")
            stale = gate.check_mechanics_cards(mdir, "5.0.0")
            self.assertEqual(len(stale), 1)
            self.assertIn("mining.md", stale[0])

    def test_gate_unchanged_fingerprint(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            p1 = Path(td) / "a.sqlite"
            p2 = Path(td) / "b.sqlite"
            _make_min_db(p1)
            _make_min_db(p2)
            now = datetime(2026, 12, 18, tzinfo=timezone.utc)
            rep = gate.run_gate(p2, prev_path=p1, now=now)
            self.assertTrue(rep["unchanged"])


if __name__ == "__main__":
    unittest.main()

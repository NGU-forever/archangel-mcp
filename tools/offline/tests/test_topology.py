from __future__ import annotations

import tempfile
import unittest
from pathlib import Path

from sc_offline import db, topology_builder


TERMINALS = [
    {
        "name": "TDD - Area 18",
        "star_system_name": "Stanton",
        "planet_name": "ArcCorp",
        "city_name": "Area 18",
    },
    {
        "name": "Admin - Area 18",
        "star_system_name": "Stanton",
        "planet_name": "ArcCorp",
        "city_name": "Area 18",
    },
    {
        "name": "TDD - Grim HEX",
        "star_system_name": "Stanton",
        "planet_name": "Crusader",
        "moon_name": "Yela",
        "space_station_name": "Grim HEX",
    },
]


class TopologyTest(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.conn = db.connect(Path(self.tmp.name) / "test.sqlite")
        db.ensure_schema(self.conn)

    def tearDown(self) -> None:
        self.conn.close()
        self.tmp.cleanup()

    def test_build_four_level_paths(self) -> None:
        stats = topology_builder.build_from_terminals(self.conn, TERMINALS)
        self.assertGreaterEqual(stats["created"], 5)
        row = self.conn.execute(
            "SELECT * FROM location_directory WHERE canonical_name = 'TDD - Area 18'"
        ).fetchone()
        self.assertEqual(row["ancestry_path"], "/stanton/arccorp/area_18/tdd_area_18")
        self.assertEqual(row["depth"], 4)
        self.assertEqual(row["entity_kind"], "terminal")
        self.assertIsNotNone(row["parent_location_id"])

        area18 = self.conn.execute(
            "SELECT * FROM location_directory WHERE canonical_name = 'Area 18'"
        ).fetchone()
        arccorp = self.conn.execute(
            "SELECT entity_id FROM location_directory WHERE canonical_name = 'ArcCorp'"
        ).fetchone()
        self.assertEqual(area18["depth"], 3)
        self.assertEqual(area18["ancestry_path"], "/stanton/arccorp/area_18")
        self.assertEqual(area18["parent_location_id"], arccorp["entity_id"])

    def test_parent_chain_is_linked(self) -> None:
        topology_builder.build_from_terminals(self.conn, TERMINALS)
        chain = []
        current = self.conn.execute(
            "SELECT entity_id, parent_location_id FROM location_directory"
            " WHERE canonical_name = 'TDD - Area 18'"
        ).fetchone()
        while current:
            chain.append(int(current["entity_id"]))
            parent = current["parent_location_id"]
            current = (
                self.conn.execute(
                    "SELECT entity_id, parent_location_id FROM location_directory WHERE entity_id = ?",
                    (parent,),
                ).fetchone()
                if parent
                else None
            )
        self.assertEqual(len(chain), 4)  # terminal <- city <- planet <- system

    def test_terminal_chinese_is_synthesized(self) -> None:
        topology_builder.build_from_terminals(self.conn, TERMINALS)
        tdd = self.conn.execute(
            "SELECT zh_name FROM location_directory WHERE canonical_name = 'TDD - Area 18'"
        ).fetchone()
        self.assertIn("贸易发展局", tdd["zh_name"])
        admin = self.conn.execute(
            "SELECT zh_name FROM location_directory WHERE canonical_name = 'Admin - Area 18'"
        ).fetchone()
        self.assertIn("管理处", admin["zh_name"])
        self.assertIn("Area 18", admin["zh_name"])

    def test_subtree_rollup(self) -> None:
        topology_builder.build_from_terminals(self.conn, TERMINALS)
        crusader = self.conn.execute(
            "SELECT ancestry_path FROM location_directory WHERE canonical_name = 'Crusader'"
        ).fetchone()
        self.assertEqual(crusader["ancestry_path"], "/stanton/crusader")
        ids = topology_builder.subtree_ids(self.conn, crusader["ancestry_path"])
        names = {
            row["canonical_name"]
            for row in self.conn.execute(
                f"SELECT canonical_name FROM location_directory WHERE entity_id IN ({','.join('?' * len(ids))})",
                ids,
            )
        }
        self.assertIn("Yela", names)
        self.assertIn("Grim HEX", names)
        self.assertIn("TDD - Grim HEX", names)
        self.assertNotIn("Area 18", names)

    def test_coverage(self) -> None:
        topology_builder.build_from_terminals(self.conn, TERMINALS)
        coverage = topology_builder.ancestry_coverage(self.conn)
        self.assertGreaterEqual(coverage["ancestry"], 0.99)
        self.assertGreaterEqual(coverage["zh_terminals"], 0.99)

    def test_rebuild_from_directory_parent_links(self) -> None:
        system = db.upsert_entity(self.conn, "location", "Stanton")
        planet = db.upsert_entity(self.conn, "location", "Crusader")
        terminal = db.upsert_entity(self.conn, "terminal", "TDD - Orison")
        rows = [
            (system, "location", "Stanton", "System", None),
            (planet, "location", "Crusader", "Planet", system),
            (terminal, "terminal", "TDD - Orison", "Terminal", planet),
        ]
        for eid, kind, name, loc_type, parent in rows:
            self.conn.execute(
                "INSERT INTO location_directory (entity_id, entity_kind, canonical_name,"
                " location_type, parent_location_id) VALUES (?, ?, ?, ?, ?)",
                (eid, kind, name, loc_type, parent),
            )
        self.conn.commit()
        stats = topology_builder.rebuild_from_directory(self.conn)
        self.assertEqual(stats["filled"], 3)
        terminal_row = self.conn.execute(
            "SELECT ancestry_path, depth FROM location_directory WHERE entity_id = ?", (terminal,)
        ).fetchone()
        self.assertEqual(terminal_row["ancestry_path"], "/stanton/crusader/tdd_orison")
        self.assertEqual(terminal_row["depth"], 4)


if __name__ == "__main__":
    unittest.main()

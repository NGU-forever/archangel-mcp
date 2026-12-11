from __future__ import annotations

import tempfile
import unittest
from pathlib import Path

from sc_offline import db, items_sync


class ItemSyncTest(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.conn = db.connect(Path(self.tmp.name) / "test.sqlite")
        db.ensure_schema(self.conn)

    def tearDown(self) -> None:
        self.conn.close()
        self.tmp.cleanup()

    def test_dirty_names_and_placeholders(self) -> None:
        for name in ("987d063b", "<= PLACEHOLDER =>", "Test_Shield", "", None):
            self.assertTrue(items_sync.is_dirty_name(name), name)
        self.assertFalse(items_sync.is_dirty_name("FR-76"))

    def test_classify_component(self) -> None:
        profile = items_sync.classify_item(
            {
                "name": "FR-76",
                "type": "Shield",
                "size": "S2",
                "grade": "Military Grade A",
                "manufacturer": "Ascension",
                "key_stats": {"hp": 11500, "regen": 420},
                "price": 18200,
            }
        )
        assert profile is not None
        self.assertEqual(profile["item_type"], "Shield")
        self.assertEqual(profile["size"], 2)
        self.assertEqual(profile["grade"], "A")
        self.assertEqual(profile["class"], "Military")
        self.assertEqual(profile["min_buy_price"], 18200.0)
        self.assertIn('"hp":11500', profile["key_stats_json"])

    def test_sync_items_writes_profile_and_alias(self) -> None:
        stats = items_sync.sync_items(
            self.conn,
            [
                {"name": "F55 LMG", "type": "WeaponPersonal", "manufacturer": "Behring"},
                {"name": "987d063b", "type": "WeaponPersonal"},
                {"name": "Mystery Thing", "type": "Unknown"},
            ],
        )
        self.assertEqual(stats["written"], 1)
        self.assertEqual(stats["skipped"], 2)
        row = self.conn.execute("SELECT * FROM item_profiles").fetchone()
        self.assertEqual(row["canonical_name"], "F55 LMG")
        self.assertEqual(row["item_type"], "FPSWeapon")
        self.assertEqual(row["manufacturer"], "Behring")
        entity = self.conn.execute("SELECT kind FROM entities WHERE id = ?", (row["entity_id"],)).fetchone()
        self.assertEqual(entity["kind"], "item")

    def test_reclassify_only_equipment_without_prices(self) -> None:
        helmet = db.upsert_entity(self.conn, "commodity", "Ace Interceptor Helmet")
        gold = db.upsert_entity(self.conn, "commodity", "Gold")
        # Real trade good with a price row must stay a commodity.
        terminal = db.upsert_entity(self.conn, "terminal", "Area 18 TDD")
        self.conn.execute(
            "INSERT INTO prices (commodity_entity_id, terminal_entity_id, side, price, source, game_version)"
            " VALUES (?, ?, 'buy', 7000, 'uex', 'test')",
            (gold, terminal),
        )
        self.conn.commit()
        stats = items_sync.reclassify_equipment_commodities(self.conn)
        self.assertEqual(stats["moved"], 1)
        kind = self.conn.execute("SELECT kind FROM entities WHERE id = ?", (helmet,)).fetchone()["kind"]
        self.assertEqual(kind, "item")
        gold_kind = self.conn.execute("SELECT kind FROM entities WHERE id = ?", (gold,)).fetchone()["kind"]
        self.assertEqual(gold_kind, "commodity")
        self.assertEqual(
            self.conn.execute("SELECT COUNT(*) AS n FROM item_profiles").fetchone()["n"], 1
        )

    def test_bootstrap_from_entities_is_idempotent(self) -> None:
        db.upsert_entity(self.conn, "item", "Cooler, Military Grade (S2)")
        first = items_sync.bootstrap_from_entities(self.conn)
        second = items_sync.bootstrap_from_entities(self.conn)
        self.assertEqual(first["written"], 1)
        self.assertEqual(second["written"], 0)


if __name__ == "__main__":
    unittest.main()

from __future__ import annotations

import tempfile
import unittest
from pathlib import Path

from sc_offline import db, phonetics_builder
from sc_offline.pinyin import PinyinEngine, han_count


class PinyinTest(unittest.TestCase):
    def setUp(self) -> None:
        self.engine = PinyinEngine(use_pypinyin=False)

    def test_han_count(self) -> None:
        self.assertEqual(han_count("C2大力神"), 3)
        self.assertEqual(han_count("Ship"), 0)

    def test_full_and_abbr(self) -> None:
        pairs = self.engine.expand("卡拉克")
        self.assertIn(("kalake", "klk"), pairs)

    def test_heteronyms_expand(self) -> None:
        pairs = self.engine.expand("重型")
        fulls = {full for full, _ in pairs}
        self.assertIn("zhongxing", fulls)
        self.assertIn("chongxing", fulls)
        self.assertEqual(len(fulls), 2)

    def test_ascii_and_long_phrase(self) -> None:
        pairs = self.engine.expand("C2大力神")
        self.assertTrue(pairs)
        self.assertTrue(all(full.startswith("c2") for full, _ in pairs))

    def test_build_alias_phonetics_skips_single_han(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            conn = db.connect(Path(tmp) / "test.sqlite")
            try:
                db.ensure_schema(conn)
                eid = db.upsert_entity(conn, "ship", "Anvil Carrack", zh_name="卡拉克")
                db.upsert_alias(conn, eid, "卡拉克", "zh")
                db.upsert_entity(conn, "ship", "Aegis Gladius", zh_name="剑")
                stats = phonetics_builder.build_alias_phonetics(conn, engine=self.engine)
                self.assertGreaterEqual(stats["written"], 1)
                rows = conn.execute(
                    "SELECT alias_text, pinyin_full, pinyin_abbr FROM alias_phonetics"
                ).fetchall()
                self.assertTrue(rows)
                self.assertTrue(all(row["pinyin_full"] for row in rows))
                self.assertNotIn("剑", {row["alias_text"] for row in rows})
                self.assertEqual(conn.execute("SELECT COUNT(*) AS n FROM alias_phonetics").fetchone()["n"], len(rows))
            finally:
                conn.close()

    def test_rebuild_is_idempotent(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            conn = db.connect(Path(tmp) / "test.sqlite")
            try:
                db.ensure_schema(conn)
                eid = db.upsert_entity(conn, "ship", "Anvil Carrack", zh_name="卡拉克")
                db.upsert_alias(conn, eid, "卡拉克", "zh")
                first = phonetics_builder.build_alias_phonetics(conn, engine=self.engine)
                second = phonetics_builder.build_alias_phonetics(conn, engine=self.engine)
                self.assertEqual(first["written"], second["written"])
                count = conn.execute("SELECT COUNT(*) AS n FROM alias_phonetics").fetchone()["n"]
                self.assertEqual(count, second["written"])
            finally:
                conn.close()


if __name__ == "__main__":
    unittest.main()

from __future__ import annotations

import math
import tempfile
import unittest
from pathlib import Path

from sc_offline import db, vector_baker


class VectorTest(unittest.TestCase):
    def test_hash_is_deterministic_and_bounded(self) -> None:
        first = vector_baker.hash_token_vector("卡拉克", 128)
        second = vector_baker.hash_token_vector("卡拉克", 128)
        self.assertEqual(first, second)
        self.assertEqual(len(first), 128)
        self.assertTrue(all(-127 <= v <= 127 for v in first))
        self.assertNotEqual(first, vector_baker.hash_token_vector("金牛座", 128))
        # Byte-for-byte parity with Go search.HashTokenVector (first 8 dims).
        self.assertEqual(vector_baker.hash_token_vector("卡拉克", 8), [-83, -45, -34, -119, -95, 67, -82, 127])
        self.assertEqual(vector_baker.hash_token_vector("c2", 8), [30, -34, 61, 54, -23, -32, -94, 48])

    def test_tokenize_cjk_unigram_bigram(self) -> None:
        tokens = vector_baker.tokenize("C2大力神")
        for expected in ("c2", "大", "力", "神", "大力", "力神", "大力神"):
            self.assertIn(expected, tokens)

    def test_quantize_roundtrip(self) -> None:
        vec = [0.5, -0.25, 1.0, 0.0]
        blob, scale = vector_baker.quantize(vec)
        self.assertEqual(len(blob), len(vec))
        restored = vector_baker.dequantize(blob, scale)
        for original, actual in zip(vec, restored):
            self.assertAlmostEqual(original, actual, delta=scale + 1e-9)

    def test_bake_writes_contract_shape(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            conn = db.connect(Path(tmp) / "test.sqlite")
            try:
                db.ensure_schema(conn)
                carrack = db.upsert_entity(conn, "ship", "Anvil Carrack", zh_name="卡拉克")
                db.upsert_alias(conn, carrack, "卡拉克", "zh")
                db.upsert_entity(conn, "location", "Crusader", zh_name="十字军")
                stats = vector_baker.bake_vectors(conn, dim=128)
                self.assertGreater(stats["entities"], 0)
                self.assertGreater(stats["vocab"], 0)
                rows = conn.execute("SELECT dim, scale, length(vec_int8) AS n FROM entity_embeddings").fetchall()
                self.assertTrue(rows)
                for row in rows:
                    self.assertEqual(row["dim"], 128)
                    self.assertEqual(row["n"], 128)
                    self.assertGreater(row["scale"], 0)
                vocab = conn.execute("SELECT length(vec_int8) AS n FROM vocab_embeddings LIMIT 5").fetchall()
                self.assertTrue(all(row["n"] == 128 for row in vocab))
                # Same encoder space: a query mentioning the exact name should
                # be much closer to that entity than to an unrelated one.
                entity_vec = conn.execute(
                    "SELECT scale, vec_int8 FROM entity_embeddings WHERE entity_id = ?", (carrack,)
                ).fetchone()
                expected = vector_baker.dequantize(bytes(entity_vec["vec_int8"]), entity_vec["scale"])
                query = vector_baker.encode_query_text(conn, "卡拉克货舱多大")
                self.assertGreater(vector_baker.cosine(query, expected), 0.35)
            finally:
                conn.close()

    def test_bake_is_idempotent(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            conn = db.connect(Path(tmp) / "test.sqlite")
            try:
                db.ensure_schema(conn)
                db.upsert_entity(conn, "ship", "Anvil Carrack")
                first = vector_baker.bake_vectors(conn, dim=64)
                second = vector_baker.bake_vectors(conn, dim=64)
                self.assertEqual(first["entities"], second["entities"])
                count = conn.execute("SELECT COUNT(*) AS n FROM entity_embeddings").fetchone()["n"]
                self.assertEqual(count, second["entities"])
            finally:
                conn.close()

    def test_cosine_math(self) -> None:
        self.assertAlmostEqual(vector_baker.cosine([1, 0], [1, 0]), 1.0)
        self.assertAlmostEqual(vector_baker.cosine([1, 0], [0, 1]), 0.0)
        self.assertEqual(vector_baker.cosine([0, 0], [1, 0]), 0.0)
        self.assertTrue(math.isclose(vector_baker.cosine([1, 1], [1, 1]), 1.0))


if __name__ == "__main__":
    unittest.main()

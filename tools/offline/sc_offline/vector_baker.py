"""Bake the Model2Vec-style int8 vector tables (contract B, table 2).

The player-facing Go binary cannot ship ONNX Runtime. Instead this factory
distills a 128-dim static sub-token space into ``vocab_embeddings`` and
``entity_embeddings``. Go encodes a new query by IDF-weighting the same token
vectors, so a pure-Go int8 dot product is enough at runtime.

The default HashingEncoder is deterministic and byte-compatible with Go's
``search.HashTokenVector``. When onnxruntime + a model are available an
``OnnxTokenEncoder`` can be supplied; the output contract is unchanged.
"""

from __future__ import annotations

import json
import math
import re
import sqlite3
from dataclasses import dataclass
from typing import Any, Iterable, Protocol

from . import db

DEFAULT_DIM = 128
DEFAULT_MODEL_ID = "hash-fallback-m2v-128-int8"
CJK_RUN_RE = re.compile(r"[\u3400-\u9fff]+")
LATIN_RUN_RE = re.compile(r"[a-z0-9]+")
MASK64 = 0xFFFFFFFFFFFFFFFF
FNV_OFFSET = 14695981039346656037
FNV_PRIME = 1099511628211


def fnv1a64(data: bytes) -> int:
    value = FNV_OFFSET
    for byte in data:
        value ^= byte
        value = (value * FNV_PRIME) & MASK64
    return value


def hash_token_vector(token: str, dim: int = DEFAULT_DIM) -> list[int]:
    """Deterministic token embedding shared with Go ``search.HashTokenVector``."""
    if dim <= 0:
        return []
    state = fnv1a64(token.encode("utf-8"))
    out: list[int] = []
    for _ in range(dim):
        state ^= state >> 33
        state = (state * 0xFF51AFD7ED558CCD) & MASK64
        state ^= state >> 33
        state = (state * 0xC4CEB9FE1A85EC53) & MASK64
        state ^= state >> 33
        out.append((state % 255) - 127)
    return out


def tokenize(text: str) -> list[str]:
    """CJK unigram+bigram+run and lowercased Latin/digit tokens (Go parity)."""
    lowered = (text or "").lower()
    tokens: list[str] = []
    seen: set[str] = set()

    def add(token: str) -> None:
        if token and token not in seen:
            seen.add(token)
            tokens.append(token)

    pos = 0
    while pos < len(lowered):
        char = lowered[pos]
        cjk = CJK_RUN_RE.match(lowered, pos)
        if cjk:
            run = cjk.group(0)
            chars = list(run)
            for ch in chars:
                add(ch)
            for i in range(len(chars) - 1):
                add(chars[i] + chars[i + 1])
            if len(chars) >= 2:
                add(run)
            pos = cjk.end()
            continue
        latin = LATIN_RUN_RE.match(lowered, pos)
        if latin:
            add(latin.group(0))
            pos = latin.end()
            continue
        pos += 1
    return tokens


def normalize_vector(vec: list[float]) -> list[float]:
    norm = math.sqrt(sum(v * v for v in vec))
    if norm <= 0:
        return list(vec)
    return [v / norm for v in vec]


def quantize(vec: list[float]) -> tuple[bytes, float]:
    """Symmetric int8 quantization. Returns little-endian bytes and scale."""
    if not vec:
        return b"", 1.0
    max_abs = max(abs(v) for v in vec) or 1.0
    scale = max_abs / 127.0
    ints = []
    for value in vec:
        q = int(round(value / scale))
        ints.append(max(-127, min(127, q)))
    return bytes((q & 0xFF) for q in ints), scale


def dequantize(blob: bytes, scale: float) -> list[float]:
    return [((b if b < 128 else b - 256) * scale) for b in blob]


def cosine(a: Iterable[float], b: Iterable[float]) -> float:
    av = list(a)
    bv = list(b)
    if len(av) != len(bv) or not av:
        return 0.0
    dot = sum(x * y for x, y in zip(av, bv))
    na = math.sqrt(sum(x * x for x in av))
    nb = math.sqrt(sum(y * y for y in bv))
    if na == 0 or nb == 0:
        return 0.0
    return dot / (na * nb)


class TokenEncoder(Protocol):
    model_id: str

    def encode_token(self, token: str) -> list[float]: ...


@dataclass
class HashingEncoder:
    dim: int = DEFAULT_DIM
    model_id: str = DEFAULT_MODEL_ID

    def encode_token(self, token: str) -> list[float]:
        return [float(v) for v in hash_token_vector(token, self.dim)]


class OnnxTokenEncoder:  # pragma: no cover - requires optional model stack
    """Adapter for an ONNX sentence encoder.

    The token embedding is the encoder output for the token plus a small
    context window-free prefix. Keeping the adapter behind the same
    ``encode_token`` contract means the SQLite layout never changes.
    """

    def __init__(self, model_path: str, dim: int = DEFAULT_DIM, model_id: str = "bge-small-zh-m2v-128-int8"):
        try:
            import onnxruntime  # type: ignore
            from tokenizers import Tokenizer  # type: ignore
        except ImportError as exc:
            raise RuntimeError("onnxruntime and tokenizers are required for model vectors") from exc
        self._session = onnxruntime.InferenceSession(model_path)
        self._tokenizer = Tokenizer.from_file(model_path + ".tokenizer.json")
        self.dim = dim
        self.model_id = model_id

    def encode_token(self, token: str) -> list[float]:
        encoded = self._tokenizer.encode(token)
        ids = encoded.ids[:8] or [0]
        import numpy as np  # type: ignore

        arr = np.array([ids], dtype=np.int64)
        outputs = self._session.run(None, {"input_ids": arr})
        vec = outputs[0][0].astype("float32").tolist()
        if len(vec) >= self.dim:
            return [float(v) for v in vec[: self.dim]]
        return [float(v) for v in vec] + [0.0] * (self.dim - len(vec))


def corpus_texts(conn: sqlite3.Connection) -> list[tuple[int, str, str]]:
    """(entity_id, kind, semantic text) for every canonical entity."""
    out: list[tuple[int, str, str]] = []
    for row in conn.execute("SELECT id, kind, canonical_name, display_zh FROM entities"):
        eid = int(row["id"])
        aliases = [
            r["alias"]
            for r in conn.execute("SELECT alias FROM aliases WHERE entity_id = ?", (eid,))
        ]
        parts = [row["canonical_name"], row["display_zh"] or "", *aliases, row["kind"]]
        if db.table_exists(conn, "item_profiles"):
            item = conn.execute(
                "SELECT item_type, manufacturer, class, grade, size FROM item_profiles WHERE entity_id = ?",
                (eid,),
            ).fetchone()
            if item:
                parts.extend(
                    str(item[key]) for key in ("item_type", "manufacturer", "class", "grade", "size")
                    if item[key] is not None
                )
        if db.table_exists(conn, "location_directory"):
            loc = conn.execute(
                "SELECT system, planet, moon, location_type FROM location_directory WHERE entity_id = ?",
                (eid,),
            ).fetchone()
            if loc:
                parts.extend(str(loc[key]) for key in ("system", "planet", "moon", "location_type") if loc[key])
        if db.table_exists(conn, "ship_profiles"):
            ship = conn.execute(
                "SELECT manufacturer, career, foci, size FROM ship_profiles WHERE entity_id = ?",
                (eid,),
            ).fetchone()
            if ship:
                parts.extend(str(ship[key]) for key in ("manufacturer", "career", "foci", "size") if ship[key])
        text = " | ".join(p for p in parts if p)
        out.append((eid, row["kind"], text))
    return out


def bake_vectors(
    conn: sqlite3.Connection,
    *,
    dim: int = DEFAULT_DIM,
    encoder: TokenEncoder | None = None,
) -> dict[str, Any]:
    """Rebuild vocab + entity vectors idempotently in one transaction."""
    db.ensure_schema(conn)
    encoder = encoder or HashingEncoder(dim=dim)
    docs = corpus_texts(conn)
    idf: dict[str, int] = {}
    for _, _, text in docs:
        for token in set(tokenize(text)):
            idf[token] = idf.get(token, 0) + 1
    total = max(len(docs), 1)
    idf_weight = {token: math.log((total + 1) / (df + 1)) + 1.0 for token, df in idf.items()}

    token_vectors: dict[str, list[float]] = {}
    for token in idf_weight:
        token_vectors[token] = encoder.encode_token(token)

    conn.execute("DELETE FROM vocab_embeddings")
    conn.execute("DELETE FROM entity_embeddings")
    for token, weight in idf_weight.items():
        blob, _scale = quantize(encoder.encode_token(token))
        conn.execute(
            "INSERT OR REPLACE INTO vocab_embeddings (token, idf, vec_int8) VALUES (?, ?, ?)",
            (token, weight, sqlite3.Binary(blob)),
        )

    written = 0
    for entity_id, kind, text in docs:
        tokens = tokenize(text)
        acc = [0.0] * dim
        for token in tokens:
            vec = token_vectors.get(token)
            if not vec:
                continue
            weight = idf_weight.get(token, 1.0)
            for i, value in enumerate(vec):
                acc[i] += value * weight
        acc = normalize_vector(acc)
        blob, scale = quantize(acc)
        conn.execute(
            """
            INSERT OR REPLACE INTO entity_embeddings
              (entity_id, kind, model_id, dim, scale, vec_int8)
            VALUES (?, ?, ?, ?, ?, ?)
            """,
            (entity_id, kind, encoder.model_id, dim, scale, sqlite3.Binary(blob)),
        )
        written += 1
    conn.execute("ANALYZE")
    conn.commit()
    return {
        "entities": written,
        "vocab": len(idf_weight),
        "dim": dim,
        "model_id": encoder.model_id,
        "bytes": written * dim + len(idf_weight) * dim,
    }


def encode_query_text(conn: sqlite3.Connection, text: str, dim: int = DEFAULT_DIM) -> list[float]:
    """Recompute a query vector the same way Go will (test helper)."""
    tokens = tokenize(text)
    if not tokens:
        return [0.0] * dim
    acc = [0.0] * dim
    for token in tokens:
        row = conn.execute(
            "SELECT idf, vec_int8 FROM vocab_embeddings WHERE token = ?", (token,)
        ).fetchone()
        if row:
            vec = dequantize(bytes(row["vec_int8"]), 1.0)
            weight = float(row["idf"])
        else:
            vec = [float(v) for v in hash_token_vector(token, dim)]
            weight = 1.0
        for i, value in enumerate(vec[:dim]):
            acc[i] += value * weight
    return normalize_vector(acc)


def stats(conn: sqlite3.Connection) -> dict[str, int]:
    vocab = conn.execute("SELECT COUNT(*) AS n FROM vocab_embeddings").fetchone()["n"]
    entities = conn.execute("SELECT COUNT(*) AS n FROM entity_embeddings").fetchone()["n"]
    return {"vocab": int(vocab), "entities": int(entities)}


def dump_vocab_json(conn: sqlite3.Connection) -> str:
    rows = [
        {"token": r["token"], "idf": r["idf"], "len": len(bytes(r["vec_int8"]))}
        for r in conn.execute("SELECT token, idf, vec_int8 FROM vocab_embeddings")
    ]
    return json.dumps(rows, ensure_ascii=False)

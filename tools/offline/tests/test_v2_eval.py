"""Unit tests for the v2 MCP contract & trajectory evaluator."""

from __future__ import annotations

import json
import unittest
from pathlib import Path

from sc_offline.v2_eval import (
    evaluate_response,
    load_v2_cases,
    render_markdown,
    validate_v2_cases,
)

REPO_ROOT = Path(__file__).resolve().parents[3]
DATASET_PATH = REPO_ROOT / "eval" / "v2_mcp_contract.jsonl"


class TestV2Eval(unittest.TestCase):
    def test_dataset_schema_is_valid(self) -> None:
        self.assertTrue(DATASET_PATH.exists(), f"missing {DATASET_PATH}")
        cases = load_v2_cases(DATASET_PATH)
        self.assertGreaterEqual(len(cases), 30)
        errors = validate_v2_cases(cases)
        self.assertEqual(errors, [])

    def test_evaluate_response_checks_coverage_budget_and_forbid(self) -> None:
        resp = {
            "jsonrpc": "2.0",
            "id": 2,
            "result": {
                "isError": False,
                "structuredContent": {
                    "ok": True,
                    "data": {"entity": {"canonical_name": "Anvil Carrack"}},
                    "meta": {"coverage": "complete", "as_of": "5.0.0"},
                },
            },
        }
        fails, nbytes = evaluate_response(
            {
                "expect_coverage": ["complete"],
                "must_contain": ["Carrack"],
                "forbid_meta_keys": ["external_hints"],
                "expect_meta_keys": ["as_of"],
                "max_payload_bytes": 4096,
            },
            resp,
        )
        self.assertEqual(fails, [])
        self.assertGreater(nbytes, 0)

        # Exceeding byte budget and violating forbidden key must fail.
        resp["result"]["structuredContent"]["meta"]["external_hints"] = [{"site": "UEX"}]
        fails2, _ = evaluate_response(
            {
                "expect_coverage": ["missing"],
                "forbid_meta_keys": ["external_hints"],
                "max_payload_bytes": 10,
            },
            resp,
        )
        self.assertEqual(len(fails2), 3)

    def test_render_markdown_includes_summary_and_failures(self) -> None:
        md = render_markdown(
            {
                "ok": False,
                "surface_errors": [],
                "passed": 1,
                "total": 2,
                "p50_ms": 2.1,
                "p95_ms": 4.8,
                "avg_bytes": 1200,
                "avg_est_tokens": 343,
                "by_category": {"entity_facts": {"passed": 1, "total": 2}},
                "results": [
                    {"id": "a", "category": "entity_facts", "ok": True, "ms": 2.1, "bytes": 1000, "est_tokens": 286, "failures": []},
                    {"id": "b", "category": "entity_facts", "ok": False, "ms": 4.8, "bytes": 1400, "est_tokens": 400, "failures": ["missing token 'X'"]},
                ],
            }
        )
        self.assertIn("1 / 2 (FAIL)", md)
        self.assertIn("`b`", md)
        self.assertIn("missing token 'X'", md)


if __name__ == "__main__":
    unittest.main()

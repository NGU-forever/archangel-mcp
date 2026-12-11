from __future__ import annotations

import json
import tempfile
import unittest
from pathlib import Path

from sc_offline import eval_runner


def make_cases() -> list[dict]:
    cases: list[dict] = []
    for bucket, count in eval_runner.BUCKET_MINIMUMS.items():
        for i in range(count):
            cases.append(
                {
                    "id": f"{bucket}-{i:02d}",
                    "bucket": bucket,
                    "question": f"question {bucket} {i}",
                    "expected_status": "completed",
                    "must_contain": ["答案"],
                }
            )
    return cases


def good_result(case: dict) -> dict:
    return {
        "status": "completed",
        "primary": "other",
        "answer_draft": "答案包含 456 Anvil",
        "answer_blocks": {"headline": "答案", "facts": [{"label": "货舱", "value": "456"}]},
        "audit": {
            "bound_entities": [{"kind": "ship", "canonical_name": "Anvil Carrack", "match_source": "exact_alias"}],
            "filter_audit": {"relaxed_or_dropped": []},
            "claim_gaps": [],
            "freshness_gate": {"needs_live_verify": False},
            "next_calls": [],
        },
        "_elapsed_ms": 2.5,
    }


class EvalRunnerTest(unittest.TestCase):
    def test_validate_benchmark_counts(self) -> None:
        cases = make_cases()
        self.assertEqual(len(cases), 120)
        self.assertEqual(eval_runner.validate_cases(cases), [])
        broken = cases[:-1]
        self.assertTrue(any("120" in error for error in eval_runner.validate_cases(broken)))

    def test_duplicate_id_detected(self) -> None:
        cases = make_cases()
        cases[1]["id"] = cases[0]["id"]
        errors = eval_runner.validate_cases(cases)
        self.assertTrue(any("duplicate" in error for error in errors))

    def test_check_case_pass_and_fail(self) -> None:
        case = {
            "id": "x",
            "bucket": "standard_facts",
            "question": "q",
            "expected_status": "completed",
            "must_contain": ["456", "Anvil"],
            "must_not_contain": ["编造"],
            "must_have_fact_labels": ["货舱"],
            "must_bind_kind": "ship",
            "must_match_source": "exact_alias",
        }
        self.assertEqual(eval_runner.check_case(case, good_result(case)), [])
        bad = good_result(case)
        bad["answer_draft"] = "编造 999"
        bad["answer_blocks"] = {}
        bad["audit"]["bound_entities"] = []
        failures = eval_runner.check_case(case, bad)
        self.assertTrue(any("forbidden" in f for f in failures))
        self.assertTrue(any("missing" in f for f in failures))

    def test_summarize_and_report(self) -> None:
        cases = make_cases()
        entries = []
        for index, case in enumerate(cases):
            result = good_result(case)
            if index % 10 == 0:
                result["answer_draft"] = "no hit"
                result["answer_blocks"] = {}
                result["audit"]["bound_entities"] = []
            entries.append({"case": case, "result": result, "elapsed_ms": 1.0 + index / 10})
        summary = eval_runner.summarize(entries)
        self.assertEqual(summary["total"], 120)
        self.assertAlmostEqual(summary["accuracy"], 108 / 120, places=3)
        self.assertEqual(len(summary["buckets"]), 6)
        self.assertGreater(summary["latency_p99_ms"], summary["latency_p50_ms"])
        report = eval_runner.render_report(summary)
        self.assertIn("综合准确率", report)
        self.assertIn("标准事实回归", report)
        self.assertIn("失败明细", report)

    def test_run_from_results(self) -> None:
        cases = make_cases()
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "results.jsonl"
            with path.open("w", encoding="utf-8") as handle:
                for case in cases:
                    result = good_result(case)
                    result["id"] = case["id"]
                    handle.write(json.dumps(result, ensure_ascii=False) + "\n")
            entries = eval_runner.run_from_results(cases, path)
            summary = eval_runner.summarize(entries)
            self.assertEqual(summary["passed"], 120)

    def test_dry_run_summary_structure(self) -> None:
        summary = eval_runner.dry_run_summary(make_cases())
        self.assertEqual(summary["total"], 120)
        self.assertEqual(set(summary["buckets"]), set(eval_runner.BUCKET_MINIMUMS))

    def test_percentile(self) -> None:
        values = [float(i) for i in range(1, 101)]
        self.assertEqual(eval_runner.percentile(values, 50), 50.0)
        self.assertEqual(eval_runner.percentile(values, 95), 95.0)
        self.assertEqual(eval_runner.percentile([], 95), 0.0)


if __name__ == "__main__":
    unittest.main()

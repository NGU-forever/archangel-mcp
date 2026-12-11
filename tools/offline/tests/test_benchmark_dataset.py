from __future__ import annotations

import unittest
from pathlib import Path

from sc_offline import eval_runner

BENCHMARK = Path(__file__).resolve().parents[3] / "eval" / "v02_benchmark.jsonl"


class BenchmarkDatasetTest(unittest.TestCase):
    def test_dataset_exists_and_is_valid(self) -> None:
        self.assertTrue(BENCHMARK.exists(), BENCHMARK)
        cases = eval_runner.load_cases(BENCHMARK)
        errors = eval_runner.validate_cases(cases)
        self.assertEqual(errors, [])
        self.assertGreaterEqual(len(cases), 120)

    def test_all_six_buckets_present(self) -> None:
        cases = eval_runner.load_cases(BENCHMARK)
        counts = eval_runner.bucket_counts(cases)
        self.assertEqual(set(counts), set(eval_runner.BUCKET_MINIMUMS))
        for bucket, minimum in eval_runner.BUCKET_MINIMUMS.items():
            self.assertGreaterEqual(counts[bucket], minimum, bucket)

    def test_ids_are_unique_and_questions_nonempty(self) -> None:
        cases = eval_runner.load_cases(BENCHMARK)
        ids = [case["id"] for case in cases]
        self.assertEqual(len(ids), len(set(ids)))
        self.assertTrue(all(case["question"].strip() for case in cases))

    def test_legacy_33_standard_questions_are_inherited(self) -> None:
        legacy = eval_runner.load_cases(BENCHMARK.parent / "questions.jsonl")
        cases = eval_runner.load_cases(BENCHMARK)
        standard = [case for case in cases if case["bucket"] == "standard_facts"]
        questions = {case["question"] for case in standard}
        missing = [case["question"] for case in legacy if case["question"] not in questions]
        self.assertEqual(missing, [])
        self.assertGreaterEqual(len(standard), 35)


if __name__ == "__main__":
    unittest.main()

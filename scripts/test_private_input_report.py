import copy
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from private_input_report import summarize


def fixture():
    setup = {"model": "fixed", "tools": ["local"]}
    def run(arm, accepted=True):
        return {"arm": arm, "task_id": "synthetic-task", "model_setup": setup,
                "quality": 1, "accepted": accepted,
                "tokens_by_role": {"lead": 10, "worker": 5, "teacher": 2, "reviewer": 3, "retry": 1},
                "interventions": 1, "reused_lessons": int(arm == "learned"),
                "repeated_failures": 0, "elapsed_seconds": 4,
                "usd_actual": 0.1, "usd_estimated": 0.12}
    return {"task_id": "synthetic-task", "model_setup": setup,
            "quality_threshold": 0.8,
            "runs": [run(a) for a in ("baseline", "no_lessons", "learned")]}


class ReportTests(unittest.TestCase):
    def test_aggregates_and_cost_per_accepted(self):
        result = summarize(fixture())["results"]["learned"]
        self.assertEqual(result["tokens_total"], 21)
        self.assertEqual(result["lesson_reuse"], 1)
        self.assertAlmostEqual(result["usd_actual_per_accepted"], 0.1)

    def test_missing_price_is_null(self):
        data = fixture()
        data["runs"][0]["usd_actual"] = None
        self.assertIsNone(summarize(data)["results"]["baseline"]["usd_actual"])

    def test_rejects_unmatched_and_mismatched_quality(self):
        for field, value in (("task_id", "other"), ("quality", 0.2),
                             ("model_setup", {"model": "other"})):
            data = fixture()
            data["runs"][0][field] = value
            with self.assertRaises(ValueError):
                summarize(data)


if __name__ == "__main__":
    unittest.main()

import copy
import tempfile
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from private_input_report import summarize, validate_paths


def fixture():
    setup = {"model": "fixed", "tools": ["local"]}
    def run(arm, accepted=True, case_id="case-1"):
        return {"arm": arm, "case_id": case_id, "task_id": "synthetic-task", "model_setup": setup,
                "quality_threshold": 0.8,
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
        for field, value in (("task_id", "other"), ("model_setup", {"model": "other"}),
                             ("quality_threshold", 0.7)):
            data = fixture()
            data["runs"][0][field] = value
            with self.assertRaises(ValueError):
                summarize(data)

    def test_pairs_case_ids_and_rejects_duplicates(self):
        data = fixture()
        data["runs"][0]["case_id"] = "other"
        with self.assertRaises(ValueError):
            summarize(data)
        data = fixture()
        data["runs"].append(dict(data["runs"][0]))
        with self.assertRaises(ValueError):
            summarize(data)

    def test_below_threshold_attempt_costs_count_but_acceptance_does_not(self):
        data = fixture()
        row = data["runs"][0]
        row.update(quality=0.2, accepted=True, usd_actual=0.5, usd_estimated=0.6)
        result = summarize(data)["results"]["baseline"]
        self.assertEqual(result["accepted"], 0)
        self.assertEqual(result["usd_actual"], 0.5)
        self.assertIsNone(result["usd_actual_per_accepted"])

    def test_rejects_nonfinite_or_negative_inputs(self):
        for field, value in (("quality", float("nan")), ("elapsed_seconds", -1),
                             ("usd_actual", float("inf")), ("interventions", True)):
            data = fixture()
            data["runs"][0][field] = value
            with self.assertRaises(ValueError):
                summarize(data)

    def test_rejects_null_metadata_omitted_ids_and_whitespace_case_ids(self):
        for mutate in (
            lambda d: d.update(task_id=None),
            lambda d: d.update(model_setup=None),
            lambda d: d["runs"][0].update(case_id="   "),
            lambda d: d["runs"][0].pop("case_id"),
        ):
            data = fixture()
            mutate(data)
            with self.assertRaises(ValueError):
                summarize(data)

    def test_rejects_empty_or_invalid_model_setup(self):
        for setup in ({}, "   ", False, None, {"model": ""}, {"tools": []}, []):
            data = fixture()
            data["model_setup"] = setup
            for run in data["runs"]:
                run["model_setup"] = setup
            with self.subTest(setup=setup), self.assertRaises(ValueError):
                summarize(data)

    def test_requires_measured_effort_and_counts_failures(self):
        data = fixture()
        del data["runs"][0]["elapsed_seconds"]
        with self.assertRaises(ValueError):
            summarize(data)

    def test_private_metadata_is_never_echoed(self):
        data = fixture()
        data["task_id"] = "PRIVATE_TASK_SENTINEL"
        data["model_setup"] = "PRIVATE_SETUP_SENTINEL"
        for run in data["runs"]:
            run.update(task_id=data["task_id"], model_setup=data["model_setup"])
        output = repr(summarize(data))
        self.assertNotIn("PRIVATE_", output)

    def test_rejects_input_output_same_file_and_hardlink(self):
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory) / "input.json"
            link = Path(directory) / "alias.json"
            source.write_text("{}")
            with self.assertRaises(ValueError):
                validate_paths(source, source)
            try:
                link.hardlink_to(source)
            except OSError:
                self.skipTest("hardlinks unavailable")
            with self.assertRaises(ValueError):
                validate_paths(source, link)

    def test_rejects_nonfinite_aggregate_overflow(self):
        data = fixture()
        for arm in ("baseline", "no_lessons", "learned"):
            original = next(r for r in data["runs"] if r["arm"] == arm)
            original["elapsed_seconds"] = 1e308
            row = dict(next(r for r in data["runs"] if r["arm"] == arm))
            row["case_id"] = "case-2"
            row["elapsed_seconds"] = 1e308
            data["runs"].append(row)
        with self.assertRaises(ValueError):
            summarize(data)


if __name__ == "__main__":
    unittest.main()

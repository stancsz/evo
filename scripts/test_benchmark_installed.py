import unittest
from pathlib import Path
from benchmark_installed import compare, measure


class TestReplay(unittest.TestCase):
    def test_growth_and_parity(self):
        root = Path(__file__).resolve().parents[1] / "skills/lite-skill"
        trace = dict(messages=["common command", "common output"], outcome="same")
        row = dict(host="fixture", skill="lite-skill", root=root, topics=["author"],
                   before=dict(trace, entry="Long context. " * 1000), after=trace)
        result = measure(row)
        self.assertTrue(compare([result])[0]["passed"])
        self.assertFalse(compare([dict(result, after=result["before"])])[0]["passed"])
        self.assertFalse(compare([dict(result, entry_after=result["entry_before"])])[0]["passed"])
        row["after"] = dict(trace, outcome="different")
        with self.assertRaises(ValueError):
            measure(row)


if __name__ == "__main__":
    unittest.main()

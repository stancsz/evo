import unittest
from paired_cora import results, predict
from teach_cora import build
from pathlib import Path
from tempfile import TemporaryDirectory


class PairTests(unittest.TestCase):
    def test_score(self):
        r = results([{"base": False, "adapted": True}, {"base": True, "adapted": True}])
        self.assertEqual((r["wins"], r["losses"], r["ties"]), (1, 0, 1))
        self.assertLess(r["ci95"][0], 0)
        self.assertGreater(r["ci95"][1], 0.5)
        self.assertIsNone(predict({"answer": "unexpected"}))
        self.assertEqual(predict({"answer": '{"stdout":" 0 "}'}), "0")

    def test_unapproved(self):
        with TemporaryDirectory() as tmp:
            dest = Path(tmp) / "out"
            with self.assertRaises(ValueError):
                build([{"approved": False}], Path(tmp), dest, Path(__file__).resolve())
            self.assertFalse(dest.exists())


if __name__ == "__main__":
    unittest.main()

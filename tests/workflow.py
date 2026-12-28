"""End-to-end tests. Run after cargo build from the checkout root."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
BIN = Path(
    os.getenv(
        "EVO_BIN", ROOT / "target/debug" / ("evo.exe" if os.name == "nt" else "evo")
    )
).resolve()


class Workflow(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.base = Path(temp.name)
        self.skill = self.base / "skill"
        shutil.copytree(ROOT / "examples/cells", self.skill)
        self.scripts = self.base / "wrappers"
        shutil.copytree(ROOT / "skills/evo/scripts", self.scripts)
        self.env = dict(
            os.environ,
            HOME=str(self.base / "user"),
            USERPROFILE=str(self.base / "user"),
            EVO_HOME=str(self.base / "state"),
            EVO_PYTHON=sys.executable,
            EVO_SCRIPTS=str(self.scripts),
        )

    def cli(self, *args, data=None, ok=True):
        p = subprocess.run(
            [BIN, *args],
            cwd=self.base,
            env=self.env,
            input=json.dumps(data) if data is not None else "",
            capture_output=True,
            encoding="utf8",
        )
        self.assertEqual(p.returncode == 0, ok, p.stdout + p.stderr)
        return p.stdout + p.stderr

    def verify(self, source, output, ok=True):
        return self.cli(
            "verify",
            "skill",
            "--trust",
            data={"input": source, "output": output},
            ok=ok,
        )

    def apply(self, patch):
        subprocess.run(
            ["git", "apply", "--whitespace=error", "-"],
            input=patch.encode(),
            check=True,
            cwd=self.skill,
        )

    def test_project_lessons(self):
        # This fixture stands in for a reviewed checker. Lookup must never run it.
        checker = self.skill / "scripts/verify.py"
        checker.write_text("import sys\nprint(sys.stdin.read())\n")
        key = dict(operation="test", symptom="empty", condition="exact")
        event = {"pass": True, "incident": "one", "sample": "a", "trigger": key,
                 "diagnostic": "list_tests", "failed": "retry", "verdict": "support"}

        def lesson(*flags, data=key, ok=True):
            out = self.cli("lesson", "skill", *flags, data=data, ok=ok)
            if ok:
                return json.loads(out)["lesson"]

        record = ("--record", "--trust")
        lesson("--record", data=event, ok=False)
        self.assertEqual(lesson(*record, data=event)["status"], "hypothesis")
        self.assertIsNone(lesson("--lookup", data=dict(key, condition="disabled")))
        self.assertEqual(lesson("--lookup")["failed"], ["retry"])
        self.assertNotIn("list_tests", self.cli("ask", "skill"))
        self.assertEqual(lesson(*record, data=dict(event, incident="two"))["evidence"], 1)
        second = dict(event, incident="two", sample="b")
        self.assertEqual(lesson(*record, data=second)["status"], "hypothesis")
        control = dict(event, incident="three", sample="c", verdict="exclude", other=key)
        lesson(*record, data=control, ok=False)
        control["other"] = dict(key, condition="disabled")
        self.assertEqual(lesson(*record, data=control)["status"], "priority")
        self.assertIsNone(lesson(*record, data=dict(event, verdict="conflict")))
        self.assertIsNone(lesson("--lookup"))
        alternate = dict(key, condition="alternate")
        first = dict(event, trigger=alternate)
        self.assertEqual(lesson(*record, data=first)["status"], "hypothesis")
        self.assertIsNone(lesson(*record, data=dict(first, incident="four",
                                                  sample="d", diagnostic="inspect_parser")))
        self.assertIsNone(lesson("--lookup", data=alternate))
        self.assertNotIn("list_tests", self.cli("ask", "skill"))
        checker.write_text("raise RuntimeError()")
        self.assertIsNone(lesson("--lookup"))
        self.env.pop("EVO_HOME")
        lesson("--lookup", ok=False)

    def test_duplicate_diagnostic_conflict_and_no_wrapper_bytecode(self):
        checker = self.skill / "scripts/verify.py"
        checker.write_text("import sys\nprint(sys.stdin.read())\n")
        key = dict(operation="test", symptom="empty", condition="exact")
        event = dict(**{"pass": True}, incident="one", sample="a", trigger=key,
                     diagnostic="list_tests", verdict="support")
        def record(**changes):
            return json.loads(self.cli("lesson", "skill", "--record", "--trust",
                                       data=dict(event, **changes)))["lesson"]
        self.assertEqual(record()["evidence"], 1)
        self.assertEqual(record(incident="two")["evidence"], 1)
        self.assertIsNone(record(diagnostic="inspect_parser"))
        self.assertIsNone(json.loads(self.cli("lesson", "skill", "--lookup",
                                              data=key))["lesson"])
        self.assertFalse((self.scripts / "__pycache__").exists())

    def test_minimal_and_isolated(self):
        self.env["EVO_PYTHON"] = "does-not-exist"
        shutil.rmtree(self.skill / "scripts")
        self.assertIn("leading zeros", self.cli("ask", "skill", "identifiers"))
        self.assertIn(
            "Sharpen", self.cli("ask", "skill", "--search", "absent", ok=False)
        )
        (self.skill / "scripts").mkdir()
        (self.skill / "scripts/verify.py").write_text("open('ran','w').close()")
        self.assertNotIn("Verified", self.cli("ask", "skill"))
        self.assertFalse((self.base / "ran").exists())
        self.assertFalse((self.base / "state").exists())

    def test_nested_direct_search(self):
        shutil.copytree(ROOT / "examples/video", self.base / "video")
        parent = self.cli("ask", "video", "editing", "color-grading")
        self.assertEqual(
            parent, self.cli("ask", "video/editing/color-grading", "--root", "video")
        )
        self.assertEqual(parent.count("original footage"), 1)
        self.assertNotIn("room tone", parent)
        self.assertIn("room tone", self.cli("ask", "video", "audio"))
        self.assertIn(
            "evo ask video audio", self.cli("ask", "video", "--search", "room tone")
        )
        self.cli("ask", "video", "--budget", "25", ok=False)
        self.cli("ask", "video/editing/color-grading", ok=False)
        (self.base / "video/rules.md").unlink()
        self.cli("ask", "video", "editing", ok=False)

    def test_depth_cycles_and_safety(self):
        (self.base / "hidden.md").write_text("NEVER")
        (self.skill / "orphan.md").write_text("UNLINKED")
        for i in range(7):
            file = self.skill / (f"p{i}.md" if i else "SKILL.md")
            file.write_text(
                f"Level {i}\n\n[next](p{i % 6 + 1}.md)\n[escape](../hidden.md)\n"
            )
        self.assertIn(
            "Level 6", self.cli("ask", "skill", *[f"p{i}" for i in range(1, 7)])
        )
        self.cli("ask", "skill", "--search", "UNLINKED", ok=False)
        self.cli("ask", "skill", "hidden", ok=False)
        self.assertIn("Unavailable", self.cli("learn", "skill", "--audit"))
        self.assertNotIn("NEVER", self.cli("ask", "skill"))
        (self.skill / "a").mkdir()
        (self.skill / "a/p1.md").write_text("conflict")
        with (self.skill / "SKILL.md").open("a") as f:
            f.write("\n[ambiguous](a/p1.md)")
        self.assertIn("Ambiguous", self.cli("ask", "skill", ok=False))

    def test_evidence(self):
        self.cli("verify", "skill", ok=False)
        self.verify("id\t007", "id 7", False)
        self.verify("id\t007", "id 007")
        self.verify("id\t007", "id 007")
        self.assertNotIn("Mobile", self.cli("ask", "skill"))
        key = self.verify("客户\n\u00a0 019", "客户 019").split()[-1]
        self.assertIn("Mobile", self.cli("ask", "skill"))
        self.assertNotIn("Mobile", self.cli("ask", "skill", "--budget", "170"))
        patch = self.cli("learn", "skill", "--propose", key)
        self.assertNotIn("Verified practice", (self.skill / "SKILL.md").read_text())
        self.apply(patch)
        out = self.cli("ask", "skill")
        self.assertEqual(out.count("nonbreaking"), 1)
        self.assertNotIn("Mobile", out)
        self.cli("learn", "skill", "--propose", key, ok=False)

    def test_reject_and_change_policy(self):
        key = self.verify("a\tb", "a b").split()[-1]
        p = self.scripts / "policy.py"
        p.write_text(p.read_text().replace("REUSES = 2", "REUSES = 1"))
        self.cli("learn", "skill")
        self.assertIn("Mobile", self.cli("ask", "skill"))
        self.cli("learn", "skill", "--reject", key)
        self.assertNotIn("Mobile", self.cli("ask", "skill"))

    def test_stale_and_incompatible(self):
        self.verify("a\tb", "a b")
        self.verify("a\nb", "a b")
        p = self.skill / "scripts/verify.py"
        p.write_text('print(\'{"pass":true,"lesson":"bad","compatible":false}\')')
        self.verify("1", "1")
        self.verify("2", "2")
        out = self.cli("ask", "skill")
        self.assertNotIn("Mobile", out)
        self.assertNotIn("bad", out)
        self.assertIn(
            "Conflicting advice withheld", self.cli("learn", "skill", "--audit")
        )

    def test_recycle(self):
        for run in ["1", "1", "2"]:
            out = self.cli("learn", "skill", "--feedback", "miss", "--run", run)
            self.assertNotIn("GREY", out)
        self.cli("learn", "skill", "--feedback", "miss", "--run", "3")
        self.assertIn("GREY", self.cli("learn", "skill", "--audit"))
        self.assertIn("GREY", self.cli("ask", "skill"))
        self.cli("learn", "skill", "--feedback", "helpful", "--run", "4")
        self.assertNotIn("GREY", self.cli("ask", "skill"))

    def test_index_repair(self):
        (self.skill / "tabs.md").write_text("Handle pasted tabs")
        self.cli("ask", "skill", "tabs", ok=False)
        patch = self.cli("learn", "skill", "--link", "tabs.md")
        self.cli("ask", "skill", "tabs", ok=False)
        self.apply(patch)
        self.assertIn("pasted tabs", self.cli("ask", "skill", "tabs"))
        (self.base / "outside.md").write_text("external")
        self.cli("learn", "skill", "--link", "../outside.md", ok=False)

    def test_discover_is_explicit(self):
        for i, folder in enumerate(
            ["skills", ".agents/skills", "user/.codex/skills", "user/.claude/skills"]
        ):
            place = self.base / folder / "unit"
            place.mkdir(parents=True)
            (place / "SKILL.md").write_text(
                f"---\nname: same\ndescription: speech topic{i}\n---\nSECRET"
            )
            (place / "verify.py").write_text("raise Exception()")
        self.assertNotIn(
            "topic1", self.cli("ask", "skill", "--find", "speech", ok=False)
        )
        for i in range(4):
            self.assertIn(f"topic{i}", self.cli("ask", "--discover", f"topic{i}"))
        result = self.cli("ask", "--discover", "speech")
        self.assertEqual(result.count("evo ask "), 3)
        self.assertNotIn("SECRET", result)
        self.cli("ask", "--discover", "SECRET", ok=False)
        self.cli("ask", "--discover", "speech", "--budget", "1", ok=False)

    def test_single_section_source(self):
        out = self.cli("ask", "skill", "--find", "leading zeros")
        self.assertIn("Source:", out)
        self.assertIn("leading zeros", out)
        self.assertNotIn("Collapse whitespace", out)

    def test_shipped_skill(self):
        shutil.copytree(ROOT / "skills/evo", self.base / "evo")
        cases = json.loads((self.base / "evo/scripts/cases.json").read_text())
        for case in cases[:2]:
            self.cli(
                "verify",
                "evo",
                "--trust",
                data={"input": case["input"], "output": case["output"]},
            )
        self.assertIn("Mobile advice", self.cli("ask", "evo"))
        self.cli(
            "verify",
            "evo",
            "--trust",
            data={"input": cases[0]["input"], "output": "incorrect"},
            ok=False,
        )

    def test_find_and_combine(self):
        shutil.copytree(ROOT / "examples/video", self.base / "video")
        out = self.cli("ask", "video", "--find", "remove background noise")
        self.assertIn("Source: evo ask video audio", out)
        self.assertIn("room tone", out)
        self.assertIn("original footage", out)
        self.assertNotIn("skin tones", out)
        self.cli("ask", "video", "--find", "noise", "--budget", "12", ok=False)
        args = [
            "ask",
            "video/audio",
            "--root",
            "video",
            "--include",
            "video/editing/color-grading",
        ]
        out = self.cli(*args)
        self.assertEqual(out.count("original footage"), 1)
        self.assertIn("skin tones", out)
        self.assertIn("room tone", out)
        self.cli(*args, "--budget", "30", ok=False)
        self.cli(*args, "--include", "skill", ok=False)
        self.cli("ask", "video/audio", "--include", "video/editing", ok=False)

    def test_distinct_rule_origins(self):
        for i in ["one", "two"]:
            folder = self.base / i
            folder.mkdir()
            (folder / "SKILL.md").write_text(
                "# Task\nUse " + i + "\n## Required\n[Rule](rule.md)"
            )
            (folder / "rule.md").write_text("Preserve data")
        out = self.cli("ask", "one", "--include", "two", "--include", "one")
        self.assertEqual(out.count("Preserve data"), 2)
        self.assertEqual(out.count("Use one"), 1)

    def test_choices_for_ambiguous_query(self):
        (self.skill / "SKILL.md").write_text("[A](a.md)\n[B](b.md)")
        for name in ("a", "b"):
            (self.skill / (name + ".md")).write_text("# Fix audio\nCheck track " + name)
        out = self.cli("ask", "skill", "--find", "fix audio")
        self.assertEqual(out.splitlines(), ["evo ask skill a", "evo ask skill b"])

    def test_generated_skill_evolves(self):
        lesson = "Retain punctuation when uppercasing."
        cases = [
            {"input": x, "output": x.upper(), "lesson": lesson} for x in ("a!", "b?")
        ]
        patch = self.cli(
            "learn",
            "skill",
            "--draft",
            "upper",
            data={
                "trigger": "Capitalize",
                "procedure": "Convert to uppercase.",
                "cases": cases,
            },
        )
        self.apply(patch)
        entry = self.skill / "upper/SKILL.md"
        stable = entry.read_bytes()
        for case in cases:
            self.cli("verify", "skill/upper", "--trust", data=case, ok=False)
            ok = self.cli(
                "verify",
                "skill/upper",
                "--trust",
                data={k: case[k] for k in ("input", "output")},
            )
        key = ok.split()[-1]
        self.assertIn(lesson, self.cli("ask", "skill", "--find", "uppercase"))
        self.assertIn(lesson, self.cli("ask", "skill", "--include", "skill/upper"))
        self.assertIn(lesson, self.cli("learn", "skill/upper", "--propose", key))
        self.assertEqual(entry.read_bytes(), stable)
        self.cli("learn", "skill/upper", "--reject", key)
        self.assertNotIn(lesson, self.cli("ask", "skill/upper"))

    def test_new_skill(self):
        example = {"input": "x", "output": "X"}
        patch = self.cli(
            "learn",
            "skill",
            "--draft",
            "upper",
            data={
                "trigger": "Capitalize",
                "procedure": "Use uppercase letters.",
                "cases": [example],
            },
        )
        self.assertFalse((self.skill / "upper").exists())
        self.apply(patch)
        self.assertEqual(
            self.cli("ask", "skill", "upper"), self.cli("ask", "skill/upper")
        )
        self.cli("verify", "skill/upper", "--trust", data=example)
        self.cli(
            "verify",
            "skill/upper",
            "--trust",
            data={"input": "x", "output": "x"},
            ok=False,
        )


if __name__ == "__main__":
    unittest.main(verbosity=2)

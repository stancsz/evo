"""Import and wiring checks for the Student subskill of Lite Skill.

The subskill files are pinned to the agents-md source commit, so this test
proves the import is byte-exact, that the parent skill reaches it with
relative paths only and that the Student evidence routes still resolve.
"""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

SKILL = Path(__file__).resolve().parents[1]
REPO = SKILL.parents[1]
PARENT = REPO / "skills" / "lite-skill"
SOURCE_SHA = "fc46edef71779a14fa6f79534de66f12cc5cc417"
PINNED = {
    "SKILL.md": "c6a86583cd5a632cb1f6e8b01a14ec9527a1bc238ed1dd835247e0915cc65151",
    "knowledge/index.md": "ee9f793914f2a5e7a560e2d13a7a665d828a20b90a8cb06e938a28571d5d7dd9",
    "lite-skill.yaml": "4d80afb3e2005e1da9ca381c957f599d4abff8a8af79776a8d7e6f481f621485",
    "memory.py": "bf0d2deaa8b91a1953d999101e436de6935af9d2e24a90b1c3858a52165f02e2",
    "transfer.py": "f1deb267bb8d83b0658ff0a83d075bcf7d04b012be1a04e14838ca038a676aa4",
}


class StudentImportTest(unittest.TestCase):
    def test_the_five_tracked_files_are_imported_byte_exact(self):
        for name, expected in PINNED.items():
            data = (SKILL / name).read_bytes()
            self.assertEqual(hashlib.sha256(data).hexdigest(), expected, name)

    def test_the_student_manifest_pins_the_same_digests(self):
        manifest = (SKILL / "lite-skill.yaml").read_text(encoding="utf-8")
        self.assertIn("name: student", manifest)
        for name, expected in PINNED.items():
            if name == "lite-skill.yaml":
                continue
            self.assertIn(expected, manifest, name)
        for name in ("transfer.py", "SKILL.md", "knowledge/index.md", "memory.py"):
            self.assertIn(name, manifest)

    def test_the_skill_text_keeps_the_direct_request_and_exhaustion_rules(self):
        text = (SKILL / "SKILL.md").read_text(encoding="utf-8")
        self.assertIn("direct `@student`, `/student` or `$student` request", text)
        self.assertIn("demonstrated exhaustion", text)

    def test_the_parent_skill_reaches_student_with_relative_paths(self):
        parent = (PARENT / "SKILL.md").read_text(encoding="utf-8")
        self.assertIn("../student/SKILL.md", parent)
        self.assertIn("../student/knowledge/index.md", parent)
        self.assertNotIn("C:/", parent)
        self.assertNotIn("C:\\", parent)
        self.assertNotIn("/home/", parent)

    def test_the_parent_manifest_declares_no_student_file(self):
        """A parent-only install must not carry a second skill or a foreign file."""
        manifest = (PARENT / "lite-skill.yaml").read_text(encoding="utf-8")
        files = manifest.split("files:", 1)[1].split("preflight:", 1)[0]
        self.assertNotIn("student", files)
        self.assertNotIn("..", files)


@unittest.skipUnless(shutil.which("lite-skill"), "needs local CLI")
class StudentRoutesTest(unittest.TestCase):
    def test_student_routes(self):
        with tempfile.TemporaryDirectory() as folder:
            env = dict(os.environ, LITE_SKILL_HOME=folder)
            for topic, fragments in {
                "recover": ["every viable authorized alternative", "resume condition",
                            "Reject mismatches"],
                "teacher": ["teacher subagent", "original student", "one writer",
                            "never spawns children"],
                "remember": ["record --lesson", "student otel REF", "list --tag",
                             "Concept ID"],
                "practice": ["fresh isolated unaided variation", "signed approval"],
            }.items():
                with self.subTest(topic=topic):
                    result = subprocess.check_output(
                        ["lite-skill", "run", str(SKILL), "--evidence", topic],
                        timeout=30, env=env)
                    evidence = json.loads(result)["evidence"]
                    for term in fragments:
                        self.assertIn(term, evidence)


if __name__ == "__main__":
    unittest.main()

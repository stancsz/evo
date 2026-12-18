"""Isolated bridge check: the real Student helper against this runtime.

The helper is the Student transfer index imported from agents-md into
skills/student. This check never installs anything, never signs real data and
never touches production fixtures. It builds the local CLI, qualifies one
student inside a private scratch store and then asks the helper for a route.
"""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
INREPO = ROOT / "skills" / "student" / "transfer.py"
SIBLING = ROOT.parent / "agents-md" / "managed" / "codex" / "skills" / "student" / "transfer.py"
HELPER = INREPO if INREPO.exists() else SIBLING
MASTER = "gpt-6.3-astra"


def sha(text):
    return hashlib.sha256(text.encode()).hexdigest()


@unittest.skipUnless(HELPER.exists(), "needs the imported Student helper")
@unittest.skipUnless(shutil.which("go"), "needs Go")
class StudentBridgeTest(unittest.TestCase):
    lab = None
    scope = None
    env = None
    project = None

    @classmethod
    def setUpClass(cls):
        cls.lab = Path(tempfile.mkdtemp(prefix="lite-skill-student-lab-"))
        home = cls.lab / "home"
        cls.project = cls.lab / "project"
        home.mkdir()
        cls.project.mkdir()
        binary = cls.lab / "bin" / ("lite-skill.exe" if os.name == "nt" else "lite-skill")
        binary.parent.mkdir()
        build = subprocess.run(["go", "build", "-o", str(binary), "./cmd/lite-skill"],
                                cwd=ROOT, capture_output=True, encoding="utf-8", timeout=300)
        if build.returncode:
            raise unittest.SkipTest("cannot build the local CLI")
        go_test = subprocess.run(["go", "test", "./internal/transfer", "-run",
                                   "TestStudentEcosystemIntegration", "-count=1"],
                                  cwd=ROOT, capture_output=True, encoding="utf-8", timeout=600,
                                  env=dict(os.environ, LITE_SKILL_ECOSYSTEM_LAB=str(cls.lab)))
        if go_test.returncode:
            raise AssertionError("integration check failed: " + go_test.stdout + go_test.stderr)
        cls.scope = json.loads((cls.lab / "scope.json").read_text(encoding="utf-8"))
        cls.env = dict(os.environ, HOME=str(home), USERPROFILE=str(home),
                       LITE_SKILL_HOME=str(home / "state"),
                       PATH=str(binary.parent) + os.pathsep + os.environ["PATH"])

    @classmethod
    def tearDownClass(cls):
        if cls.lab and cls.lab.exists():
            shutil.rmtree(cls.lab, ignore_errors=True)

    def helper(self, action, payload):
        result = subprocess.run([sys.executable, "-I", "-B", str(HELPER), action],
                                input=json.dumps(payload), cwd=self.project, env=self.env,
                                capture_output=True, encoding="utf-8", timeout=120)
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(result.stdout)

    def route(self, **extra):
        payload = {"Skill": self.scope["Skill"], "Environment": self.scope["Environment"],
                   "Mode": "repeat", "Effort": self.scope["Effort"]}
        payload.update(extra)
        return self.helper("route", payload)

    def test_astra_demonstrates_new_and_taste_work(self):
        base = {"Skill": self.scope["Skill"], "Environment": self.scope["Environment"],
                "Effort": self.scope["Effort"]}
        new = self.helper("route", dict(base, Mode="new"))
        self.assertEqual(new["next"], "demonstrate")
        self.assertEqual(new["model"], MASTER)
        self.assertFalse(new["contrast"])
        taste = self.helper("route", dict(base, Mode="taste"))
        self.assertEqual(taste["next"], "demonstrate")
        self.assertTrue(taste["contrast"])

    def test_qualified_student_runs_independently_after_astra_grades(self):
        first = self.route()
        self.assertEqual(first["eligible"], [])
        self.assertEqual(first["next"], "demonstrate")
        event = {"Skill": self.scope["Skill"], "Environment": self.scope["Environment"],
                 "Model": self.scope["Model"], "Effort": self.scope["Effort"],
                 "Version": self.scope["Version"], "Digest": self.scope["Digest"],
                 "Run": sha("run-1"), "Review": sha("review-1"), "Stage": "independent",
                 "Outcome": "pass", "Lesson": "lesson-1", "Reviewer": MASTER, "Tokens": 120}
        self.helper("record", event)
        index = self.lab / "home" / ".lite-skill" / "student-index"
        self.assertTrue(index.exists(), "helper index must stay inside the isolated home")
        routed = self.route()
        self.assertEqual(routed["next"], "independent")
        self.assertEqual(routed["model"], self.scope["Model"])
        self.assertEqual(routed["digest"], self.scope["Digest"])

    def test_scope_mismatch_never_leaks_a_release(self):
        other = self.route(Environment="other-environment")
        self.assertEqual(other["eligible"], [])
        self.assertEqual(other["next"], "demonstrate")

    def test_repeated_failure_returns_to_astra_for_grade_and_reteach(self):
        for index in (2, 3):
            event = {"Skill": self.scope["Skill"], "Environment": self.scope["Environment"],
                     "Model": self.scope["Model"], "Effort": self.scope["Effort"],
                     "Version": self.scope["Version"], "Digest": self.scope["Digest"],
                     "Run": sha("run-%d" % index), "Review": sha("review-%d" % index),
                     "Stage": "independent", "Outcome": "fail", "Lesson": "lesson-1",
                     "Reviewer": MASTER, "Tokens": 130}
            self.helper("record", event)
        repaired = self.route()
        self.assertEqual(repaired["next"], "check")
        self.assertEqual(repaired["reason"], "repeated_mistake")
        self.assertEqual(repaired["reviewer"], MASTER)
        self.assertFalse(repaired["dispatch"])


if __name__ == "__main__":
    unittest.main()
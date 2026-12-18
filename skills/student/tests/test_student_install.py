"""Isolated installation and rollback smoke for the Student subskill.

The check installs the pinned subskill into a private home, keeps an
unmanaged file and an earlier qualification record, rolls the installation
back and refuses a changed digest. It never touches a real host directory.
"""
import hashlib
import json
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import unittest

SKILL = Path(__file__).resolve().parents[1]
REPO = SKILL.parents[1]
INSTALLER = REPO / "scripts" / "install_student_subskill.py"
PINNED = {
    "SKILL.md": "c6a86583cd5a632cb1f6e8b01a14ec9527a1bc238ed1dd835247e0915cc65151",
    "knowledge/index.md": "ee9f793914f2a5e7a560e2d13a7a665d828a20b90a8cb06e938a28571d5d7dd9",
    "lite-skill.yaml": "4d80afb3e2005e1da9ca381c957f599d4abff8a8af79776a8d7e6f481f621485",
    "memory.py": "bf0d2deaa8b91a1953d999101e436de6935af9d2e24a90b1c3858a52165f02e2",
    "transfer.py": "f1deb267bb8d83b0658ff0a83d075bcf7d04b012be1a04e14838ca038a676aa4",
}
DIGEST = "a" * 64
DIGEST_B = "b" * 64
LUNA = "gpt-6-luna"
TERRA = "gpt-6.1-terra"
MASTER = "gpt-6.3-astra"
FAKE_CLI = """import json, os, sys
sys.stdin.read()
print(json.dumps({"version": os.environ.get("FAKE_VERSION", "v1"),
                  "digest": os.environ["FAKE_DIGEST"],
                  "instruction": "signed instruction", "review_due": None}))
"""


def sha(text):
    return hashlib.sha256(text.encode()).hexdigest()


class StudentInstallSmoke(unittest.TestCase):
    def setUp(self):
        self.work = tempfile.TemporaryDirectory()
        self.addCleanup(self.work.cleanup)
        self.base = Path(self.work.name)
        self.home = self.base / "home"
        self.project = self.base / "project"
        self.staged = self.base / "staged"
        self.home.mkdir()
        self.project.mkdir()
        self.fake = self.base / "fake_cli.py"
        self.fake.write_text(FAKE_CLI, encoding="utf-8")
        self.env = dict(os.environ, HOME=str(self.home), USERPROFILE=str(self.home))
        self.env.pop("PYTHONPATH", None)
        self.env["LITE_SKILL_BIN"] = str(self.fake)
        self.env["FAKE_DIGEST"] = DIGEST

    def install(self, source=SKILL, apply=True):
        command = [sys.executable, "-B", str(INSTALLER), "--source", str(source),
                   "--staged", str(self.staged), "--home", str(self.home)]
        if apply:
            command.append("--apply")
        return subprocess.run(command, capture_output=True, encoding="utf-8",
                              timeout=120, env=self.env)

    def rollback(self):
        return subprocess.run([sys.executable, "-B", str(INSTALLER), "--staged", str(self.staged),
                               "--home", str(self.home), "--rollback", str(self.staged / "backups")],
                              capture_output=True, encoding="utf-8", timeout=120, env=self.env)

    def helper(self, action, data):
        """Run the installed helper with the private home and the signed release."""
        result = subprocess.run([sys.executable, "-I", "-B",
                                  str(self.home / ".codex/skills/student/transfer.py"), action],
                                 input=json.dumps(data), cwd=str(self.project), env=self.env,
                                 capture_output=True, encoding="utf-8", timeout=60)
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(result.stdout)

    def qualify_once(self):
        """Create and qualify one student so the private store holds real history."""
        self.helper("register", {"Skill": "ui-layout", "Environment": "web-v1"})
        lesson = {"Skill": "ui-layout", "Environment": "web-v1", "Family": "spacing",
                  "Problem": "loose spacing", "Cause": "missing spacing token",
                  "Method": "apply the spacing token", "Boundary": "only for spacing",
                  "Evidence": "demo check passed", "Scope": "ui-layout,spacing",
                  "Reviewer": MASTER, "Review": sha("astra-review"), "Author": MASTER,
                  "Variant": "demo-a"}
        ref = self.helper("capture", lesson)["Ref"]
        for stage, model, variant in (("independent", LUNA, "demo-a"),
                                      ("instructor", LUNA, "demo-a")):
            self.helper("record", {"Skill": "ui-layout", "Environment": "web-v1",
                                   "Model": model, "Effort": "high", "Version": "v1",
                                   "Digest": DIGEST, "Run": sha(stage), "Review": sha("review"),
                                   "Stage": stage, "Outcome": "pass", "Lesson": ref,
                                   "Reviewer": MASTER, "Variant": variant})
        self.helper("promote", {"Skill": "ui-layout", "Environment": "web-v1",
                                "Learner": TERRA, "Ref": ref, "Criterion": "spacing token present", "Evidence": sha("check")})
        self.helper("record", {"Skill": "ui-layout", "Environment": "web-v1", "Model": TERRA,
                               "Effort": "high", "Version": "v1", "Digest": DIGEST,
                               "Run": sha("replay"), "Review": sha("review"), "Stage": "independent",
                               "Outcome": "pass", "Lesson": ref, "Reviewer": MASTER,
                               "Variant": "demo-b"})
        qualified = self.helper("qualify", {"Skill": "ui-layout", "Environment": "web-v1",
                                            "Learner": TERRA, "Ref": ref, "Variant": "demo-b",
                                            "Version": "v1", "Digest": DIGEST})
        self.assertTrue(qualified["qualified"], qualified)
        return ref

    def history(self):
        """Read the private qualification history the helper keeps in the home."""
        store = self.home / ".lite-skill" / "student-index"
        stores = sorted(store.glob("*.sqlite3"))
        self.assertEqual(len(stores), 1, stores)
        db = sqlite3.connect(stores[0])
        try:
            return db.execute("SELECT capability,learner,ref FROM graduates").fetchall()
        finally:
            db.close()

    def test_install_rollback_and_refusals_are_isolated(self):
        dry = self.install(apply=False)
        self.assertEqual(dry.returncode, 0, dry.stderr)
        self.assertFalse((self.home / ".codex/skills/student/SKILL.md").exists())
        plan = json.loads((self.staged / "student-subskill-plan.json").read_text(encoding="utf-8"))
        self.assertFalse(plan["applied"])
        self.assertEqual(len(plan["files"]), 5)

        applied = self.install()
        self.assertEqual(applied.returncode, 0, applied.stderr)
        installed = self.home / ".codex/skills/student"
        for name, expected in PINNED.items():
            actual = hashlib.sha256((installed / name).read_bytes()).hexdigest()
            self.assertEqual(actual, expected, name)

        unmanaged = installed / "notes.md"
        unmanaged.write_text("unmanaged local note", encoding="utf-8")
        ref = self.qualify_once()
        history = self.history()
        self.assertEqual(history, [("ui-layout@web-v1", TERRA, ref)])

        upgraded = self.install()
        self.assertEqual(upgraded.returncode, 0, upgraded.stderr)
        self.assertEqual(unmanaged.read_text(encoding="utf-8"), "unmanaged local note")
        self.assertEqual(self.history(), history)

        restored = self.rollback()
        self.assertEqual(restored.returncode, 0, restored.stderr)
        self.assertEqual(unmanaged.read_text(encoding="utf-8"), "unmanaged local note")
        self.assertEqual(self.history(), history)
        for name, expected in PINNED.items():
            actual = hashlib.sha256((installed / name).read_bytes()).hexdigest()
            self.assertEqual(actual, expected, name)

        drifted = self.base / "drifted"
        shutil.copytree(SKILL, drifted)
        (drifted / "SKILL.md").write_bytes((drifted / "SKILL.md").read_bytes() + b"\nchanged\n")
        refused = self.install(source=drifted)
        self.assertEqual(refused.returncode, 1)
        self.assertIn("changed digest", refused.stdout)

        self.env["FAKE_DIGEST"] = DIGEST_B
        changed = self.helper("qualify", {"Skill": "ui-layout", "Environment": "web-v1",
                                          "Learner": TERRA, "Ref": ref, "Variant": "demo-c",
                                          "Version": "v1", "Digest": DIGEST_B})
        self.assertFalse(changed["qualified"])
        self.assertIn(changed["reason"], ("no_unseen_replay", "replay_release_mismatch",
                                           "release_mismatch"))
        self.assertEqual(self.history(), history)


if __name__ == "__main__":
    unittest.main()

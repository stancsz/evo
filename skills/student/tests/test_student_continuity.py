"""Student continuity integration across the legacy and the installed route.

The check drives the real Student helper: the legacy agents-md implementation
writes a record into a synthetic disposable store, the Lite Skill installed
Student reads that record and writes its own, the install is rolled back to
the legacy route and the legacy route resumes both records and appends a
third without loss. Every step fails on an unexpected write and no real home,
configuration or personal record is touched.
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
from unittest import mock

SKILL = Path(__file__).resolve().parents[1]
REPO = SKILL.parents[1]
INSTALLER = REPO / "scripts" / "install_student_subskill.py"
AGENTS_MD = "fc46edef71779a14fa6f79534de66f12cc5cc417"
AGENTS_MD_PATH = "managed/codex/skills/student"
PINNED = {
    "SKILL.md": "c6a86583cd5a632cb1f6e8b01a14ec9527a1bc238ed1dd835247e0915cc65151",
    "knowledge/index.md": "ee9f793914f2a5e7a560e2d13a7a665d828a20b90a8cb06e938a28571d5d7dd9",
    "lite-skill.yaml": "4d80afb3e2005e1da9ca381c957f599d4abff8a8af79776a8d7e6f481f621485",
    "memory.py": "bf0d2deaa8b91a1953d999101e436de6935af9d2e24a90b1c3858a52165f02e2",
    "transfer.py": "f1deb267bb8d83b0658ff0a83d075bcf7d04b012be1a04e14838ca038a676aa4",
}
LEGACY_PINNED = {
    "SKILL.md": "c6a86583cd5a632cb1f6e8b01a14ec9527a1bc238ed1dd835247e0915cc65151",
    "knowledge/index.md": "796a67aa207c63ef64646885a9a8d6be9f01084404c02f610da7ddf1d8bad84b",
    "lite-skill.yaml": "22c16b4e7f3be2d181b7416b396f55c2831b2005bd564a8a7797a69c43a27d78",
    "memory.py": "bf0d2deaa8b91a1953d999101e436de6935af9d2e24a90b1c3858a52165f02e2",
    "transfer.py": "f1deb267bb8d83b0658ff0a83d075bcf7d04b012be1a04e14838ca038a676aa4",
}
LAYOUTS = (".codex/skills/student", ".agents/skills/student")
MASTER = "gpt-6.3-astra"
LUNA = "gpt-6-luna"
SKILL_ID = "continuity-check"
ENVIRONMENT = "synthetic-v1"
DIGEST = "a" * 64


def sha(text):
    return hashlib.sha256(text.encode()).hexdigest()


def digest_of(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def tree(root):
    """Snapshot every file below a root so unexpected writes become visible."""
    out = {}
    for path in sorted(Path(root).rglob("*")):
        if path.is_file():
            out[path.relative_to(root).as_posix()] = digest_of(path)
    return out


class StudentContinuity(unittest.TestCase):
    """Prove one private record store survives a change of Student route."""

    # -- sources -----------------------------------------------------------
    def agents_md_source(self, base):
        """Load the pinned legacy implementation from env or sibling checkout only."""
        configured = os.environ.get("AGENTS_MD_REPO")
        repo = Path(configured) if configured else REPO.parent / "agents-md"
        if not repo.is_dir():
            raise RuntimeError(
                "Pinned agents-md source is required: set AGENTS_MD_REPO or place an agents-md checkout beside lite-skill"
            )
        revision = subprocess.run(["git", "-C", str(repo), "rev-parse", "--verify", AGENTS_MD + "^{commit}"],
                                  capture_output=True, text=True, timeout=60)
        if revision.returncode or revision.stdout.strip() != AGENTS_MD:
            raise RuntimeError(f"agents-md checkout does not contain pinned revision {AGENTS_MD}: {repo}")
        source = base / "legacy-source"
        for name in LEGACY_PINNED:
            proc = subprocess.run(["git", "-C", str(repo), "show",
                                   AGENTS_MD + ":" + AGENTS_MD_PATH + "/" + name],
                                  capture_output=True, timeout=60)
            if proc.returncode:
                raise RuntimeError(f"pinned agents-md source is missing {name}: {repo}")
            target = source / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(proc.stdout)
            self.assertEqual(digest_of(target), LEGACY_PINNED[name], "agents-md " + name)
        return source

    def test_rejects_wrong_legacy_source_path(self):
        with tempfile.TemporaryDirectory(prefix="student-wrong-source-") as folder:
            with mock.patch.dict(os.environ, {"AGENTS_MD_REPO": folder}):
                with self.assertRaisesRegex(RuntimeError, "does not contain pinned revision"):
                    self.agents_md_source(Path(folder) / "work")

    # -- routes ------------------------------------------------------------
    def install_legacy(self, home, source, destination):
        """Place the agents-md Student files the way its installer does."""
        target = home / destination
        for name in LEGACY_PINNED:
            path = target / name
            path.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / name, path)
        return target

    def install_successor(self, env, staged, home, destination):
        """Install the Lite Skill Student with the compatibility installer."""
        command = [sys.executable, "-B", str(INSTALLER), "--source", str(SKILL),
                   "--staged", str(staged), "--home", str(home),
                   "--destination", destination, "--apply"]
        result = subprocess.run(command, capture_output=True, encoding="utf-8",
                                timeout=120, env=env)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return json.loads(result.stdout)

    def assert_install_receipt(self, receipt, destination):
        self.assertIs(receipt.get("applied"), True, receipt)
        self.assertEqual(Path(receipt["destination"]).resolve(), destination.resolve())
        self.assertEqual(receipt.get("source_sha"), AGENTS_MD)

    def test_noop_or_wrong_destination_receipt_is_rejected(self):
        target = Path("synthetic-home/.agents/skills/student")
        with self.assertRaises(AssertionError):
            self.assert_install_receipt(
                {"applied": False, "destination": str(target), "source_sha": AGENTS_MD}, target)
        with self.assertRaises(AssertionError):
            self.assert_install_receipt(
                {"applied": True, "destination": "synthetic-home/.codex/skills/student",
                 "source_sha": AGENTS_MD}, target)

    def rollback_successor(self, env, staged, home, destination):
        command = [sys.executable, "-B", str(INSTALLER), "--staged", str(staged),
                   "--home", str(home), "--destination", destination,
                   "--rollback", str(staged / "backups")]
        result = subprocess.run(command, capture_output=True, encoding="utf-8",
                                timeout=120, env=env)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return json.loads(result.stdout)

    def helper(self, env, project, route, action, data):
        """Run one Student route against the synthetic store."""
        result = subprocess.run([sys.executable, "-I", "-B", str(route / "transfer.py"), action],
                                input=json.dumps(data), cwd=str(project), env=env,
                                capture_output=True, encoding="utf-8", timeout=60)
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(result.stdout)

    # -- records -----------------------------------------------------------
    def write_record(self, env, project, route, marker):
        """Write one recognizable lesson and attempt through a single route."""
        self.helper(env, project, route, "register",
                    {"Skill": SKILL_ID, "Environment": ENVIRONMENT})
        lesson = {"Skill": SKILL_ID, "Environment": ENVIRONMENT, "Family": "continuity",
                  "Problem": "continuity record " + marker, "Cause": "route change",
                  "Method": "keep one private store", "Boundary": "synthetic store only",
                  "Evidence": "continuity check " + marker, "Scope": SKILL_ID + ",continuity",
                  "Reviewer": MASTER, "Review": sha("review-" + marker),
                  "Author": MASTER, "Variant": marker}
        ref = self.helper(env, project, route, "capture", lesson)["Ref"]
        self.helper(env, project, route, "record",
                    {"Skill": SKILL_ID, "Environment": ENVIRONMENT,
                     "Model": LUNA, "Effort": "high", "Version": "v1",
                     "Digest": DIGEST, "Run": sha("run-" + marker),
                     "Review": sha("review-" + marker), "Stage": "independent",
                     "Outcome": "pass", "Lesson": ref, "Reviewer": MASTER,
                     "Variant": marker})
        return ref

    def history(self, env, project, route):
        rows = self.helper(env, project, route, "history",
                            {"Skill": SKILL_ID, "Environment": ENVIRONMENT})["latest"]
        return {row["Variant"]: row for row in rows}

    # -- store -------------------------------------------------------------
    def stores(self, home):
        return sorted((home / ".lite-skill" / "student-index").glob("*.sqlite3"))

    def assert_single_writer(self, home):
        """One writer keeps one store, so no route forks the record history."""
        stores = self.stores(home)
        self.assertEqual(len(stores), 1, stores)

    def assert_no_unexpected_writes(self, base, before, *destinations):
        """Fail on any write that the scenario did not plan for."""
        allowed = ["home/.lite-skill/student-index/", "staged/", "legacy-source/"]
        for destination in destinations:
            allowed.append("home/" + destination + "/")
        current = tree(base)
        changed = {name for name in set(current) | set(before)
                   if current.get(name) != before.get(name)}
        unexpected = sorted(name for name in changed
                            if not any(name.startswith(prefix) for prefix in allowed))
        self.assertEqual(unexpected, [], "unexpected writes: " + str(unexpected))

    def assert_store_rows(self, home, markers):
        db = sqlite3.connect(self.stores(home)[0])
        try:
            bodies = [json.loads(row[0]) for row in
                      db.execute("SELECT body FROM events ORDER BY rowid")]
            lessons = [json.loads(row[0]) for row in
                       db.execute("SELECT body FROM lessons ORDER BY rowid")]
        finally:
            db.close()
        self.assertEqual([row["Variant"] for row in bodies], markers)
        self.assertEqual(len(lessons), len(markers))
        problems = [row["Problem"] for row in lessons]
        self.assertEqual(problems, ["continuity record " + marker for marker in markers])
        return bodies, lessons

    # -- scenarios ---------------------------------------------------------
    def test_continuity_in_each_host_layout(self):
        for destination in LAYOUTS:
            with self.subTest(layout=destination):
                self.run_scenario(destination, destination)

    def test_continuity_across_host_layouts(self):
        self.run_scenario(LAYOUTS[0], LAYOUTS[1])

    def run_scenario(self, legacy_destination, successor_destination):
        """Legacy write, successor read and write, rollback, legacy resume."""
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        base = Path(work.name)
        home = base / "home"
        project = base / "project"
        staged = base / "staged"
        home.mkdir()
        project.mkdir()
        env = dict(os.environ, HOME=str(home), USERPROFILE=str(home))
        env.pop("PYTHONPATH", None)
        env.pop("LITE_SKILL_BIN", None)
        before = tree(base)

        legacy = self.install_legacy(home, self.agents_md_source(base), legacy_destination)
        self.assertEqual(legacy, home / legacy_destination)
        self.assertEqual((legacy / "transfer.py").resolve(), (home / legacy_destination / "transfer.py").resolve())
        legacy_ref = self.write_record(env, project, legacy, "legacy-marker")
        self.assert_single_writer(home)
        self.assert_no_unexpected_writes(base, before, legacy_destination, successor_destination)

        legacy_isolated = staged / "isolated-legacy-route"
        cross_layout = legacy_destination != successor_destination
        if cross_layout:
            staged.mkdir(parents=True, exist_ok=True)
            legacy.rename(legacy_isolated)
            self.assertFalse(legacy.exists())

        receipt = self.install_successor(env, staged, home, successor_destination)
        successor = home / successor_destination
        self.assert_install_receipt(receipt, successor)
        self.assertTrue((successor / "transfer.py").is_file())
        for name, expected in PINNED.items():
            self.assertEqual(digest_of(successor / name), expected, name)

        seen = self.history(env, project, successor)
        self.assertIn("legacy-marker", seen)
        self.assertEqual(seen["legacy-marker"]["Lesson"], legacy_ref)
        successor_ref = self.write_record(env, project, successor, "successor-marker")
        self.assert_single_writer(home)

        self.rollback_successor(env, staged, home, successor_destination)
        if cross_layout:
            self.assertEqual(tree(successor), {}, "rollback must remove successor files")
            self.assertTrue(legacy_isolated.is_dir())
            legacy_isolated.rename(legacy)
        else:
            self.assertTrue(successor.is_dir(), "same-layout rollback must restore the legacy route")
        self.assertTrue(legacy.is_dir(), "rollback must restore the legacy route")
        for name in LEGACY_PINNED:
            self.assertEqual(digest_of(legacy / name), LEGACY_PINNED[name], name)

        resumed = self.history(env, project, legacy)
        self.assertIn("legacy-marker", resumed)
        self.assertIn("successor-marker", resumed)
        self.assertEqual(resumed["legacy-marker"]["Lesson"], legacy_ref)
        self.assertEqual(resumed["successor-marker"]["Lesson"], successor_ref)
        rollback_ref = self.write_record(env, project, legacy, "rollback-marker")

        final = self.history(env, project, legacy)
        self.assertEqual(sorted(final), ["legacy-marker", "rollback-marker",
                                         "successor-marker"])
        self.assertEqual(final["legacy-marker"]["Lesson"], legacy_ref)
        self.assertEqual(final["successor-marker"]["Lesson"], successor_ref)
        self.assertEqual(final["rollback-marker"]["Lesson"], rollback_ref)
        self.assert_single_writer(home)
        self.assert_store_rows(home, ["legacy-marker", "successor-marker", "rollback-marker"])
        self.assert_no_unexpected_writes(base, before, legacy_destination, successor_destination)


if __name__ == "__main__":
    unittest.main()

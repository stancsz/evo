"""Focused checks for the ranked Student lesson requirements."""

import hashlib
import importlib.util
import json
import os
from datetime import datetime, timezone
from pathlib import Path
import sqlite3
import struct
import subprocess
import sys
import tempfile
import unittest
import zlib

SKILL = Path(__file__).resolve().parents[1]
TRANSFER = SKILL / "transfer.py"

spec = importlib.util.spec_from_file_location("student_lessons_transfer", TRANSFER)
transfer = importlib.util.module_from_spec(spec)
spec.loader.exec_module(transfer)

LUNA = "gpt-6-luna"
TERRA = "gpt-6.1-terra"
DIGEST = "a" * 64
DIGEST_B = "b" * 64
REVIEW = hashlib.sha256(b"astra-review").hexdigest()


def sha(text):
    return hashlib.sha256(text.encode()).hexdigest()


def png_bytes(color):
    """One real PNG image so artifact references point at actual visual files."""
    def chunk(tag, data):
        body = tag + data
        return struct.pack(">I", len(data)) + body + struct.pack(">I", zlib.crc32(body) & 0xffffffff)
    header = struct.pack(">IIBBBBB", 1, 1, 8, 2, 0, 0, 0)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
            + chunk(b"IDAT", zlib.compress(b"\x00" + bytes(color))) + chunk(b"IEND", b""))


def write_visual(project, name, color):
    content = png_bytes(color)
    (project / name).write_bytes(content)
    return {"Path": name, "Hash": hashlib.sha256(content).hexdigest()}


def release(digest=DIGEST, version="v1"):
    return {"version": version, "digest": digest, "instruction": "signed instruction",
            "review_due": None}


def event(stage="independent", outcome="pass", model=LUNA, lesson="lesson-1", variant=None,
          digest=DIGEST, version="v1", run="r", review="v"):
    data = {"Skill": "ui-layout", "Environment": "web-v1", "Model": model, "Effort": "high",
            "Version": version, "Digest": digest, "Run": sha(run), "Review": sha(review),
            "Stage": stage, "Outcome": outcome, "Lesson": lesson, "Reviewer": transfer.MASTER}
    if variant:
        data["Variant"] = variant
    return data


class StudentLessonsTest(unittest.TestCase):
    def setUp(self):
        self.work = tempfile.TemporaryDirectory()
        self.project = Path(self.work.name)
        self.addCleanup(self.work.cleanup)
        self.db = sqlite3.connect(":memory:")
        transfer.ensure_tables(self.db)
        self.original = transfer.active
        self.releases = {}
        transfer.active = lambda scope: self.releases.get(scope["Model"])
        self.addCleanup(self.restore)
        self.call("register", Skill="ui-layout", Environment="web-v1")

    def restore(self):
        transfer.active = self.original
        self.db.close()

    def call(self, action, **data):
        return transfer.handle(self.db, action, data, str(self.project))

    def lesson(self, **extra):
        data = {"Skill": "ui-layout", "Environment": "web-v1", "Family": "spacing",
                "Problem": "loose spacing", "Cause": "missing spacing token",
                "Method": "apply the spacing token", "Boundary": "only for spacing",
                "Evidence": "demo check passed", "Scope": "ui-layout,spacing",
                "Reviewer": transfer.MASTER, "Review": REVIEW, "Author": transfer.MASTER,
                "Variant": "demo-a"}
        data.update(extra)
        return data

    def capture(self, **extra):
        return self.call("capture", **self.lesson(**extra))

    def artifacts(self):
        return {"PositiveArtifact": write_visual(self.project, "hero.png", (10, 90, 160)),
                "NegativeArtifact": write_visual(self.project, "cramped.png", (200, 60, 60))}

    def test_taste_pairs_verified_project_local_visual_artifacts(self):
        good = self.artifacts()
        captured = self.capture(Taste=True, Positive="aligned baseline", Negative="cramped hero", **good)
        found = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertEqual(found["Artifacts"]["Positive"]["Hash"], good["PositiveArtifact"]["Hash"])
        self.assertEqual(found["Artifacts"]["Negative"]["Path"], "cramped.png")
        self.assertEqual(len(captured["Ref"]), 64)

    def test_taste_refuses_drift_escape_remote_and_missing_artifacts(self):
        good = self.artifacts()
        drifted = {"Path": good["PositiveArtifact"]["Path"], "Hash": sha("other")}
        with self.assertRaises(ValueError):
            self.capture(Taste=True, Positive="a", Negative="b",
                         PositiveArtifact=drifted, NegativeArtifact=good["NegativeArtifact"])
        (self.project / "outside.png").write_bytes(png_bytes((1, 2, 3)))
        outside = {"Path": "../outside.png", "Hash": sha("outside")}
        with self.assertRaises(ValueError):
            self.capture(Taste=True, Positive="a", Negative="b",
                         PositiveArtifact=outside, NegativeArtifact=good["NegativeArtifact"])
        remote = {"Path": "https://example.com/hero.png", "Hash": good["PositiveArtifact"]["Hash"]}
        with self.assertRaises(ValueError):
            self.capture(Taste=True, Positive="a", Negative="b",
                         PositiveArtifact=remote, NegativeArtifact=good["NegativeArtifact"])
        missing = {"Path": "absent.png", "Hash": sha("absent")}
        with self.assertRaises(ValueError):
            self.capture(Taste=True, Positive="a", Negative="b",
                         PositiveArtifact=missing, NegativeArtifact=good["NegativeArtifact"])
        (self.project / "notes.txt").write_text("not a visual artifact", encoding="utf-8")
        plain = {"Path": "notes.txt", "Hash": sha("not a visual artifact")}
        with self.assertRaises(ValueError):
            self.capture(Taste=True, Positive="a", Negative="b",
                         PositiveArtifact=plain, NegativeArtifact=good["NegativeArtifact"])

    def test_taste_without_artifact_references_is_refused(self):
        with self.assertRaises(ValueError):
            self.capture(Taste=True, Positive="a", Negative="b")

    def test_repeated_lesson_becomes_a_declarative_tool_at_promotion(self):
        with self.assertRaises(ValueError):
            self.capture(Repeated=True)
        with self.assertRaises(ValueError):
            self.capture(Validator={"Required": ["spacing-8"], "Pattern": ["x"]})
        ref = self.capture(Repeated=True, Validator={"Required": ["spacing-8"],
                                                      "Forbidden": ["magic-value"]})["Ref"]
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        promoted = self.call("promote", Skill="ui-layout", Environment="web-v1",
                             Learner=TERRA, Ref=ref, Evidence=sha("check"))
        self.assertTrue(promoted["Validator"])
        accepted = self.call("validate", Skill="ui-layout", Environment="web-v1", Ref=ref,
                             Learner=TERRA, Version="v1", Digest=DIGEST, Candidate="hero uses spacing-8 token")
        self.assertTrue(accepted["accepted"])
        self.assertEqual(accepted["missing"], [])
        refused = self.call("validate", Skill="ui-layout", Environment="web-v1", Ref=ref,
                            Learner=TERRA, Version="v1", Digest=DIGEST, Candidate="hero uses magic-value")
        self.assertFalse(refused["accepted"])
        self.assertEqual(refused["forbidden"], ["magic-value"])
        self.call("validate", Skill="ui-layout", Environment="web-v1", Ref=ref,
                  Learner=TERRA, Version="v1", Digest=DIGEST, Candidate="hero uses spacing-8 token")

    def test_a_promoted_check_must_pass_before_qualification(self):
        ref = self.capture(Repeated=True, Validator={"Required": ["spacing-8"]})["Ref"]
        self.releases[TERRA] = release()
        self.call("record", **event(lesson=ref, variant="demo-b", model=TERRA))
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                  Evidence=sha("check"))
        pending = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                            Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertEqual(pending["reason"], "check_not_bound")
        self.call("validate", Skill="ui-layout", Environment="web-v1", Ref=ref, Learner=TERRA,
                  Version="v1", Digest=DIGEST, Candidate="spacing-8 applied")
        passed = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                           Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertTrue(passed["qualified"])

    def test_a_lesson_without_a_validator_keeps_the_legacy_promotion(self):
        ref = self.capture()["Ref"]
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        promoted = self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                             Ref=ref, Criterion="spacing token present", Evidence=sha("check"))
        self.assertFalse(promoted["Validator"])
        self.assertEqual(promoted["Criterion"], "spacing token present")
        self.releases[TERRA] = release()
        self.call("record", **event(lesson=ref, variant="demo-b", model=TERRA))
        passed = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                           Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertTrue(passed["qualified"])

    def test_expired_guidance_is_ignored_and_needs_requalification(self):
        self.releases[LUNA] = release()
        stale = self.capture(Expires="2000-01-01T00:00:00Z")["Ref"]
        fresh = self.capture(Method="apply the fresh token")["Ref"]
        ignored = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertTrue(ignored["retrieved"])
        self.assertEqual(ignored["Ref"], fresh)
        only = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout",
                         Family="spacing")
        self.assertTrue(only["retrieved"])
        self.call("record", **event(lesson=stale, variant="demo-a", model=LUNA, run="i"))
        history = self.call("history", Skill="ui-layout", Environment="web-v1")
        self.assertEqual(history["attempts"], 1)
        route = self.call("route", Skill="ui-layout", Environment="web-v1", Mode="repeat", Effort="high")
        self.assertEqual(route["next"], "requalify")
        self.assertEqual(route["reason"], "stale_guidance")
        self.assertEqual(route["model"], LUNA)

    def test_expired_guidance_blocks_qualification_and_keeps_history(self):
        stale = self.capture(Expires="2000-01-01T00:00:00Z")["Ref"]
        self.releases[TERRA] = release()
        self.call("record", **event(lesson=stale, variant="demo-b", model=TERRA))
        self.call("record", **event(lesson=stale, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=stale, model=LUNA, run="t"))
        with self.assertRaises(ValueError):
            self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=stale,
                      Criterion="spacing token present", Evidence=sha("check"))
        blocked = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                            Ref=stale, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertEqual(blocked["reason"], "lesson_expired")
        self.assertEqual(self.call("history", Skill="ui-layout", Environment="web-v1")["attempts"], 3)

    def test_a_lesson_without_an_expiry_never_expires(self):
        fresh = self.capture()["Ref"]
        found = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertEqual(found["Ref"], fresh)
        self.assertIsNone(self.db.execute("SELECT expires FROM lessons WHERE ref=?",
                                          (fresh,)).fetchone()[0])


class StudentLessonsCliTest(unittest.TestCase):
    """The declarative validator runs through the same command line."""

    def setUp(self):
        self.home = tempfile.TemporaryDirectory()
        base = Path(self.home.name)
        self.project = base / "project"
        self.project.mkdir()
        self.env = dict(os.environ, HOME=str(base), USERPROFILE=str(base))
        self.env.pop("PYTHONPATH", None)
        self.addCleanup(self.home.cleanup)

    def run_cli(self, action, data):
        result = subprocess.run([sys.executable, "-I", "-B", str(TRANSFER), action],
                                input=json.dumps(data), cwd=str(self.project), env=self.env,
                                capture_output=True, encoding="utf-8", timeout=60)
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(result.stdout)

    def test_the_validator_accepts_and_refuses_a_candidate(self):
        self.run_cli("register", {"Skill": "ui-layout", "Environment": "web-v1"})
        ref = self.run_cli("capture", {
            "Skill": "ui-layout", "Environment": "web-v1", "Family": "spacing",
            "Problem": "loose spacing", "Cause": "missing spacing token",
            "Method": "apply the spacing token", "Boundary": "only for spacing",
            "Evidence": "demo check passed", "Scope": "ui-layout,spacing",
            "Repeated": True, "Validator": {"Required": ["spacing-8"], "Forbidden": ["magic-value"]},
            "Reviewer": transfer.MASTER, "Review": REVIEW, "Author": transfer.MASTER,
            "Variant": "demo-a"})["Ref"]
        self.run_cli("record", {"Skill": "ui-layout", "Environment": "web-v1", "Model": LUNA,
                                "Effort": "high", "Version": "v1", "Digest": DIGEST,
                                "Run": sha("i"), "Review": sha("review"), "Stage": "independent",
                                "Outcome": "pass", "Lesson": ref, "Reviewer": transfer.MASTER})
        self.run_cli("record", {"Skill": "ui-layout", "Environment": "web-v1", "Model": LUNA,
                                "Effort": "high", "Version": "v1", "Digest": DIGEST,
                                "Run": sha("t"), "Review": sha("review"), "Stage": "instructor",
                                "Outcome": "pass", "Lesson": ref, "Reviewer": transfer.MASTER})
        self.run_cli("promote", {"Skill": "ui-layout", "Environment": "web-v1",
                                 "Learner": TERRA, "Ref": ref, "Evidence": sha("check")})
        accepted = self.run_cli("validate", {"Skill": "ui-layout", "Environment": "web-v1",
                                             "Ref": ref, "Learner": TERRA, "Version": "v1", "Digest": DIGEST,
                                             "Candidate": "hero uses spacing-8"})
        self.assertTrue(accepted["accepted"])
        refused = self.run_cli("validate", {"Skill": "ui-layout", "Environment": "web-v1",
                                            "Ref": ref, "Learner": TERRA, "Version": "v1", "Digest": DIGEST,
                                            "Candidate": "hero uses magic-value"})
        self.assertFalse(refused["accepted"])
        self.assertEqual(refused["forbidden"], ["magic-value"])


if __name__ == "__main__":
    unittest.main()

class StudentLessonsEdgeTest(unittest.TestCase):
    """Legacy stores, expiry boundaries and promotion cycles."""

    def setUp(self):
        self.work = tempfile.TemporaryDirectory()
        self.project = Path(self.work.name)
        self.addCleanup(self.work.cleanup)
        self.db = sqlite3.connect(":memory:")
        transfer.ensure_tables(self.db)
        self.call("register", Skill="ui-layout", Environment="web-v1")
        self.original = transfer.active
        self.releases = {}
        transfer.active = lambda scope: self.releases.get(scope["Model"])
        self.addCleanup(self.restore)

    def restore(self):
        transfer.active = self.original
        self.db.close()

    def call(self, action, **data):
        return transfer.handle(self.db, action, data, str(self.project))

    def test_a_pre_change_store_migrates_and_keeps_its_records(self):
        legacy = sqlite3.connect(":memory:")
        legacy.execute("CREATE TABLE events(run TEXT PRIMARY KEY, skill TEXT, body TEXT, at TEXT)")
        legacy.execute("CREATE TABLE capabilities(capability TEXT PRIMARY KEY, skill TEXT, "
                       "environment TEXT, status TEXT, at TEXT)")
        legacy.execute("CREATE TABLE lessons(ref TEXT PRIMARY KEY, capability TEXT, author TEXT, "
                       "family TEXT, body TEXT, state TEXT, reason TEXT, variants TEXT, at TEXT)")
        legacy.execute("CREATE TABLE graduates(capability TEXT, learner TEXT, ref TEXT, variant TEXT, "
                       "digest TEXT, version TEXT, at TEXT, PRIMARY KEY(capability, learner, ref))")
        legacy.execute("CREATE TABLE checks(capability TEXT, learner TEXT, ref TEXT, criterion TEXT, "
                       "evidence TEXT, at TEXT, PRIMARY KEY(capability, learner, ref))")
        legacy.execute("INSERT INTO lessons VALUES ('old','ui-layout@web-v1','astra','spacing','{}',"
                       "'active','','[]','now')")
        transfer.ensure_tables(legacy)
        for table, column in (("lessons", "expires"), ("checks", "validator"), ("checks", "outcome"),
                              ("checks", "candidate")):
            columns = {row[1] for row in legacy.execute("PRAGMA table_info(%s)" % table)}
            self.assertIn(column, columns)
        self.assertEqual(legacy.execute("SELECT COUNT(*) FROM lessons").fetchone()[0], 1)
        self.assertIsNone(legacy.execute("SELECT expires FROM lessons WHERE ref='old'").fetchone()[0])
        legacy.close()

    def test_the_expiry_boundary_is_inclusive(self):
        stamp = transfer.expiry_stamp("2030-01-01T00:00:00Z")
        self.assertTrue(transfer.expired(stamp, datetime(2030, 1, 1, tzinfo=timezone.utc)))
        self.assertFalse(transfer.expired(stamp, datetime(2029, 12, 31, 23, 59, 59, tzinfo=timezone.utc)))
        self.assertFalse(transfer.expired(None))

    def test_expiry_applies_without_a_cleanup_job_and_needs_a_fresh_cycle(self):
        self.releases[TERRA] = release()
        data = {"Skill": "ui-layout", "Environment": "web-v1", "Family": "spacing",
                "Problem": "loose spacing", "Cause": "missing spacing token",
                "Method": "apply the spacing token", "Boundary": "only for spacing",
                "Evidence": "demo check passed", "Scope": "ui-layout,spacing",
                "Reviewer": transfer.MASTER, "Review": REVIEW, "Author": transfer.MASTER,
                "Variant": "demo-a", "Expires": "2030-01-01T00:00:00Z"}
        ref = self.call("capture", **data)["Ref"]
        self.call("record", **event(lesson=ref, variant="demo-b", model=TERRA))
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                  Criterion="spacing token present", Evidence=sha("check"))
        graduated = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                               Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertTrue(graduated["qualified"])
        self.assertEqual(self.call("capabilities")["capabilities"][0]["Graduates"], 1)
        # The expiry passes without any cleanup job running.
        self.db.execute("UPDATE lessons SET expires='2000-01-01T00:00:00Z' WHERE ref=?", (ref,))
        self.assertEqual(self.call("capabilities")["capabilities"][0]["Graduates"], 0)
        blocked = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                            Ref=ref, Variant="demo-c", Version="v1", Digest=DIGEST)
        self.assertEqual(blocked["reason"], "lesson_expired")
        route = self.call("route", Skill="ui-layout", Environment="web-v1", Mode="repeat", Effort="high")
        self.assertEqual(route["next"], "requalify")
        self.assertEqual(route["reason"], "stale_guidance")
        self.assertEqual(self.call("history", Skill="ui-layout", Environment="web-v1")["attempts"], 3)
        # A renewed lesson starts a fresh qualification cycle.
        renewed = self.call("capture", **dict(data, Method="apply the renewed token"))["Ref"]
        self.assertNotEqual(renewed, ref)
        found = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertEqual(found["Ref"], renewed)

    def test_a_new_promotion_cycle_needs_a_new_passing_check(self):
        data = {"Skill": "ui-layout", "Environment": "web-v1", "Family": "spacing",
                "Problem": "loose spacing", "Cause": "missing spacing token",
                "Method": "apply the spacing token", "Boundary": "only for spacing",
                "Evidence": "demo check passed", "Scope": "ui-layout,spacing",
                "Reviewer": transfer.MASTER, "Review": REVIEW, "Author": transfer.MASTER,
                "Variant": "demo-a", "Repeated": True,
                "Validator": {"Required": ["spacing-8"]}}
        ref = self.call("capture", **data)["Ref"]
        self.releases[TERRA] = release()
        self.call("record", **event(lesson=ref, variant="demo-b", model=TERRA))
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                  Evidence=sha("check"))
        self.call("validate", Skill="ui-layout", Environment="web-v1", Ref=ref, Learner=TERRA,
                  Version="v1", Digest=DIGEST, Candidate="spacing-8 applied")
        self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                  Evidence=sha("second check"))
        stale = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                          Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertEqual(stale["reason"], "check_not_bound")
        self.call("validate", Skill="ui-layout", Environment="web-v1", Ref=ref, Learner=TERRA,
                  Version="v1", Digest=DIGEST, Candidate="spacing-8 applied")
        passed = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                           Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertTrue(passed["qualified"])

class StudentLessonsReleaseTest(unittest.TestCase):
    """Drifted visual evidence and stale release evidence are refused."""

    def setUp(self):
        self.work = tempfile.TemporaryDirectory()
        self.project = Path(self.work.name)
        self.addCleanup(self.work.cleanup)
        self.db = sqlite3.connect(":memory:")
        transfer.ensure_tables(self.db)
        self.original = transfer.active
        self.releases = {}
        transfer.active = lambda scope: self.releases.get(scope["Model"])
        self.addCleanup(self.restore)
        self.call("register", Skill="ui-layout", Environment="web-v1")

    def restore(self):
        transfer.active = self.original
        self.db.close()

    def call(self, action, **data):
        return transfer.handle(self.db, action, data, str(self.project))

    def artifacts(self):
        return {"PositiveArtifact": write_visual(self.project, "hero.png", (10, 90, 160)),
                "NegativeArtifact": write_visual(self.project, "cramped.png", (200, 60, 60))}

    def taste_lesson(self):
        return self.call("capture", **{
            "Skill": "ui-layout", "Environment": "web-v1", "Family": "spacing",
            "Problem": "loose spacing", "Cause": "missing spacing token",
            "Method": "apply the spacing token", "Boundary": "only for spacing",
            "Evidence": "demo check passed", "Scope": "ui-layout,spacing",
            "Positive": "aligned baseline", "Negative": "cramped hero", "Taste": True,
            "Reviewer": transfer.MASTER, "Review": REVIEW, "Author": transfer.MASTER,
            "Variant": "demo-a", **self.artifacts()})["Ref"]

    def test_changed_visual_bytes_suppress_retrieval_and_block_promotion(self):
        ref = self.taste_lesson()
        found = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertTrue(found["retrieved"])
        (self.project / "hero.png").write_bytes(png_bytes((1, 2, 3)))
        drifted = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertFalse(drifted["retrieved"])
        self.assertEqual(drifted["reason"], "artifact_changed")
        with self.assertRaises(ValueError):
            self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                      Criterion="spacing token present", Evidence=sha("check"))
        blocked = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                            Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertEqual(blocked["reason"], "artifact_changed")

    def test_missing_and_symlinked_visual_bytes_are_refused(self):
        ref = self.taste_lesson()
        (self.project / "hero.png").unlink()
        missing = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertEqual(missing["reason"], "artifact_changed")
        outside = self.project.parent / "outside.png"
        outside.write_bytes(png_bytes((9, 9, 9)))
        try:
            os.symlink(outside, self.project / "hero.png")
        except (OSError, NotImplementedError, AttributeError):
            self.skipTest("symlink creation is not permitted here")
        linked = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertFalse(linked["retrieved"])
        self.assertEqual(linked["reason"], "artifact_changed")
        with self.assertRaises(ValueError):
            self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                      Criterion="spacing token present", Evidence=sha("check"))

    def test_an_escaping_reference_stored_in_the_lesson_is_refused(self):
        ref = self.taste_lesson()
        outside = self.project.parent / "outside.png"
        outside.write_bytes(png_bytes((9, 9, 9)))
        row = self.db.execute("SELECT body FROM lessons WHERE ref=?", (ref,)).fetchone()
        body = json.loads(row[0])
        body["Artifacts"]["Positive"] = {"Path": "../outside.png",
                                         "Hash": hashlib.sha256(outside.read_bytes()).hexdigest()}
        self.db.execute("UPDATE lessons SET body=? WHERE ref=?",
                        (json.dumps(body, sort_keys=True), ref))
        escaped = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertFalse(escaped["retrieved"])
        self.assertEqual(escaped["reason"], "artifact_changed")
        with self.assertRaises(ValueError):
            self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                      Criterion="spacing token present", Evidence=sha("check"))

    def test_a_lesson_without_visual_references_keeps_working(self):
        ref = self.call("capture", **{
            "Skill": "ui-layout", "Environment": "web-v1", "Family": "spacing",
            "Problem": "loose spacing", "Cause": "missing spacing token",
            "Method": "apply the spacing token", "Boundary": "only for spacing",
            "Evidence": "demo check passed", "Scope": "ui-layout,spacing",
            "Reviewer": transfer.MASTER, "Review": REVIEW, "Author": transfer.MASTER,
            "Variant": "demo-a"})["Ref"]
        found = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertEqual(found["Ref"], ref)
        self.assertNotIn("Artifacts", found)

    def test_a_replay_under_an_old_release_cannot_qualify_a_new_release(self):
        ref = self.call("capture", **{
            "Skill": "ui-layout", "Environment": "web-v1", "Family": "spacing",
            "Problem": "loose spacing", "Cause": "missing spacing token",
            "Method": "apply the spacing token", "Boundary": "only for spacing",
            "Evidence": "demo check passed", "Scope": "ui-layout,spacing",
            "Reviewer": transfer.MASTER, "Review": REVIEW, "Author": transfer.MASTER,
            "Variant": "demo-a"})["Ref"]
        self.releases[TERRA] = release()
        self.call("record", **event(lesson=ref, variant="demo-b", model=TERRA, version="v1", digest=DIGEST))
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                  Criterion="spacing token present", Evidence=sha("check"))
        self.releases[TERRA] = release(digest=DIGEST_B, version="v2")
        blocked = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                            Ref=ref, Variant="demo-b", Version="v2", Digest=DIGEST_B)
        self.assertEqual(blocked["reason"], "replay_release_mismatch")
        self.assertFalse(blocked["qualified"])

    def test_a_verdict_bound_to_an_old_release_cannot_qualify_a_new_release(self):
        ref = self.call("capture", **{
            "Skill": "ui-layout", "Environment": "web-v1", "Family": "spacing",
            "Problem": "loose spacing", "Cause": "missing spacing token",
            "Method": "apply the spacing token", "Boundary": "only for spacing",
            "Evidence": "demo check passed", "Scope": "ui-layout,spacing",
            "Repeated": True, "Validator": {"Required": ["spacing-8"]},
            "Reviewer": transfer.MASTER, "Review": REVIEW, "Author": transfer.MASTER,
            "Variant": "demo-a"})["Ref"]
        self.releases[TERRA] = release()
        self.call("record", **event(lesson=ref, variant="demo-b", model=TERRA, version="v2", digest=DIGEST_B))
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                  Evidence=sha("check"))
        with self.assertRaises(ValueError):
            self.call("validate", Skill="ui-layout", Environment="web-v1", Ref=ref, Learner=TERRA,
                      Candidate="spacing-8 applied")
        self.call("validate", Skill="ui-layout", Environment="web-v1", Ref=ref, Learner=TERRA,
                  Version="v1", Digest=DIGEST, Candidate="spacing-8 applied")
        self.releases[TERRA] = release(digest=DIGEST_B, version="v2")
        blocked = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                            Ref=ref, Variant="demo-b", Version="v2", Digest=DIGEST_B)
        self.assertEqual(blocked["reason"], "check_release_mismatch")
        self.assertFalse(blocked["qualified"])

    def test_the_same_release_qualifies(self):
        ref = self.call("capture", **{
            "Skill": "ui-layout", "Environment": "web-v1", "Family": "spacing",
            "Problem": "loose spacing", "Cause": "missing spacing token",
            "Method": "apply the spacing token", "Boundary": "only for spacing",
            "Evidence": "demo check passed", "Scope": "ui-layout,spacing",
            "Repeated": True, "Validator": {"Required": ["spacing-8"]},
            "Reviewer": transfer.MASTER, "Review": REVIEW, "Author": transfer.MASTER,
            "Variant": "demo-a"})["Ref"]
        self.releases[TERRA] = release()
        self.call("record", **event(lesson=ref, variant="demo-b", model=TERRA, version="v1", digest=DIGEST))
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                  Evidence=sha("check"))
        self.call("validate", Skill="ui-layout", Environment="web-v1", Ref=ref, Learner=TERRA,
                  Version="v1", Digest=DIGEST, Candidate="spacing-8 applied")
        passed = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                           Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertTrue(passed["qualified"])
        self.assertEqual(passed["Digest"], DIGEST)

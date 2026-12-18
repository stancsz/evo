"""Isolated checks for the Student operational learning loop."""

import hashlib
import importlib.util
import json
import os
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

spec = importlib.util.spec_from_file_location("student_loop_transfer", TRANSFER)
transfer = importlib.util.module_from_spec(spec)
spec.loader.exec_module(transfer)

LUNA = "gpt-6-luna"
TERRA = "gpt-6.1-terra"
DIGEST = "a" * 64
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


def visual(project, name, color):
    """Write a local visual fixture and return its verified reference."""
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


class StudentLoopTest(unittest.TestCase):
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

    def register(self):
        return self.call("register", Skill="ui-layout", Environment="web-v1")

    def capture(self, **extra):
        return self.call("capture", **self.lesson(**extra))

    def artifacts(self):
        return {"PositiveArtifact": visual(self.project, "hero.png", (10, 90, 160)),
                "NegativeArtifact": visual(self.project, "cramped.png", (200, 60, 60))}

    def test_capability_registry_gates_capture_and_retirement(self):
        with self.assertRaises(ValueError):
            self.capture()
        registered = self.register()
        self.assertEqual(registered["Capability"], "ui-layout@web-v1")
        self.assertEqual(self.call("capabilities")["capabilities"][0]["Status"], "active")
        self.capture()
        self.call("retire", Skill="ui-layout", Environment="web-v1")
        self.assertEqual(self.call("capabilities")["capabilities"][0]["Status"], "retired")
        retired = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertEqual(retired["reason"], "capability_retired")
        with self.assertRaises(ValueError):
            self.capture()

    def test_capture_needs_astra_review_bounds_and_taste_references(self):
        self.register()
        with self.assertRaises(ValueError):
            self.capture(Reviewer="gpt-6.2-sol")
        with self.assertRaises(ValueError):
            self.capture(Review="short")
        with self.assertRaises(ValueError):
            self.capture(Method="x" * (transfer.METHOD_CAP + 1))
        with self.assertRaises(ValueError):
            self.capture(Taste=True)
        taste = self.capture(Taste=True, Positive="aligned baseline", Negative="cramped hero",
                             **self.artifacts())
        self.assertEqual(len(taste["Ref"]), 64)
        found = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="spacing")
        self.assertEqual(found["References"], {"Positive": "aligned baseline", "Negative": "cramped hero"})
        self.assertEqual(found["Artifacts"]["Positive"]["Path"], "hero.png")
        self.assertEqual(found["Artifacts"]["Negative"]["Path"], "cramped.png")

    def test_retrieval_refuses_unknown_capability_and_wrong_context(self):
        self.register()
        self.capture()
        wrong = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="typography")
        self.assertFalse(wrong["retrieved"])
        self.assertEqual(wrong["reason"], "wrong_context")
        self.assertNotIn("Method", wrong)
        missing = self.call("retrieve", Skill="ui-layout", Environment="web-v2", Context="ui-layout")
        self.assertEqual(missing["reason"], "unknown_capability")

    def test_compact_retrieval_is_bounded_and_whitelisted(self):
        self.register()
        self.capture(Method="m" * 2000, Evidence="e" * 1000)
        found = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertTrue(found["retrieved"])
        self.assertLessEqual(len(json.dumps(found)), transfer.RETRIEVAL_CAP + 512)
        self.assertEqual(set(found), {"retrieved", "Ref", "Capability", "Family", "Problem",
                                      "Method", "Boundary", "Evidence", "Scope"})

    def test_graduation_requires_unseen_replay_check_and_signed_release(self):
        self.register()
        ref = self.capture()["Ref"]
        self.call("record", **event(lesson=ref, variant="demo-b", model=TERRA))
        unsigned = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                             Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertEqual(unsigned["reason"], "no_active_release")
        self.releases[TERRA] = release()
        mismatch = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                              Ref=ref, Variant="demo-b", Version="v1", Digest="b" * 64)
        self.assertEqual(mismatch["reason"], "release_mismatch")
        unchecked = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                              Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertEqual(unchecked["reason"], "no_deterministic_check")
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i2"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                  Criterion="spacing token present", Evidence=sha("check"))
        passed = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                           Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertTrue(passed["qualified"])
        again = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                          Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertEqual(again["reason"], "variant_not_unseen")

    def test_graduation_needs_a_different_learner_and_a_real_replay(self):
        self.register()
        ref = self.capture()["Ref"]
        self.releases[TERRA] = release()
        self.call("record", **event(lesson=ref, variant="demo-b", model=TERRA, outcome="fail"))
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                  Criterion="spacing token present", Evidence=sha("check"))
        failed = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                           Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertEqual(failed["reason"], "no_unseen_replay")
        own = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=transfer.MASTER,
                        Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertEqual(own["reason"], "same_learner")

    def test_instructor_record_is_required_before_promotion(self):
        self.register()
        ref = self.capture()["Ref"]
        with self.assertRaises(ValueError):
            self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                      Criterion="spacing token present", Evidence=sha("check"))
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        promoted = self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                             Ref=ref, Criterion="spacing token present", Evidence=sha("check"))
        self.assertEqual(promoted["Criterion"], "spacing token present")

    def test_withdrawal_revokes_the_graduation_and_blocks_retrieval(self):
        self.register()
        ref = self.capture()["Ref"]
        self.call("record", **event(lesson=ref, variant="demo-b", model=TERRA))
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                  Criterion="spacing token present", Evidence=sha("check"))
        self.releases[TERRA] = release()
        graduated = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                              Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertTrue(graduated["qualified"])
        with self.assertRaises(ValueError):
            self.call("withdraw", Ref=ref, Reviewer="gpt-6.2-sol", Review=REVIEW)
        self.call("withdraw", Ref=ref, Reviewer=transfer.MASTER, Review=REVIEW, Reason="wrong scope")
        gone = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertEqual(gone["reason"], "no_active_lesson")
        revoked = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                            Ref=ref, Variant="demo-c", Version="v1", Digest=DIGEST)
        self.assertEqual(revoked["reason"], "lesson_withdrawn")
        self.assertEqual(self.call("capabilities")["capabilities"][0]["Graduates"], 0)

    def test_repeated_mistake_needs_a_check_before_another_attempt(self):
        self.releases[LUNA] = release()
        self.call("record", **event(run="i"))
        self.call("record", **event(outcome="fail", run="f1"))
        self.call("record", **event(outcome="fail", run="f2"))
        with self.assertRaises(ValueError):
            self.call("record", **event(outcome="fail", run="f3"))
        route = transfer.handle(self.db, "route", {"Skill": "ui-layout", "Environment": "web-v1",
                                                    "Mode": "repeat", "Effort": "high"}, "C:/project")
        self.assertEqual(route["reason"], "repeated_mistake")
        self.assertEqual(route["reviewer"], transfer.MASTER)

    def test_another_project_sees_no_private_lesson(self):
        self.register()
        self.capture()
        other = sqlite3.connect(":memory:")
        transfer.ensure_tables(other)
        found = transfer.handle(other, "retrieve", {"Skill": "ui-layout", "Environment": "web-v1",
                                                    "Context": "ui-layout"}, "C:/other-project")
        self.assertFalse(found["retrieved"])
        self.assertEqual(found["reason"], "unknown_capability")


    def test_astral_correction_supersedes_the_earlier_lesson(self):
        self.register()
        first = self.capture(Method="apply the old token")["Ref"]
        second = self.capture(Method="apply the corrected token", Supersedes=first)["Ref"]
        self.assertNotEqual(first, second)
        found = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        self.assertEqual(found["Method"], "apply the corrected token")
        again = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout",
                           Family="spacing")
        self.assertEqual(again["Ref"], second)

    def test_retired_capability_leaves_the_matching_route(self):
        self.register()
        self.releases[LUNA] = release()
        self.call("record", **event(run="i"))
        self.assertEqual(self.call("route", Skill="ui-layout", Environment="web-v1", Mode="repeat",
                                   Effort="high")["next"], "independent")
        self.call("retire", Skill="ui-layout", Environment="web-v1")
        route = self.call("route", Skill="ui-layout", Environment="web-v1", Mode="repeat", Effort="high")
        self.assertFalse(route["dispatch"])
        self.assertEqual(route["reason"], "capability_retired")
        self.assertEqual(route["next"], "retire")

    def test_promotion_is_idempotent(self):
        self.register()
        ref = self.capture()["Ref"]
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        for _ in range(2):
            self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                      Criterion="spacing token present", Evidence=sha("check"))
        self.assertEqual(self.db.execute("SELECT COUNT(*) FROM checks").fetchone()[0], 1)

    def test_legacy_events_survive_the_new_capability(self):
        self.call("record", **event(run="i"))
        self.register()
        history = self.call("history", Skill="ui-layout", Environment="web-v1")
        self.assertEqual(history["attempts"], 1)
        self.assertEqual(history["latest"][0]["Lesson"], "lesson-1")
        self.assertEqual(self.call("capabilities")["capabilities"][0]["Lessons"], 0)

    def test_a_withdrawn_lesson_removes_the_eligibility_it_granted(self):
        self.register()
        ref = self.capture()["Ref"]
        self.call("record", **event(lesson=ref, variant="demo-b", model=TERRA))
        self.call("record", **event(lesson=ref, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=ref, model=LUNA, run="t"))
        self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=ref,
                  Criterion="spacing token present", Evidence=sha("check"))
        self.releases[TERRA] = release()
        graduated = self.call("qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA,
                              Ref=ref, Variant="demo-b", Version="v1", Digest=DIGEST)
        self.assertTrue(graduated["qualified"])
        self.call("withdraw", Ref=ref, Reviewer=transfer.MASTER, Review=REVIEW, Reason="wrong scope")
        route = self.call("route", Skill="ui-layout", Environment="web-v1", Mode="repeat", Effort="high")
        self.assertNotEqual(route["next"], "independent")
        self.assertEqual(route["eligible"], [])

    def test_ranked_matrix_covers_the_ten_optimizations(self):
        self.register()
        matrix = []
        matrix.append(("capability registry", self.call("register", Skill="ui-layout",
                                                         Environment="web-v1")["Capability"]))
        first = self.capture(Method="apply the old token")["Ref"]
        matrix.append(("demonstration capture", first))
        corrected = self.capture(Method="apply the corrected token", Supersedes=first, Taste=True,
                                 Positive="aligned baseline", Negative="cramped hero",
                                 **self.artifacts())["Ref"]
        matrix.append(("Astra review and correction", corrected))
        found = self.call("retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")
        matrix.append(("automatic matching", found["Ref"]))
        matrix.append(("taste references", sorted(found.get("References", {}).items())))
        matrix.append(("compact retrieval", len(json.dumps(found)) <= transfer.RETRIEVAL_CAP + 512))
        self.call("record", **event(lesson=corrected, variant="demo-b", model=TERRA))
        self.call("record", **event(lesson=corrected, variant="demo-a", model=LUNA, run="i"))
        self.call("record", **event(stage="instructor", lesson=corrected, model=LUNA, run="t"))
        self.call("promote", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=corrected,
                  Criterion="spacing token present", Evidence=sha("check"))
        matrix.append(("instructor to student and check promotion", True))
        self.releases[TERRA] = release()
        matrix.append(("unseen qualification", self.call(
            "qualify", Skill="ui-layout", Environment="web-v1", Learner=TERRA, Ref=corrected,
            Variant="demo-b", Version="v1", Digest=DIGEST)["qualified"]))
        self.call("record", **event(outcome="fail", run="f1"))
        self.call("record", **event(outcome="fail", run="f2"))
        luna_rows = transfer.attempts(self.db, "ui-layout", "web-v1", LUNA)
        matrix.append(("repeated mistake detection",
                       transfer.evaluate(luna_rows, release(), "high", LUNA)["repeated"]))
        with self.assertRaises(ValueError):
            self.call("record", **event(outcome="fail", run="f3"))
        self.call("retire", Skill="ui-layout", Environment="web-v1")
        matrix.append(("retirement", self.call(
            "retrieve", Skill="ui-layout", Environment="web-v1", Context="ui-layout")["reason"]))
        self.assertEqual(len(matrix), 10)
        expected = {
            "capability registry": "ui-layout@web-v1",
            "demonstration capture": first,
            "Astra review and correction": corrected,
            "automatic matching": corrected,
            "taste references": [("Negative", "cramped hero"), ("Positive", "aligned baseline")],
            "compact retrieval": True,
            "instructor to student and check promotion": True,
            "unseen qualification": True,
            "repeated mistake detection": True,
            "retirement": "capability_retired",
        }
        for rank, value in matrix:
            self.assertEqual(value, expected[rank], rank)


class StudentLoopCliTest(unittest.TestCase):
    """Real isolated CLI exercise of the whole learning loop."""

    def setUp(self):
        self.home = tempfile.TemporaryDirectory()
        base = Path(self.home.name)
        self.project = base / "project"
        self.project.mkdir()
        self.other = base / "other-project"
        self.other.mkdir()
        self.fake = base / "lite_skill_fake.py"
        self.fake.write_text(
            "import json,sys\n"
            "scope = json.load(sys.stdin)\n"
            "if scope.get('Model') == 'gpt-6.1-terra':\n"
            "    print(json.dumps({'version': 'v1', 'digest': '" + DIGEST + "', 'instruction': 'signed',"
            " 'review_due': None}))\n"
            "else:\n"
            "    sys.stderr.write('lite-skill: no approved revision\\n')\n"
            "    sys.exit(1)\n", encoding="utf-8")
        self.env = dict(os.environ, HOME=str(base), USERPROFILE=str(base),
                        LITE_SKILL_BIN=str(self.fake))
        self.env.pop("PYTHONPATH", None)

    def tearDown(self):
        self.home.cleanup()

    def run_cli(self, action, data, cwd=None):
        result = subprocess.run([sys.executable, "-I", "-B", str(TRANSFER), action],
                                input=json.dumps(data), cwd=str(cwd or self.project), env=self.env,
                                capture_output=True, encoding="utf-8", timeout=60)
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(result.stdout)

    def artifacts(self):
        return {"PositiveArtifact": visual(self.project, "hero.png", (10, 90, 160)),
                "NegativeArtifact": visual(self.project, "cramped.png", (200, 60, 60))}

    def test_isolated_loop_from_failure_to_graduation_and_withdrawal(self):
        self.run_cli("record", {"Skill": "ui-layout", "Environment": "web-v1", "Model": "gpt-6-luna",
                                "Effort": "high", "Version": "v1", "Digest": DIGEST,
                                "Run": sha("fail"), "Review": sha("review"), "Stage": "independent",
                                "Outcome": "fail", "Lesson": "lesson-1", "Reviewer": transfer.MASTER})
        self.run_cli("register", {"Skill": "ui-layout", "Environment": "web-v1"})
        history = self.run_cli("history", {"Skill": "ui-layout", "Environment": "web-v1"})
        self.assertEqual(history["attempts"], 1)
        self.assertEqual(history["latest"][0]["Outcome"], "fail")
        captured = self.run_cli("capture", {
            "Skill": "ui-layout", "Environment": "web-v1", "Family": "spacing",
            "Problem": "loose spacing", "Cause": "missing spacing token",
            "Method": "apply the spacing token", "Boundary": "only for spacing",
            "Evidence": "demo check passed", "Scope": "ui-layout,spacing",
            "Positive": "aligned baseline", "Negative": "cramped hero", "Taste": True,
            **self.artifacts(),
            "Reviewer": transfer.MASTER, "Review": REVIEW, "Author": transfer.MASTER,
            "Variant": "demo-a"})
        ref = captured["Ref"]
        before = self.run_cli("retrieve", {"Skill": "ui-layout", "Environment": "web-v1",
                                            "Context": "ui-layout"})
        self.assertEqual(before["Method"], "apply the spacing token")
        corrected = self.run_cli("capture", {
            "Skill": "ui-layout", "Environment": "web-v1", "Family": "spacing",
            "Problem": "loose spacing", "Cause": "missing spacing token",
            "Method": "apply the corrected spacing token", "Boundary": "only for spacing",
            "Evidence": "demo check passed", "Scope": "ui-layout,spacing",
            "Positive": "aligned baseline", "Negative": "cramped hero", "Taste": True,
            **self.artifacts(),
            "Reviewer": transfer.MASTER, "Review": REVIEW, "Author": transfer.MASTER,
            "Variant": "demo-a", "Supersedes": ref})
        ref = corrected["Ref"]
        after_correction = self.run_cli("retrieve", {"Skill": "ui-layout", "Environment": "web-v1",
                                                     "Context": "ui-layout"})
        self.assertEqual(after_correction["Method"], "apply the corrected spacing token")
        self.assertNotEqual(before["Method"], after_correction["Method"])
        wrong = self.run_cli("retrieve", {"Skill": "ui-layout", "Environment": "web-v1",
                                          "Context": "typography"})
        self.assertFalse(wrong["retrieved"])
        self.assertEqual(wrong["reason"], "wrong_context")
        found = self.run_cli("retrieve", {"Skill": "ui-layout", "Environment": "web-v1",
                                          "Context": "ui-layout"})
        self.assertTrue(found["retrieved"])
        self.assertEqual(found["Method"], "apply the corrected spacing token")
        self.assertEqual(found["References"]["Negative"], "cramped hero")
        self.assertNotIn("notes", json.dumps(found).lower())
        self.run_cli("record", {"Skill": "ui-layout", "Environment": "web-v1", "Model": "gpt-6-luna",
                                "Effort": "high", "Version": "v1", "Digest": DIGEST,
                                "Run": sha("luna"), "Review": sha("review"), "Stage": "independent",
                                "Outcome": "pass", "Lesson": ref, "Reviewer": transfer.MASTER,
                                "Variant": "demo-a"})
        self.run_cli("record", {"Skill": "ui-layout", "Environment": "web-v1", "Model": "gpt-6-luna",
                                "Effort": "high", "Version": "v1", "Digest": DIGEST,
                                "Run": sha("teach"), "Review": sha("review"), "Stage": "instructor",
                                "Outcome": "pass", "Lesson": ref, "Reviewer": transfer.MASTER})
        self.run_cli("record", {"Skill": "ui-layout", "Environment": "web-v1", "Model": "gpt-6.1-terra",
                                "Effort": "high", "Version": "v1", "Digest": DIGEST,
                                "Run": sha("terra"), "Review": sha("review"), "Stage": "independent",
                                "Outcome": "pass", "Lesson": ref, "Reviewer": transfer.MASTER,
                                "Variant": "demo-b"})
        self.run_cli("promote", {"Skill": "ui-layout", "Environment": "web-v1",
                                 "Learner": "gpt-6.1-terra", "Ref": ref,
                                 "Criterion": "spacing token present", "Evidence": sha("check")})
        repeated = self.run_cli("promote", {"Skill": "ui-layout", "Environment": "web-v1",
                                            "Learner": "gpt-6.1-terra", "Ref": ref,
                                            "Criterion": "spacing token present",
                                            "Evidence": sha("check")})
        self.assertEqual(repeated["Criterion"], "spacing token present")
        graduated = self.run_cli("qualify", {"Skill": "ui-layout", "Environment": "web-v1",
                                             "Learner": "gpt-6.1-terra", "Ref": ref,
                                             "Variant": "demo-b", "Version": "v1", "Digest": DIGEST})
        self.assertTrue(graduated["qualified"])
        unsigned = self.run_cli("qualify", {"Skill": "ui-layout", "Environment": "web-v1",
                                            "Learner": "gpt-6-luna", "Ref": ref,
                                            "Variant": "demo-c", "Version": "v1", "Digest": DIGEST})
        self.assertFalse(unsigned["qualified"])
        self.assertEqual(unsigned["reason"], "no_active_release")
        self.run_cli("withdraw", {"Ref": ref, "Reviewer": transfer.MASTER, "Review": REVIEW,
                                  "Reason": "wrong scope"})
        after = self.run_cli("retrieve", {"Skill": "ui-layout", "Environment": "web-v1",
                                          "Context": "ui-layout"})
        self.assertFalse(after["retrieved"])
        route = self.run_cli("route", {"Skill": "ui-layout", "Environment": "web-v1",
                                       "Mode": "repeat", "Effort": "high"})
        self.assertNotEqual(route["next"], "independent")
        listing = self.run_cli("capabilities", {})
        self.assertEqual(listing["capabilities"][0]["Graduates"], 0)
        self.run_cli("retire", {"Skill": "ui-layout", "Environment": "web-v1"})
        retired = self.run_cli("route", {"Skill": "ui-layout", "Environment": "web-v1",
                                         "Mode": "repeat", "Effort": "high"})
        self.assertEqual(retired["reason"], "capability_retired")
        self.assertFalse(retired["dispatch"])
        isolated = self.run_cli("retrieve", {"Skill": "ui-layout", "Environment": "web-v1",
                                             "Context": "ui-layout"}, cwd=self.other)
        self.assertEqual(isolated["reason"], "unknown_capability")


if __name__ == "__main__":
    unittest.main()

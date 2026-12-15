"""Bidirectional SBFS compatibility check using only disposable fixtures."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

exe = Path(sys.argv[1]).resolve()
sys.path.insert(0, str(Path(sys.argv[2]).resolve() / "scripts"))
from skill_memory import Store, Run, Recovery, ErrorKind
from okf import from_markdown

with tempfile.TemporaryDirectory() as tmp:
    workspace = Path(tmp)
    def lite(*args):
        return json.loads(subprocess.check_output(
            [exe, *args], text=True,
            env={**os.environ, "LITE_SKILL_HOME": str(workspace / "state")}
        ))

    old = Store(workspace / "old", "demo")
    old.initialize()
    error = ErrorKind("busy", "The local resource is busy.")
    rule = Recovery(error, "wait-for-resource", "1", lambda: True, lambda: "ok", lambda r: r == "ok")
    event = Run(old, "v1")
    assert event.recover(rule, trial=True) == (True, "ok")
    assert event.finish("ok")
    recall = ["sbfs", "recall", "--root", workspace / "old", "--skill", "demo", "--version", "v1", "--trigger", "busy"]
    assert [r["lesson_id"] for r in lite(*recall)] == [rule.lesson_id]
    old.disable(rule.lesson_id)
    assert lite(*recall) == []
    scope = ["--skill", "clean-cells", "--version", "v1", "--trigger", "pasted-tabs"]
    assert lite("run", *scope, "--check", "cases", "--cases", "examples/learning/checks.json",
                "--candidate", "examples/learning/lesson.md")["CandidatePromoted"]
    assert lite("sbfs", "export", *scope, "--root", workspace / "snapshot")["exported"] == 1
    snapshot = Store(workspace / "snapshot", "clean-cells")
    lesson, = snapshot.recall("pasted-tabs")
    assert lesson["state"] == "active" and lesson["note_present"]
    note = from_markdown(snapshot.lesson_path(lesson["lesson_id"]).read_text(encoding="utf-8"))
    assert note["type"] == "Recovery" and note["sb_id"] == lesson["lesson_id"]
    print("PASS: legacy recall, disabled control, Go snapshot, legacy OKF reader")

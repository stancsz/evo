"""Exercise a local Lite Skill + CoRA install without accessing the real ledger."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def smoke(exe, tmp):
    wiki = Path(__file__).resolve().parents[1] / "examples/cora/knowledge"
    cora = exe.with_name("cora" + exe.suffix)
    a, b = tmp / "a", tmp / "b"
    a.mkdir()
    b.mkdir()
    env = dict(os.environ, LITE_SKILL_HOME=str(tmp / "private"),
               OTEL_SDK_DISABLED="false", CODEX_ORCHESTRATOR_TELEMETRY="on")

    def run(*args, data=None, cwd=a, reject=False, binary=exe):
        proc = subprocess.run([binary, *args], env=env, cwd=cwd, capture_output=True,
                              input=json.dumps(data).encode(), timeout=30)
        if reject:
            assert proc.returncode != 0, args
            return
        assert proc.returncode == 0, (args, proc.stderr)
        return json.loads(proc.stdout) if proc.stdout else {}

    def sha(x):
        return hashlib.sha256(x.encode()).hexdigest()

    def episode(cwd, name, task, family, complete=True):
        for hook in ("SessionStart", "UserPromptSubmit"):
            run("collect", "observe", cwd=cwd, data=dict(cwd=str(cwd), session_id=name,
                turn_id="one", hook_event_name=hook, source="startup"))
        eid = run("student", "status", cwd=cwd)["episode"]
        base = dict(Episode=eid, Family=family, Reviewed=True, Model="luna")
        run("student", "record", cwd=cwd, data=dict(base, Kind="attempt", ID="a",
            Receipt=sha(name+"a"), Task=task, Method="private attempt"))
        if complete:
            run("student", "record", cwd=cwd, data=dict(base, Kind="verified", ID="v",
                Receipt=sha(name+"v"), Independent=True, Check="tests", Evidence="private check"))
        return dict(episode=eid, procedure="collect.md", approved=True)

    run("collect", "enable")
    families = ["incident-" + str(i) for i in range(50)]
    training = [f for f in families if sha(f)[0] not in "0123"]
    heldout = next(f for f in families if sha(f)[0] in "01")
    task = "observer beacon never arrives"
    good = episode(a, "one", task, training[0])
    foreign = episode(b, "other", "foreign issue", training[1])
    pending = episode(a, "pending", "no verdict", training[2], False)
    reserved = episode(a, "reserved", "reserved task", heldout)
    dest = tmp / "labels.jsonl"
    for invalid in (pending, foreign, reserved, dict(good, approved=False),
                    dict(good, procedure="../bad.md"), good):
        run("cora", "export", dest, data=[good, invalid], reject=True)
        assert not dest.exists()
    run("cora", "export", dest, data=[good])
    assert json.loads(dest.read_bytes()) == {"input": {"query": task}, "source": "collect.md"}
    run("cora", "export", dest, data=[good], reject=True)
    model, bundle = tmp / "model", tmp / "custom.cora"
    run("train", "--knowledge", wiki, "--dataset", dest, "--output", model, binary=cora)
    run("pack", model, "--output", bundle, binary=cora)
    assert run("cora", "query", bundle, data={"query": "observer beacon"})["source"] == "collect.md"
    assert run("cora", "status")["enabled"]
    for line in (wiki.parent / "heldout.jsonl").read_text().splitlines():
        row = json.loads(line)
        got = run("cora", "query", data=row["input"])
        assert got["source"] == row["source"]
        if row["source"] is None:
            assert got["status"] == "abstain" and got["evidence"] is None
    run("cora", "query", "relative.cora", data={"query": task}, reject=True)
    run("cora", "query", data={"query": task, "retries": -1}, reject=True)
    run("cora", "query", data={"query": task, "path": "other"}, reject=True)
    print("PASS: approved-only export, native train/pack, custom retrieval, default controls")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as temp:
        smoke(Path(sys.argv[1]).resolve(strict=True), Path(temp))

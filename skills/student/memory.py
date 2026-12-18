"""Private, cross-project student summaries. Never redirect project episode commands."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def main(args, user, local, cli, brain):
    root = local / "student-shared"
    root.mkdir(parents=True, exist_ok=True)
    if root.resolve() != root.absolute() or any((p / ".git").exists() for p in (root, *root.parents)):
        raise ValueError("Shared memory needs a private non-repository directory")
    env = dict(os.environ, LITE_SKILL_HOME=str(local))
    notes = user / ".secondbrain"

    def run(*cmd, data=None):
        result = subprocess.run(cmd, input=data, cwd=root, env=env, capture_output=True, timeout=45)
        if result.returncode:
            raise ValueError("Local operation failed. Check collection, memory, receipt and private store settings.")
        return json.loads(result.stdout)

    def book(*cmd):
        # Isolate Python from the caller but allow trusted sibling imports in brain_cli.
        bootstrap = ("import runpy,sys,os;sys.path.insert(0,os.path.dirname(sys.argv[1]));"
                     "sys.argv=sys.argv[1:];runpy.run_path(sys.argv[0],run_name='__main__')")
        return run(sys.executable, "-I", "-B", "-X", "utf8", "-c", bootstrap, brain, "--db", notes / "brain.db",
                   "--bundle", notes / "okf", "--json", *cmd)

    if len(args) == 2 and args[0] in ("recall", "lesson", "otel"):
        return run(cli, "student", *args)
    if args != ["save", "--reviewed-shared"]:
        raise ValueError("Expected recall FAMILY, lesson REF, otel REF or save --reviewed-shared")
    raw = sys.stdin.buffer.read(65537)
    if len(raw) > 65536:
        raise ValueError("Summary exceeds size limit")
    saved = run(cli, "student", "record", "--lesson", data=raw)
    ref = saved["Ref"]
    item = run(cli, "student", "lesson", ref)
    if saved["Telemetry"]:
        signal = run(cli, "student", "otel", ref)
        attrs = signal["resourceLogs"][0]["scopeLogs"][0]["logRecords"][0]["attributes"]
        fields = {a["key"]: a["value"].get("stringValue") for a in attrs}
        if any(fields.get("lesson."+k) != val for k, val in
               (("ref", ref), ("outcome", item["Outcome"]), ("help", item["Help"]))):
            raise ValueError("OTLP readback mismatch")
    tag = "sref" + ref[:12]
    body = "Student reference " + ref + "\n" + "\n".join(
        key + " - " + item[key] for key in
        ("Family", "Problem", "Cause", "Method", "Evidence", "Boundary", "Outcome", "Help"))
    # A separate process may be reconciling the same accepted receipt.
    with (root / "notes.lock").open("a+b") as lock:
        lock.seek(0)
        if os.name == "nt":
            import msvcrt
            msvcrt.locking(lock.fileno(), msvcrt.LK_LOCK, 1)
        else:
            import fcntl
            fcntl.flock(lock, fcntl.LOCK_EX)
        hits = [row for row in book("list", "--tag", tag) if ref in row["content"]]
        if not hits:
            with tempfile.TemporaryDirectory(dir=root) as tmp:
                content = Path(tmp) / "summary.md"
                content.write_text(body, encoding="utf-8")
                hits = [book("add", "Student " + item["Family"] + " " + ref[:12],
                             "--content-file", content, "--tags", "student," + tag)]
        if len(hits) != 1 or body not in book("show", hits[0]["id"])["content"]:
            raise ValueError("Check the private Concept before retrying")
        return dict(saved, Concept=hits[0]["id"])


if __name__ == "__main__":
    home = Path.home()
    try:
        print(json.dumps(main(sys.argv[1:], home, Path(os.environ["APPDATA"]) / "lite-skill",
                              home / "go/bin/lite-skill.exe",
                              home / ".agents/skills/second-brain/scripts/brain_cli.py")))
    except (ValueError, OSError, subprocess.SubprocessError, KeyError, IndexError) as error:
        sys.exit(str(error) if type(error) is ValueError else "Student memory unavailable. Reconcile with the same receipt.")

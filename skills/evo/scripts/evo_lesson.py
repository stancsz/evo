"""Opt-in, revision-bound diagnostic evidence. Only record runs a skill checker."""
import contextlib
import hashlib
import json
import re
import sqlite3
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import policy


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()


def label(value):
    if not isinstance(value, str) or not re.fullmatch(r"[a-z0-9][a-z0-9_.-]{0,79}", value):
        raise ValueError("Expected a short identifier")
    return value


def trigger(value):
    if not isinstance(value, dict) or set(value) != {"operation", "symptom", "condition"}:
        raise ValueError("Expected operation, symptom and condition")
    return {k: label(v) for k, v in value.items()}


def checked(data):
    result = subprocess.run(
        [sys.executable, "-I", "-B", "-X", "utf8", str(Path(data["skill"]) / "scripts/verify.py")],
        input=json.dumps(data["payload"]).encode(), capture_output=True, timeout=30, check=True)
    reply = json.loads(result.stdout)
    if reply.get("pass") is not True:
        raise ValueError("Unverified evidence")
    return reply


def record(db, key, event):
    kind = event["verdict"]
    if kind not in ("support", "exclude", "conflict"):
        raise ValueError("Invalid verdict")
    if kind == "exclude":
        other = trigger(event["other"])
        if other == event["trigger"] or any(other[k] != event["trigger"][k]
                                           for k in ("operation", "symptom")):
            raise ValueError("Expected a lookalike with a different condition")
    incident = digest(label(event["incident"]))
    sample = digest(event["sample"])
    diagnostic = label(event["diagnostic"])
    if kind != "conflict":
        # Replays earn no credit, but competing diagnostics must reach lookup
        # even when the incident or sample was already recorded.
        if db.execute("SELECT 1 FROM evidence WHERE scope=? AND diagnostic=? "
                      "AND (incident=? OR sample=?)",
                      (key, diagnostic, incident, sample)).fetchone():
            return
    failed = label(event["failed"]) if event.get("failed") is not None else None
    db.execute("INSERT OR IGNORE INTO evidence VALUES (?,?,?,?,?,?)",
               (key, incident, sample, diagnostic, kind, failed))


def lookup(db, key):
    rows = db.execute("SELECT diagnostic, verdict, COUNT(*) FROM evidence "
                      "WHERE scope=? GROUP BY diagnostic, verdict", (key,)).fetchall()
    if len({r[0] for r in rows}) != 1:
        return None
    counts = {kind: count for _, kind, count in rows}
    n = counts.get("support", 0)
    if not n or counts.get("conflict"):
        return None
    priority = n >= 2 and counts.get("exclude", 0)
    failed = db.execute("SELECT DISTINCT failed FROM evidence WHERE scope=? AND verdict='support' "
                        "AND failed IS NOT NULL ORDER BY failed LIMIT 5", (key,))
    return dict(diagnostic=rows[0][0], evidence=n, status="priority" if priority else "hypothesis",
                failed=[row[0] for row in failed])


def main():
    data = policy.read_request()
    event = checked(data) if sys.argv[1:] == ["--record"] else None
    match = trigger(event["trigger"] if event else data["payload"])
    key = digest([data["files"], match])
    with contextlib.closing(sqlite3.connect(data["dir"] / "lessons.sqlite3")) as db, db:
        db.execute("CREATE TABLE IF NOT EXISTS evidence (scope TEXT, incident TEXT, "
                   "sample TEXT, diagnostic TEXT, verdict TEXT, failed TEXT, "
                   "PRIMARY KEY(scope,incident,sample,diagnostic,verdict))")
        if event:
            db.execute("BEGIN IMMEDIATE")
            record(db, key, event)
        return lookup(db, key)


if __name__ == "__main__":
    try:
        print(json.dumps({"lesson": main()}))
    except (ValueError, KeyError, TypeError, AttributeError, OSError,
            sqlite3.Error, subprocess.SubprocessError):
        sys.exit("Lesson unavailable or check failed")

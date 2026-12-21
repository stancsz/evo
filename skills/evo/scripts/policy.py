"""Editable policies. Store digests and authored lessons, never raw cases."""

import hashlib
import json
import os
from pathlib import Path
import sys
import tempfile

REUSES = 2
GREY_AFTER = 3
PROMPT = (
    "Sharpen the axe -- research & build new skill\n"
    "Check the index and links first. If guidance is missing, research the gap "
    "with permission, draft a focused skill and add a regression check."
)


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()[:16]


def read_request():
    data = json.load(sys.stdin.buffer)
    state = Path(data["state"])
    state.mkdir(mode=0o700, parents=True, exist_ok=True)
    data["dir"] = state
    data["version"] = digest(data["files"])
    return data


def load(data, name, default):
    path = data["dir"] / (name + ".json")
    return json.loads(path.read_bytes()) if path.exists() else default


def save(data, name, value):
    with tempfile.NamedTemporaryFile(dir=data["dir"], delete=False, mode="w") as f:
        json.dump(value, f, indent=2)
    os.replace(f.name, data["dir"] / (name + ".json"))


def record(data, lesson, case, compatible):
    if (
        not isinstance(lesson, str)
        or not lesson.strip()
        or len(lesson) > 400
        or not lesson.isprintable()
    ):
        raise SystemExit("Expected a short plain-text lesson")
    records = load(data, "evidence", {})
    key = digest([data["version"], lesson])
    row = records.setdefault(
        key, dict(id=key, files=data["files"], lesson=lesson, cases=[])
    )
    sample = digest(case)
    if not compatible:
        row["conflict"] = True
    elif sample not in row["cases"]:
        row["cases"].append(sample)
    save(data, "evidence", records)
    refresh(data)
    return key


def refresh(data):
    rows = load(data, "evidence", {}).values()
    active = [
        r
        for r in rows
        if r["files"] == data["files"]
        and not r.get("rejected")
        and not r.get("conflict")
        and len(r["cases"]) >= REUSES
    ]
    grey = load(data, "grey", {})
    save(
        data, "mobile", active + ([grey] if grey.get("files") == data["files"] else [])
    )
    return active


def feedback(data, vote=None, run=None):
    history = load(data, "health", {})
    events = history.setdefault(data["version"], {})
    if vote:
        if not run or not run.strip():
            raise SystemExit("Supply a distinct --run ID for each actual use")
        events[digest(run)] = vote
        save(data, "health", history)
    recent = list(events.values())[-GREY_AFTER:]
    grey = recent == ["miss"] * GREY_AFTER
    if vote:
        save(data, "grey", {"grey": True, "files": data["files"]} if grey else {})
        refresh(data)
    if vote == "miss":
        print(PROMPT)
    if grey:
        print(
            "GREY -- recycle proposal: repair the index, replace with a better "
            "skill or archive after review. No files removed."
        )
    return grey

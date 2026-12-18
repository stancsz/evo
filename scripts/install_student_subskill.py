"""Stage, install and roll back the Student subskill for a host skill directory.

`lite-skill install` only copies Markdown and JSON, so the Student helper
files that ship with the subskill need this compatibility installer. It keeps
the original agents-md target files byte-exact, verifies them against the
pinned digests, refuses a changed file and leaves every file it did not stage
alone. It is a dry run unless --apply is given.

Source: agents-md fc46edef71779a14fa6f79534de66f12cc5cc417
        managed/codex/skills/student
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import sys

SOURCE_SHA = "fc46edef71779a14fa6f79534de66f12cc5cc417"
SOURCE_PATH = "managed/codex/skills/student"
PINNED = {
    "SKILL.md": "c6a86583cd5a632cb1f6e8b01a14ec9527a1bc238ed1dd835247e0915cc65151",
    "knowledge/index.md": "796a67aa207c63ef64646885a9a8d6be9f01084404c02f610da7ddf1d8bad84b",
    "lite-skill.yaml": "22c16b4e7f3be2d181b7416b396f55c2831b2005bd564a8a7797a69c43a27d78",
    "memory.py": "bf0d2deaa8b91a1953d999101e436de6935af9d2e24a90b1c3858a52165f02e2",
    "transfer.py": "f1deb267bb8d83b0658ff0a83d075bcf7d04b012be1a04e14838ca038a676aa4",
}
EXECUTABLE_SUFFIXES = (".exe", ".dll", ".com", ".bat", ".cmd", ".msi", ".so", ".dylib")
DEFAULT_DESTINATION = ".codex/skills/student"


def digest(data):
    return hashlib.sha256(data).hexdigest()


def read_source(source):
    """Read the pinned files and refuse any file that drifted from the source."""
    files = []
    for name, expected in sorted(PINNED.items()):
        path = source / name
        if not path.is_file():
            raise ValueError("missing source file: " + name)
        data = path.read_bytes()
        actual = digest(data)
        if actual != expected:
            raise ValueError("changed digest for " + name + ": " + actual)
        files.append({"relative": name, "sha256": actual, "bytes": len(data)})
    return files


def stage(source, staged):
    """Copy the verified files into the staging directory."""
    staged.mkdir(parents=True, exist_ok=True)
    files = read_source(source)
    for item in files:
        target = staged / item["relative"]
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes((source / item["relative"]).read_bytes())
    plan = {"source": str(source), "staged": str(staged), "source_sha": SOURCE_SHA,
            "files": files, "applied": False}
    (staged / "student-subskill-plan.json").write_text(json.dumps(plan, indent=2), encoding="utf-8")
    return plan


def gate(staged, destination, files):
    """Refuse to install a changed file, an executable or a drifted destination."""
    problems = []
    for item in files:
        staged_file = staged / item["relative"]
        target = destination / item["relative"]
        if not staged_file.is_file():
            problems.append("staged file missing: " + item["relative"])
            continue
        if digest(staged_file.read_bytes()) != item["sha256"]:
            problems.append("staged file changed: " + item["relative"])
        if target.suffix.lower() in EXECUTABLE_SUFFIXES:
            problems.append("refusing to touch an executable: " + str(target))
        current = digest(target.read_bytes()) if target.is_file() else None
        if current != item.get("installed_sha256"):
            problems.append("destination changed: " + str(target))
    return problems


def apply_plan(staged, destination, files, backup_root):
    """Back up every replaced file and copy the staged files into place."""
    manifest = {"backups": [], "applied": [], "destination": str(destination)}
    for item in files:
        target = destination / item["relative"]
        entry = {"target": str(target), "relative": item["relative"], "existed": target.is_file()}
        if target.is_file():
            copy = backup_root / item["relative"]
            copy.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(target, copy)
            entry["backup"] = str(copy)
        manifest["backups"].append(entry)
    manifest_path = backup_root / "backup-manifest.json"
    manifest_path.parent.mkdir(parents=True, exist_ok=True)
    manifest_path.write_text(json.dumps(manifest, indent=2), encoding="utf-8")
    try:
        for item in files:
            source = staged / item["relative"]
            target = destination / item["relative"]
            if not source.is_file():
                continue
            if target.is_file() and target.read_bytes() == source.read_bytes():
                continue
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source, target)
            manifest["applied"].append(str(target))
    except OSError:
        rollback(backup_root, destination)
        raise
    manifest_path.write_text(json.dumps(manifest, indent=2), encoding="utf-8")
    return manifest


def rollback(backup_root, destination):
    """Restore the backed up files and remove the ones the install created."""
    manifest = json.loads((backup_root / "backup-manifest.json").read_text(encoding="utf-8"))
    restored = []
    for entry in manifest["backups"]:
        target = Path(entry["target"])
        if entry.get("existed") and entry.get("backup"):
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(entry["backup"], target)
            restored.append(str(target))
        elif target.exists():
            target.unlink()
            restored.append(str(target))
    return restored


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path,
                        default=Path(__file__).resolve().parents[1] / "skills" / "student")
    parser.add_argument("--staged", type=Path, required=True)
    parser.add_argument("--home", type=Path, required=True)
    parser.add_argument("--destination", default=DEFAULT_DESTINATION)
    parser.add_argument("--apply", action="store_true", help="install into the home after validation")
    parser.add_argument("--rollback", type=Path, help="restore a backup directory")
    args = parser.parse_args(argv)
    home = args.home.resolve()
    staged = args.staged.resolve()
    if args.rollback:
        restored = rollback(args.rollback.resolve(), home / args.destination)
        print(json.dumps({"rolled_back": restored}, indent=2))
        return 0
    destination = home / args.destination
    try:
        plan = stage(args.source.resolve(), staged)
    except ValueError as error:
        print(json.dumps({"applied": False, "refused": [str(error)]}, indent=2))
        return 1
    files = plan["files"]
    for item in files:
        target = destination / item["relative"]
        item["installed_sha256"] = digest(target.read_bytes()) if target.is_file() else None
    plan["destination"] = str(destination)
    plan["applied"] = False
    if args.apply:
        problems = gate(staged, destination, files)
        if problems:
            print(json.dumps({"applied": False, "refused": problems}, indent=2))
            return 1
        backup = staged / "backups"
        plan["backup"] = str(backup)
        plan["applied"] = True
        plan["manifest"] = apply_plan(staged, destination, files, backup)
    (staged / "student-subskill-plan.json").write_text(json.dumps(plan, indent=2), encoding="utf-8")
    print(json.dumps({key: plan[key] for key in
                      ("applied", "destination", "source_sha", "files")}, indent=2))
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (ValueError, OSError, KeyError, TypeError) as error:
        sys.exit("Student subskill staging held: " + str(error))

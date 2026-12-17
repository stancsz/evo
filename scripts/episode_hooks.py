"""Preview or install a dedicated user-level Codex observer. Preserve other hooks."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import tempfile

EVENTS = ("SessionStart", "UserPromptSubmit", "PostToolUse", "SubagentStart",
          "SubagentStop", "Stop", "Interrupt")


def update(raw, exe):
    if not exe.is_absolute() or not exe.is_file() or '"' in str(exe):
        raise ValueError("Expected an existing absolute executable")
    config = json.loads(raw.decode("utf-8-sig"))
    hooks = config.setdefault("hooks", {})
    command = f'"{exe}" collect observe'
    changed = False
    for event in EVENTS:
        groups = hooks.setdefault(event, [])
        existing = [h for g in groups for h in g.get("hooks", [])
                    if " collect observe" in h.get("command", "")]
        if existing:
            if len(existing) != 1 or existing[0]["command"] != command:
                raise ValueError("Conflicting episode observer")
            continue
        groups.append({"hooks": [{"type": "command", "command": command, "timeout": 5}]})
        changed = True
    if not changed:
        return raw
    return (json.dumps(config, ensure_ascii=False, indent=2) + "\n").encode()


def install(home, exe, backup, apply=False):
    dest = home / "hooks.json"
    if dest.is_symlink():
        raise ValueError("Unsafe hook file")
    before = dest.read_bytes() if dest.exists() else b"{}"
    after = update(before, exe)
    if apply and before != after:
        backup.mkdir(parents=True, exist_ok=True)
        with (backup / "hooks.json").open("xb") as f:
            f.write(before)
        with tempfile.NamedTemporaryFile(dir=home, delete=False) as f:
            f.write(after)
        try:
            if (dest.read_bytes() if dest.exists() else b"{}") != before:
                raise RuntimeError("Hooks changed during preview")
            os.replace(f.name, dest)
        finally:
            Path(f.name).unlink(missing_ok=True)
    return {"changed": before != after, "apply": apply,
            "sha256": hashlib.sha256(exe.read_bytes()).hexdigest()}


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path, required=True)
    parser.add_argument("--backup", type=Path, required=True)
    parser.add_argument("--apply", action="store_true")
    args = parser.parse_args()
    print(install(Path(os.getenv("CODEX_HOME", Path.home() / ".codex")),
                  args.exe, args.backup, args.apply))


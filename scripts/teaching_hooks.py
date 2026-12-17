"""Install only metadata observers. No provider access or student dispatch."""
import argparse
import json
import os
from pathlib import Path
import tempfile


def update(raw, command, events):
    config = json.loads(raw.decode("utf-8-sig"))
    hooks = config.setdefault("hooks", {})
    changed = False
    for event in events:
        groups = hooks.setdefault(event, [])
        commands = [h.get("command", "") for g in groups for h in g.get("hooks", [])]
        if command in commands:
            continue
        if any(" transfer-observe" in c for c in commands):
            raise ValueError("Existing observer has a different path")
        groups.append({"hooks": [{"type": "command", "command": command, "timeout": 5}]})
        changed = True
    if not changed:
        return raw
    return (json.dumps(config, ensure_ascii=False, indent=2) + "\n").encode()


def install(home, exe, backup, apply=False):
    if not exe.is_file() or not exe.is_absolute():
        raise ValueError("Use an existing absolute Lite Skill executable")
    entries = []
    for host, config in ((".codex", "hooks.json"), (".claude", "settings.json")):
        dest = home / host / config
        if not dest.exists():
            continue
        raw = dest.read_bytes()
        events = ["Stop", "SubagentStop"]
        if host == ".codex":
            events.append("Interrupt")
        new = update(raw, f'"{exe}" transfer-observe', events)
        if new != raw:
            entries.append((dest, raw, new))
    if apply:
        backup.mkdir(parents=True, exist_ok=True)
        for dest, raw, new in entries:
            with (backup / dest.name).open("xb") as out:
                out.write(raw)
            with tempfile.NamedTemporaryFile(dir=dest.parent, delete=False) as out:
                out.write(new)
            if dest.read_bytes() != raw:
                raise RuntimeError("Configuration changed, installation stopped")
            os.replace(out.name, dest)
    return len(entries)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path, required=True)
    parser.add_argument("--backup", type=Path, required=True)
    parser.add_argument("--apply", action="store_true")
    args = parser.parse_args()
    print(install(Path.home(), args.exe, args.backup, args.apply))


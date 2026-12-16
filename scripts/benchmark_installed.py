"""Replay captured skill contexts locally. Only aggregate counts are printed."""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import tempfile

import tiktoken
import yaml


def tokens(text):
    return len(ENCODING.encode(text, disallowed_special=()))


ENCODING = tiktoken.get_encoding("o200k_base")


def retrieve(root, topic):
    output = subprocess.check_output(
        ["lite-skill", "run", str(root), "--evidence", topic],
        encoding="utf-8", timeout=30,
    )
    packet = json.loads(output)
    if packet["preflight"] != "passed" or packet["completion"] != "passed":
        raise ValueError("Incomplete integrity checks")
    return output


def growth_check(root, topic):
    """Vary unrelated text while preserving the original named ranges."""
    with tempfile.TemporaryDirectory() as temp:
        staged = Path(temp)
        manifest = (root / "lite-skill.yaml").read_text(encoding="utf8")
        # The check uses only declared package files, never a host directory.
        subprocess.check_output(
            ["lite-skill", "check", str(root), "--action", "inspect"], timeout=30
        )
        spec = yaml.safe_load(manifest)
        if "unrelated.md" in spec["files"]:
            raise ValueError("Reserved growth fixture name")
        for relative in spec["files"]:
            if Path(relative).is_absolute() or ".." in Path(relative).parts:
                raise ValueError("Unsafe manifest path")
            target = staged / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(root / relative, target)
        expected = retrieve(root, topic)
        for n in (1, 100):
            noise = "".join(f"## Unrelated {i}\nUNRELATED_CANARY_{i}\n" for i in range(n))
            (staged / "unrelated.md").write_bytes(noise.encode())
            expanded = dict(spec, files=spec["files"] + ["unrelated.md"])
            (staged / "lite-skill.yaml").write_bytes(yaml.safe_dump(expanded).encode())
            if retrieve(staged, topic) != expected:
                raise ValueError("Unrelated text changed the response")


def measure(row):
    """Both captures contain every visible message, including repeat reads."""
    root = Path(row["root"])
    entry = (root / row.get("entry", "SKILL.md")).read_text(encoding="utf-8-sig")
    before = row["before"]
    after = row["after"]
    if not before["outcome"] or before["outcome"] != after["outcome"]:
        raise ValueError("Behavior differs")
    if not before["messages"] or not after["messages"]:
        raise ValueError("Missing transcript")
    parts = [entry]
    for topic in row["topics"]:
        output = retrieve(root, topic)
        if any(term in output for term in row.get("exclude", [])):
            raise ValueError("Unrelated passage returned")
        parts.extend([f"lite-skill run <root> --evidence {topic}", output])
    if not row["topics"]:
        raise ValueError("No retrieval measured")
    growth_check(root, row["topics"][0])
    old_entry = tokens(before["entry"])
    new_entry = tokens(entry)
    old = old_entry + sum(map(tokens, before["messages"]))
    new = sum(map(tokens, parts + after["messages"]))
    return dict(host=row["host"], skill=row["skill"], entry_before=old_entry,
                entry_after=new_entry, before=old, after=new,
                saved_pct=round(100 * (old - new) / old, 2),
                entry_sha256=hashlib.sha256(entry.encode()).hexdigest())


def compare(rows):
    result = []
    for host in sorted({row["host"] for row in rows}):
        group = [row for row in rows if row["host"] == host]
        if len(group) != len({r["skill"] for r in group}):
            raise ValueError("Duplicate skill")
        sums = {k: sum(r[k] for r in group)
                for k in ("entry_before", "entry_after", "before", "after")}
        result.append(dict(host=host, **sums,
                           passed=(5 * sums["entry_after"] <= sums["entry_before"]
                                   and all(r["after"] < r["before"] for r in group)),
                           task_target_met=2 * sums["after"] <= sums["before"]))
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("suite", type=Path, help="Private UTF-8 JSON array of paired captures")
    args = parser.parse_args()
    rows = [measure(r) for r in json.loads(args.suite.read_text(encoding="utf-8-sig"))]
    totals = compare(rows)
    print(json.dumps(dict(encoding="o200k_base", rows=rows, totals=totals), indent=2))
    if not totals or not all(t["passed"] for t in totals):
        raise SystemExit(1)


if __name__ == "__main__":
    main()

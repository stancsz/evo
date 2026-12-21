"""Audit local evidence, record feedback and print review-only patches."""

import argparse
import difflib
import json
from pathlib import Path
import re
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import policy


def patch(name, before, after):
    if not before:
        print("diff --git a/{0} b/{0}\nnew file mode 100644".format(name))
    sys.stdout.writelines(
        difflib.unified_diff(
            before.splitlines(True),
            after.splitlines(True),
            fromfile="a/" + name if before else "/dev/null",
            tofile="b/" + name,
        )
    )


def draft(name, spec, base, entry):
    if not re.fullmatch("[a-z][a-z0-9-]{0,48}", name) or (base / name).exists():
        raise SystemExit("Use a fresh lowercase topic name")
    if not isinstance(spec, dict) or set(spec) != {"trigger", "procedure", "cases"}:
        raise SystemExit("Expected trigger, procedure and cases")
    cases = spec["cases"]
    if (
        not isinstance(cases, list)
        or not cases
        or not all(
            isinstance(c, dict)
            and {"input", "output"} <= set(c) <= {"input", "output", "lesson"}
            for c in cases
        )
    ):
        raise SystemExit("Include at least one input/output regression case")
    for c in cases:
        if "lesson" in c and (
            not isinstance(c["lesson"], str)
            or not c["lesson"].strip()
            or not c["lesson"].isprintable()
            or len(c["lesson"]) > 400
        ):
            raise SystemExit("Use a short, single-line reviewed lesson")
    if not all(
        isinstance(spec[k], str) and spec[k].strip() for k in ("trigger", "procedure")
    ):
        raise SystemExit("Describe the trigger and procedure")
    patch(
        "SKILL.md",
        entry,
        entry.rstrip() + f"\n\n## Related\n\n- [{name}]({name}/SKILL.md)\n",
    )
    patch(
        name + "/SKILL.md",
        "",
        f"---\ntype: skill\nname: {name}\n"
        f"description: {json.dumps(spec['trigger'])}\n---\n\n# {name}\n\n{spec['procedure']}\n",
    )
    patch(name + "/scripts/cases.json", "", json.dumps(cases, indent=2) + "\n")
    patch(
        name + "/scripts/verify.py",
        "",
        Path(__file__).with_name("verify.py").read_text(encoding="utf-8"),
    )


def main():
    p = argparse.ArgumentParser()
    g = p.add_mutually_exclusive_group()
    g.add_argument("--audit", action="store_true")
    g.add_argument("--feedback", choices=["helpful", "miss"])
    g.add_argument("--reject", metavar="ID")
    g.add_argument("--propose", metavar="ID")
    g.add_argument("--link", metavar="FILE")
    g.add_argument("--draft", metavar="NAME")
    p.add_argument("--run")
    args = p.parse_args()
    data = policy.read_request()
    base = Path(data["skill"])
    entry = (base / "SKILL.md").read_text(encoding="utf-8")
    if args.feedback:
        policy.feedback(data, args.feedback, args.run)
        return
    if args.link:
        # Only propose a link the author selected, never walk unlinked folders.
        target = (base / args.link).resolve(strict=True)
        rel = target.relative_to(base).as_posix()
        if (
            not re.fullmatch(r"[A-Za-z0-9_./-]+[.]md", rel)
            or not target.is_file()
            or rel == "SKILL.md"
            or f"]({rel})" in entry
        ):
            raise SystemExit("Expected an unlinked local Markdown file")
        name = (
            target.parent.name
            if target.name in ("SKILL.md", "index.md")
            else target.stem
        )
        patch(
            "SKILL.md", entry, entry.rstrip() + f"\n\n## Related\n\n- [{name}]({rel})\n"
        )
        return
    if args.draft:
        draft(args.draft, data["payload"], base, entry)
        return
    rows = policy.load(data, "evidence", {})
    if args.reject:
        if args.reject not in rows:
            raise SystemExit("Unknown lesson")
        rows[args.reject]["rejected"] = True
        policy.save(data, "evidence", rows)
        policy.refresh(data)
        print("Rejected", args.reject)
        return
    active = policy.refresh(data)
    if args.propose:
        row = next((r for r in active if r["id"] == args.propose), None)
        if not row:
            raise SystemExit("No current, verified candidate with that ID")
        if row["lesson"] in entry:
            raise SystemExit("Lesson already present")
        patch(
            "SKILL.md",
            entry,
            entry.rstrip() + "\n\n## Verified practice\n\n" + row["lesson"] + "\n",
        )
        return
    policy.feedback(data)
    issues = list(data["issues"])
    if len(entry.encode()) > 4096:
        issues.append("Long entry: move details into linked topics.")
    if not (base / "scripts/verify.py").exists():
        issues.append("No local verifier. Add cases before promoting advice.")
    seen = {}
    for path in data["files"]:
        file = Path(path)
        if file.suffix != ".md":
            continue
        text = file.read_text(encoding="utf-8").strip()
        if text in seen:
            issues.append(f"Duplicate guidance: {seen[text]} and {file.name}")
        seen[text] = file.name
    for row in rows.values():
        if row.get("rejected"):
            continue
        if row["files"] != data["files"]:
            issues.append("Retire or recheck stale lesson " + row["id"])
            continue
        if row.get("conflict"):
            issues.append("Conflicting advice withheld: " + row["id"])
            continue
        print(
            row["id"],
            len(row["cases"]),
            "distinct checks",
            "advisory" if row in active else "pending",
            row["lesson"],
        )
    if issues:
        print(policy.PROMPT)
        print(*issues, sep="\n")
    if not active:
        print("No verified proposals ready.")


if __name__ == "__main__":
    main()

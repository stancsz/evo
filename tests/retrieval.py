"""Fixed, synthetic CLI replay. Pass the baseline executable followed by the candidate."""

import os
from pathlib import Path
import subprocess
import sys
import tempfile
import tiktoken

# Folder, literal, paraphrase, expected instruction
TASKS = [
    (
        "audio",
        "noise reduction",
        "remove background noise",
        "Sample room tone before filtering speech.",
    ),
    (
        "color",
        "color grading",
        "fix dark footage",
        "Check exposure on a dark frame before adjusting skin tones.",
    ),
    (
        "captions",
        "caption timing",
        "sync subtitles with speech",
        "Align subtitles to the first spoken word.",
    ),
    (
        "export",
        "video export",
        "render a smaller video",
        "Choose a bitrate that fits the delivery size.",
    ),
    (
        "cells",
        "cell cleanup",
        "clean pasted tabs",
        "Replace tabs with spaces and keep leading zeros.",
    ),
    (
        "dates",
        "date parsing",
        "convert local dates",
        "Require an explicit locale before reading a date.",
    ),
    (
        "currency",
        "currency conversion",
        "exchange foreign money",
        "Record the exchange rate and effective day.",
    ),
    (
        "git",
        "branch recovery",
        "restore deleted branch",
        "Inspect the reflog before restoring a branch.",
    ),
    (
        "diff",
        "patch review",
        "inspect staged changes",
        "Compare the staged diff against the intended scope.",
    ),
    (
        "image",
        "image resize",
        "shrink a photo",
        "Preserve the photo aspect ratio when resizing.",
    ),
]
DISTRACTORS = [
    ("mix", "audio balance", "Match speech volume across clips."),
    ("grade", "exam grading", "Score the answer using the rubric."),
    ("formats", "video formats", "Check container compatibility."),
    ("calendar", "date display", "Show local time on the calendar."),
    ("archive", "file recovery", "Restore a deleted file from backup."),
]
PAIRS = [(0, 1), (1, 3), (0, 2), (2, 3), (4, 5), (4, 6), (5, 6), (7, 8), (3, 9), (1, 9)]
RULES = [
    "Keep the original media intact. Write previews to a separate destination. Check the result against the original before replacing any deliverable. Retain the source throughout review.",
    "Keep raw values available for comparison. Test a copy of the affected rows and verify identifiers against the original before exporting the cleaned table.",
    "Inspect the working tree and preserve local edits. Do not publish or change shared history without explicit permission.",
    "Keep the original image and inspect a preview before saving.",
]
ENC = tiktoken.get_encoding("o200k_base")


def group(i):
    return 0 if i < 4 else 1 if i < 7 else 2 if i < 9 else 3


def fixture(root):
    library = root / "skills"
    library.mkdir()
    links = []
    for i, rule in enumerate(RULES):
        (library / f"rule{i}.md").write_text(rule)
    for i, (name, title, body) in enumerate(
        [(n, q, b) for n, q, _, b in TASKS] + DISTRACTORS
    ):
        folder = library / name
        folder.mkdir()
        (folder / "SKILL.md").write_text(
            f"---\nname: {name}\ndescription: {title}. {body}\n---\n# {title}\n{body}\n\n"
            f"## Required\n[Policy](../rule{group(i)}.md)\n"
        )
        links.append(f"[{name}]({name}/SKILL.md)")
    (library / "SKILL.md").write_text("# Library\n\n" + "\n\n".join(links))


def replay(binary, candidate):
    rows = []
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        fixture(root)
        env = dict(os.environ, HOME=tmp, USERPROFILE=tmp, EVO_HOME=str(root / "state"))

        def trial(kind, i, query, j=None):
            transcript = []

            def ask(*args):
                assert len(transcript) < 2
                p = subprocess.run(
                    [binary, "ask", *args],
                    cwd=root,
                    env=env,
                    text=True,
                    capture_output=True,
                    timeout=10,
                )
                transcript.append(
                    subprocess.list2cmdline(["evo", "ask", *args])
                    + "\n"
                    + p.stdout
                    + p.stderr
                )
                return p.stdout if p.returncode == 0 else ""

            name, _, _, body = TASKS[i]
            if j is None:
                if kind.startswith("global"):
                    out = ask("--discover", query)
                else:
                    out = ask("skills", "--find" if candidate else "--search", query)
                routes = [
                    s.strip()
                    for s in out.splitlines()
                    if s.strip().startswith("evo ask ")
                ]
                if kind == "retrieve":
                    if routes and body not in out:
                        out = ask(*routes[0].split()[2:])
                    ok = body in out and RULES[group(i)] in out
                else:
                    ok = any(
                        name in route.replace("\\", "/").replace("/", " ").split()
                        for route in routes[:3]
                    )
                    ok = ok or (body in out and RULES[group(i)] in out)
            else:
                second = TASKS[j][0]
                args = ["skills/" + name, "--root", "skills"]
                out = (
                    ask(*args, "--include", "skills/" + second)
                    if candidate
                    else ask(*args) + ask("skills/" + second, "--root", "skills")
                )
                ok = all(TASKS[k][3] in out and RULES[group(k)] in out for k in (i, j))
            rows.append(
                (
                    kind,
                    i,
                    ok,
                    len(transcript),
                    sum(len(ENC.encode(x)) for x in transcript),
                )
            )

        for i, (_, literal, other, _) in enumerate(TASKS):
            trial("literal", i, literal)
            trial("paraphrase", i, other)
            trial("retrieve", i, literal)
        for i, j in PAIRS:
            trial("compose", i, "", j)
        if candidate:
            for i, (_, literal, other, _) in enumerate(TASKS):
                trial("global literal", i, literal)
                trial("global paraphrase", i, other)
    for kind in dict.fromkeys(r[0] for r in rows):
        group_rows = [r for r in rows if r[0] == kind]
        print(
            kind,
            [sum(r[k] for r in group_rows) for k in (2, 3, 4)],
            "misses",
            [r[1] for r in group_rows if not r[2]],
        )
    print("paired totals", [sum(r[k] for r in rows[:40]) for k in (2, 3, 4)])
    return rows


if __name__ == "__main__":
    versions = [
        replay(Path(exe).resolve(), bool(n)) for n, exe in enumerate(sys.argv[1:])
    ]
    if len(versions) == 2:
        assert all(not old[2] or new[2] for old, new in zip(*versions)), (
            "Lost a correct trial"
        )

"""Build a private candidate from reviewed, independently checked direct demonstrations."""

import hashlib
import json
from pathlib import Path
import argparse
import re
import subprocess
import sqlite3
from contextlib import closing


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def build(cases, ledger, output, cora):
    if not cora.is_absolute() or not cora.is_file():
        raise ValueError("choose a trusted absolute CoRA executable")
    pages, labels, provenance = {}, [], []
    seen = set()
    for demo in cases:
        if (
            demo.get("approved") is not True
            or demo.get("verified") is not True
            or demo.get("partition") != "train"
            or demo.get("model") != "gpt-6.3-astra"
            or demo.get("effort") != "high"
        ):
            raise ValueError("unapproved or mismatched teacher")
        for key in ("receipt", "episode", "project", "oracle"):
            if not re.fullmatch("[0-9a-f]{64}", demo[key]):
                raise ValueError("expected digest")
        name = demo["page"]
        if not re.fullmatch("[a-z0-9_-]+", name) or name == "index":
            raise ValueError("unsafe label")
        if demo["receipt"] in seen or demo["episode"] in seen:
            raise ValueError("duplicate demonstration")
        seen.update([demo["receipt"], demo["episode"]])
        db = ledger / demo["project"] / "private.sqlite"
        if db.is_symlink() or db.parent.is_symlink():
            raise ValueError("unsafe project")
        with closing(sqlite3.connect(db.as_uri() + "?mode=ro", uri=True)) as c:
            completed = c.execute(
                "select status from live_turns where episode=?", (demo["episode"],)
            ).fetchone()
            if completed != ("completed",):
                raise ValueError("missing completed turn")
        text = demo["reviewed_page"]
        symptom = demo["query"]
        if not symptom.strip() or not text.strip() or len(symptom) > 2048:
            raise ValueError("invalid teaching material")
        pages.setdefault(name, []).append(text)
        labels.append(dict(input=dict(query=symptom), source=name + ".md"))
        provenance.append(
            {k: demo[k] for k in ("receipt", "oracle", "episode", "project", "page")}
        )
    if len(pages) < 3:
        raise ValueError("at least three procedures required")
    output.mkdir(parents=True, exist_ok=False)
    folder = output / "knowledge"
    folder.mkdir()
    for name, parts in pages.items():
        (folder / (name + ".md")).write_bytes(
            (
                "---\ntype: Procedure\ntitle: "
                + name
                + "\n---\n"
                + "\n\n".join(parts)
                + "\n"
            ).encode()
        )
    (folder / "index.md").write_bytes(
        ("\n".join(f"- [{name}.md]({name}.md)" for name in pages) + "\n").encode()
    )
    training = output / "train.jsonl"
    training.write_bytes("".join(json.dumps(row) + "\n" for row in labels).encode())
    checkpoint = output / "checkpoint"
    adapter = output / "candidate.cora"
    subprocess.run(
        [
            cora,
            "train",
            "--dataset",
            training,
            "--knowledge",
            folder,
            "--output",
            checkpoint,
        ],
        check=True,
    )
    subprocess.run([cora, "pack", checkpoint, "--output", adapter], check=True)
    subprocess.run([cora, "validate", adapter], check=True)
    manifest = dict(
        evidence=provenance,
        training=digest(training),
        pages={p.name: digest(p) for p in folder.glob("*.md")},
        executable=digest(cora),
        adapter=digest(adapter),
    )
    (output / "manifest.json").write_text(
        json.dumps(manifest, indent=2), encoding="utf8"
    )
    return manifest


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    for name in ("approved", "ledger", "output", "cora"):
        p.add_argument(name, type=Path)
    a = p.parse_args()
    build(
        json.loads(a.approved.read_bytes()),
        a.ledger.resolve(strict=True),
        a.output,
        a.cora,
    )

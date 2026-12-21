"""Development-only context regression. Requires tiktoken and a built CLI."""

import os
from pathlib import Path
import subprocess
import tempfile

import tiktoken

encoder = tiktoken.get_encoding("o200k_base")
binary = Path(os.getenv("EVO_BIN", "target/debug/evo")).resolve()
with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    entry = "# Writing\n\nUse evo ask . to choose a topic.\n\n"
    guides = []
    for i in range(30):
        entry += f"- [Topic {i}](topic-{i}.md)\n"
        body = f"# Procedure {i}\n\n" + (
            "Confirm the result against the original sample. " * 40
        )
        (root / f"topic-{i}.md").write_text(body)
        guides.append(body)
    (root / "SKILL.md").write_text(entry)
    baseline = len(encoder.encode(entry + "\n".join(guides)))
    transcript = entry
    for args in (["ask", "."], ["ask", ".", "topic-7"]):
        transcript += "\nevo " + " ".join(args) + "\n"
        transcript += subprocess.check_output([binary, *args], cwd=root, text=True)
    actual = len(encoder.encode(transcript))
    assert "Procedure 7" in transcript and "Procedure 8" not in transcript
    assert actual < baseline
    print(f"Synthetic 30-topic fixture: full {baseline}, guided {actual} tokens.")

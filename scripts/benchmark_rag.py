"""Replay identical local tasks on two binaries. Requires tiktoken for o200k_base."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time

import tiktoken

ENC = tiktoken.get_encoding("o200k_base")
EXAMPLE = Path(__file__).resolve().parents[1] / "examples" / "learning"
SCOPE = ["--skill", "clean-cells", "--version", "v1", "--trigger", "pasted-tabs"]


def tokens(text):
    return len(ENC.encode_ordinary(text))


def replay(old, new, count):
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        env = dict(os.environ, LITE_SKILL_HOME=str(root / "state"), OTEL_SDK_DISABLED="true")

        def call(binary, *args):
            result = subprocess.run([binary, *args], cwd=root, env=env, capture_output=True)
            if result.returncode:
                raise RuntimeError((args, result.stderr.decode()))
            return result.stdout.decode()

        call(old, "init", "source")
        original = (EXAMPLE / "SKILL.md").read_text(encoding="utf-8")
        original += "\n" + "Check the separator against a preserved copy. " * 15 + "ENDTARGET\n"
        for i in range(count):
            original += f"\n## Optional: Extra topic {i}\n\n" + "Independent calendar details. " * 24 + "\n"
        (root / "source/SKILL.md").write_text(original, encoding="utf-8")
        manifest = root / "source/lite-skill.yaml"
        manifest.write_text(manifest.read_text().replace("my-skill", "clean-cells"))
        call(old, "lock", "source", "--reviewed")
        call(old, "optimize", "source", "--out", "previous")
        call(new, "optimize", "source", "--out", "current")
        call(new, "run", *SCOPE, "--check", "cases", "--cases", EXAMPLE / "checks.json",
             "--candidate", EXAMPLE / "lesson.md")
        plain = call(old, "run", "previous")
        assert plain == call(new, "run", "current")
        rows = {}
        for label, binary, folder in [("full", old, "source"), ("previous", old, "previous"),
                                      ("thin", new, "current")]:
            entry = (root / folder / "SKILL.md").read_text(encoding="utf-8")
            parts = [entry]
            started = time.perf_counter()

            def step(*args):
                output = call(binary, *args)
                # Normalize the directory name and include command text in both traces.
                parts.extend(["lite-skill " + " ".join(args).replace(folder, "pkg"), output])
                return output

            if label == "thin":
                items = json.loads(step("ask", folder, "tabs", *SCOPE))
                ref = next(i for i in items if i["kind"] == "reference")
                assert ref["more"] and any(i["kind"] == "experience" for i in items)
                step("show", folder, ref["id"], "--offset", str(ref["next_offset"]))
            else:
                if label == "previous":
                    hit = json.loads(step("run", folder, "--query", "tabs"))["wiki"][0]
                    step("search", "--root", folder + "/knowledge", "--scope", "skill", "--id", hit["id"])
                else:
                    step("run", folder)
                lesson = step("wiki", "list", *SCOPE).split()[0]
                step("wiki", "show", *SCOPE, lesson)
            elapsed = (time.perf_counter() - started) * 1000
            combined = "\n".join(parts)
            assert "ENDTARGET" in combined and "Collapse tabs" in combined
            if label == "thin":
                assert "Extra topic" not in combined
            rows[label] = dict(entry=tokens(entry), through_completion=sum(map(tokens, parts)),
                               calls=(len(parts)-1)//2, ms=round(elapsed, 1))
        assert rows["thin"]["through_completion"] < rows["previous"]["through_completion"]
        assert rows["thin"]["through_completion"] < rows["full"]["through_completion"]
        print(json.dumps(dict(unrelated=count, plain=tokens(plain), results=rows)))
        return rows["thin"]["entry"]


if __name__ == "__main__":
    previous, current = [str(Path(p).resolve(strict=True)) for p in sys.argv[1:]]
    small = replay(previous, current, 1)
    large = replay(previous, current, 100)
    assert large <= 1.05 * small and large <= 300

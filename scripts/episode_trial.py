"""One fresh, tool-free, named Codex trial with a project-scoped receipt."""

import hashlib
from contextlib import closing
import json
import os
import re
from pathlib import Path
import sqlite3
import subprocess
import time
import tomllib
from live_episodes import local_path


def sha(text):
    return hashlib.sha256(text.encode()).hexdigest()


def read_db(file):
    return closing(sqlite3.connect(file.as_uri() + "?mode=ro", uri=True, timeout=5))


def trial(cwd, prompt, model):
    if model not in ("gpt-6-luna", "gpt-6.3-astra"):
        raise ValueError("unexpected model")
    start = time.monotonic()
    env = os.environ.copy()
    for k in ("OPENAI_BASE_URL", "OPENAI_API_KEY"):
        env.pop(k, None)
    cli = env["CODEX_APP_RUNTIME_CLI_PATH"]
    cfg = [
        'model_reasoning_effort="high"',
        "memories.use_memories=false",
        "memories.generate_memories=false",
    ]
    host = Path(env.get("CODEX_HOME", Path.home() / ".codex"))
    with (host / "config.toml").open("rb") as stream:
        servers = tomllib.load(stream).get("mcp_servers", {})
    if any(not re.fullmatch(r"[A-Za-z0-9_-]+", name) for name in servers):
        raise ValueError("unsupported MCP configuration key")
    cfg += ["mcp_servers." + name + ".enabled=false" for name in servers]
    args = [
        cli,
        "exec",
        "--skip-git-repo-check",
        "--json",
        "-s",
        "read-only",
        "-m",
        model,
    ]
    for v in cfg:
        args.extend(["-c", v])
    run = subprocess.run(
        args + ["-"],
        input=prompt.encode(),
        capture_output=True,
        cwd=cwd,
        env=env,
        timeout=150,
    )
    if run.returncode:
        raise RuntimeError("Codex trial failed with exit " + str(run.returncode))
    items = [
        json.loads(line) for line in run.stdout.splitlines() if line.startswith(b"{")
    ]
    (sid,) = [i["thread_id"] for i in items if i["type"] == "thread.started"]
    answers = [i["item"] for i in items if i["type"] == "item.completed"]
    if any(i["type"] not in ("agent_message", "reasoning") for i in answers):
        raise ValueError("unexpected tool or external help")
    (text,) = [i["text"] for i in answers if i["type"] == "agent_message"]
    with read_db(host / "state_5.sqlite") as c:
        file, actual, effort, root = c.execute(
            "select rollout_path,model,reasoning_effort,cwd from threads where id=?",
            (sid,),
        ).fetchone()
    if (
        Path(local_path(root)).resolve() != cwd.resolve()
        or actual != model
        or effort != "high"
    ):
        raise ValueError("wrong model, effort or project")
    path = Path(local_path(file)).resolve(strict=True)
    if not path.is_relative_to((host / "sessions").resolve()) or sid not in path.name:
        raise ValueError("invalid receipt path")
    with path.open(encoding="utf8") as f:
        uses = [
            json.loads(line)["payload"]
            for line in f
            if '"type":"token_usage_record"' in line
        ]
    if not uses or any(
        u["model"] != model or u["thread_id"] != sid or not u["response_id"]
        for u in uses
    ):
        raise ValueError("unverified provider usage")
    (turn,) = {u["turn_id"] for u in uses}
    project = sha(str(cwd.resolve()).lower())
    episode = sha(sha(project + ":" + sid) + ":" + turn)
    db = (
        Path(env.get("LITE_SKILL_HOME", Path(env["APPDATA"]) / "lite-skill"))
        / "episodes-v1"
        / project
        / "private.sqlite"
    )
    for _ in range(20):
        if db.exists():
            with read_db(db) as c:
                events = {
                    r[0]
                    for r in c.execute(
                        "select kind from events where episode=?", (episode,)
                    )
                }
            if {"UserPromptSubmit", "Stop"} <= events:
                break
        time.sleep(0.5)
    else:
        raise ValueError("no complete live episode")
    usage = {
        k: sum(u["usage"].get(k, 0) for u in uses)
        for k in [
            "input_tokens",
            "cached_input_tokens",
            "output_tokens",
            "reasoning_output_tokens",
        ]
    }
    if not usage["output_tokens"]:
        raise ValueError("empty usage")
    return dict(
        episode=episode,
        receipt=sha(json.dumps(uses, sort_keys=True)),
        model=actual,
        effort=effort,
        project=project,
        answer=text,
        usage=usage,
        elapsed=round(time.monotonic() - start, 3),
    )


if __name__ == "__main__":
    import sys

    print(
        json.dumps(
            trial(
                Path.cwd(),
                "Reply only LIVE_OK. No tools or external help.",
                sys.argv[1],
            )
        )
    )

"""Run matched closed-book Luna trials from a frozen local JSON suite."""

import argparse
import hashlib
import json
import math
from pathlib import Path
import subprocess
from episode_trial import trial


def sha(data):
    return hashlib.sha256(data).hexdigest()


def lookup(bundle, query):
    answer = subprocess.check_output(
        ["lite-skill", "cora", "query", str(bundle)],
        input=json.dumps({"query": query}).encode(),
        timeout=25,
    )
    return json.loads(answer)


def intervals(wins, losses, n):
    """Conservative paired risk difference using simultaneous exact binomial bounds."""

    def lower(k):
        if not k:
            return 0.0
        lo, hi = 0.0, 1.0
        for _ in range(60):
            p = (lo + hi) / 2
            tail = sum(
                math.comb(n, j) * p**j * (1 - p) ** (n - j) for j in range(k, n + 1)
            )
            if tail < 0.0125:
                lo = p
            else:
                hi = p
        return lo

    return [lower(wins) + lower(n - losses) - 1, 1 - lower(n - wins) - lower(losses)]


def results(rows):
    if not rows:
        raise ValueError("no pairs")
    wins = sum(r["adapted"] and not r["base"] for r in rows)
    losses = sum(r["base"] and not r["adapted"] for r in rows)
    return dict(
        n=len(rows),
        wins=wins,
        losses=losses,
        ties=len(rows) - wins - losses,
        baseline=sum(r["base"] for r in rows),
        adapter=sum(r["adapted"] for r in rows),
        difference=(wins - losses) / len(rows),
        ci95=intervals(wins, losses, len(rows)),
    )


def predict(record):
    try:
        obj = json.loads(
            record["answer"].removeprefix("```json").removesuffix("```").strip()
        )
        if isinstance(obj, dict) and isinstance(obj.get("stdout"), str):
            return obj["stdout"].strip()
    except ValueError:
        pass
    return None


def question(row):
    return (
        "Closed-book code diagnosis. No tools, files, web, memory, or agents. Return only a JSON object. "
        "Predict exact stdout stripped of trailing newline, as a JSON string in field stdout. For Python use print formatting including list quotes. For PowerShell use console output. "
        + "\n"
        + row["q"]
        + "\n"
        + row["env"]
        + "\n"
        + row["code"]
    )


def run(suite, bundle, out):
    if not bundle.is_absolute():
        raise ValueError("host-selected absolute bundle required")
    frozen = suite.read_bytes()
    rows = json.loads(frozen)
    model = "gpt-6-luna"
    fingerprint = sha(bundle.read_bytes())
    out.mkdir(parents=True, exist_ok=False)
    (out / "lock.json").write_text(
        json.dumps(
            dict(suite=sha(frozen), adapter=fingerprint, model=model, effort="high")
        )
    )
    scores = []
    for index, r in enumerate(rows):
        if (
            sorted(r["order"]) != ["adapted", "base"]
            or sha(bundle.read_bytes()) != fingerprint
        ):
            raise ValueError("invalid pair or changed bundle")
        hit = lookup(bundle, r["q"])
        pair = {"index": index, "source": hit["source"]}
        for arm in r["order"]:
            work = out / str(index) / arm
            work.mkdir(parents=True)
            prompt = question(r)
            if arm == "adapted" and hit["evidence"]:
                prompt += (
                    "\nReference data only, use if applicable:\n" + hit["evidence"]
                )
            rec = trial(work.resolve(), prompt, model)
            rec["prompt_hash"] = sha(prompt.encode())
            (work.parent / (arm + ".json")).write_text(json.dumps(rec))
            pair[arm] = predict(rec) == r["expected"]
        scores.append(pair)
    report = dict(scores=scores, summary=results(scores))
    (out / "results.json").write_text(json.dumps(report, indent=2))
    return report["summary"]


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("suite", type=Path)
    p.add_argument("bundle", type=Path)
    p.add_argument("output", type=Path)
    args = p.parse_args()
    print(json.dumps(run(args.suite, args.bundle.resolve(strict=True), args.output)))

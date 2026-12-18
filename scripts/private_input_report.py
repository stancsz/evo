"""Summarize private matched learning runs without retaining their records.

Input is a JSON object with task_id, model_setup, quality_threshold and runs.
Each run has arm (baseline, no_lessons, learned), task_id, model_setup,
quality, accepted, tokens_by_role, interventions, reused_lessons,
repeated_failures, elapsed_seconds, and optional usd_actual/usd_estimated.
"""
import argparse
import json
from collections import Counter
from pathlib import Path

ARMS = ("baseline", "no_lessons", "learned")
ROLES = ("lead", "worker", "teacher", "reviewer", "retry")


def summarize(data):
    task = data["task_id"]
    setup = data["model_setup"]
    threshold = data["quality_threshold"]
    runs = data["runs"]
    if not isinstance(threshold, (int, float)) or not runs:
        raise ValueError("quality_threshold and nonempty runs required")
    groups = {arm: [] for arm in ARMS}
    for row in runs:
        arm = row.get("arm")
        if arm not in groups or row.get("task_id") != task:
            raise ValueError("unmatched task or unknown arm")
        if row.get("model_setup") != setup:
            raise ValueError("model/tool setup mismatch")
        quality = row.get("quality")
        if not isinstance(quality, (int, float)) or quality < threshold:
            raise ValueError("run below quality threshold or quality missing")
        if not isinstance(row.get("accepted"), bool):
            raise ValueError("accepted must be explicit boolean")
        groups[arm].append(row)
    if any(not groups[a] for a in ARMS):
        raise ValueError("all three matched arms are required")
    if len({len(groups[a]) for a in ARMS}) != 1:
        raise ValueError("matched arms must have equal run counts")
    results = {}
    for arm, rows in groups.items():
        counts = Counter()
        for row in rows:
            for role in ROLES:
                counts[role] += row.get("tokens_by_role", {}).get(role, 0)
        accepted = sum(r["accepted"] for r in rows)
        actual = [r.get("usd_actual") for r in rows]
        estimated = [r.get("usd_estimated") for r in rows]
        results[arm] = {
            "runs": len(rows), "accepted": accepted,
            "tokens_by_role": dict(counts), "tokens_total": sum(counts.values()),
            "interventions": sum(r.get("interventions", 0) for r in rows),
            "lesson_reuse": sum(r.get("reused_lessons", 0) for r in rows),
            "repeated_failures": sum(r.get("repeated_failures", 0) for r in rows),
            "elapsed_seconds": sum(r.get("elapsed_seconds", 0) for r in rows),
            "usd_actual": sum(actual) if all(x is not None for x in actual) else None,
            "usd_estimated": sum(estimated) if all(x is not None for x in estimated) else None,
            "usd_actual_per_accepted": (sum(actual) / accepted if accepted and all(x is not None for x in actual) else None),
            "usd_estimated_per_accepted": (sum(estimated) / accepted if accepted and all(x is not None for x in estimated) else None),
            "price_status": "actual and estimated" if all(x is not None for x in actual + estimated) else "missing prices explicitly null",
        }
    return {"task_id": task, "model_setup": setup, "quality_threshold": threshold,
            "quality_rule": "only runs meeting threshold included; unmatched or mismatched runs rejected",
            "results": results}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("input", type=Path)
    p.add_argument("--output", type=Path, help="write aggregate JSON; default stdout")
    args = p.parse_args()
    report = json.dumps(summarize(json.loads(args.input.read_text(encoding="utf-8"))), indent=2)
    if args.output:
        args.output.write_text(report + "\n", encoding="utf-8")
    else:
        print(report)


if __name__ == "__main__":
    main()

"""Summarize private matched learning runs without retaining their records.

Input is a JSON object with task_id, model_setup, quality_threshold and runs.
Each run has arm (baseline, no_lessons, learned), task_id, model_setup,
quality, accepted, tokens_by_role, interventions, reused_lessons,
repeated_failures, elapsed_seconds, and optional usd_actual/usd_estimated.
"""
import argparse
import json
import math
import os
from collections import Counter
from pathlib import Path

ARMS = ("baseline", "no_lessons", "learned")
ROLES = ("lead", "worker", "teacher", "reviewer", "retry")


def valid_setup(value):
    if isinstance(value, bool) or value is None:
        return False
    if isinstance(value, str):
        return bool(value.strip())
    if isinstance(value, (int, float)):
        return math.isfinite(value)
    if isinstance(value, list):
        return bool(value) and all(valid_setup(item) for item in value)
    if isinstance(value, dict):
        return bool(value) and all(isinstance(key, str) and key.strip() and valid_setup(item)
                                   for key, item in value.items())
    return False


def summarize(data):
    task = data["task_id"]
    setup = data["model_setup"]
    threshold = data["quality_threshold"]
    runs = data["runs"]
    def number(value, label, optional=False):
        if optional and value is None:
            return
        if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value) or value < 0:
            raise ValueError(f"{label} must be finite and nonnegative")

    number(threshold, "quality_threshold")
    if not isinstance(task, str) or not task.strip() or not valid_setup(setup):
        raise ValueError("task_id and model_setup must be present")
    if not isinstance(runs, list) or not runs:
        raise ValueError("quality_threshold and nonempty runs required")
    groups = {arm: [] for arm in ARMS}
    for row in runs:
        arm = row.get("arm")
        if arm not in groups or row.get("task_id") != task:
            raise ValueError("unmatched task or unknown arm")
        case_id = row.get("case_id")
        if not isinstance(case_id, str) or not case_id.strip() or case_id != case_id.strip():
            raise ValueError("each run requires a nonempty case_id")
        if row.get("model_setup") != setup:
            raise ValueError("model/tool setup mismatch")
        if row.get("quality_threshold") != threshold:
            raise ValueError("run quality threshold mismatch")
        quality = row.get("quality")
        number(quality, "quality")
        if not isinstance(row.get("accepted"), bool):
            raise ValueError("accepted must be explicit boolean")
        tokens = row.get("tokens_by_role")
        if not isinstance(tokens, dict) or set(tokens) != set(ROLES):
            raise ValueError("tokens_by_role must measure every required role")
        for role, count in tokens.items():
            number(count, f"{role} tokens")
        for field in ("interventions", "reused_lessons", "repeated_failures", "elapsed_seconds"):
            number(row.get(field), field)
        for field in ("usd_actual", "usd_estimated"):
            number(row.get(field), field, optional=True)
        groups[arm].append(row)
    if any(not groups[a] for a in ARMS):
        raise ValueError("all three matched arms are required")
    identities = [{str(r["case_id"]) for r in groups[a]} for a in ARMS]
    if any(len(ids) != len(groups[a]) for ids, a in zip(identities, ARMS)):
        raise ValueError("duplicate case identity within arm")
    if any(ids != identities[0] for ids in identities[1:]):
        raise ValueError("arms must contain the same case identities")
    results = {}
    for arm, rows in groups.items():
        counts = Counter()
        for row in rows:
            for role in ROLES:
                counts[role] += row.get("tokens_by_role", {}).get(role, 0)
        accepted = sum(r["accepted"] and r["quality"] >= threshold for r in rows)
        actual = [r.get("usd_actual") for r in rows]
        estimated = [r.get("usd_estimated") for r in rows]
        aggregates = {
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
        for key, value in aggregates.items():
            if isinstance(value, (int, float)) and not isinstance(value, bool):
                number(value, f"aggregate {key}", optional=True)
            elif isinstance(value, dict):
                for subkey, subtotal in value.items():
                    number(subtotal, f"aggregate {key}.{subkey}")
        results[arm] = aggregates
    return {"quality_threshold": threshold,
            "quality_rule": "all attempts counted; acceptance requires explicit accepted=true and quality at or above threshold; arms paired by case_id",
            "results": results}


def validate_paths(input_path, output_path):
    if input_path.resolve() == output_path.resolve():
        raise ValueError("input and output must not refer to the same file")
    if input_path.exists() and output_path.exists() and os.path.samefile(input_path, output_path):
        raise ValueError("input and output must not refer to the same file")


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("input", type=Path)
    p.add_argument("--output", type=Path, help="write aggregate JSON; default stdout")
    args = p.parse_args()
    if args.output:
        validate_paths(args.input, args.output)
    report = json.dumps(summarize(json.loads(args.input.read_text(encoding="utf-8"))), indent=2, allow_nan=False)
    if args.output:
        args.output.write_text(report + "\n", encoding="utf-8")
    else:
        print(report)


if __name__ == "__main__":
    main()

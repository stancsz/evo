"""Exact regression cases. Unknown inputs need independent review."""

import json
from pathlib import Path
import sys

case = json.load(sys.stdin.buffer)
cases = json.loads(Path(__file__).with_name("cases.json").read_bytes())


# Only the reviewed fixture can supply a lesson. Never accept advice from stdin.
def canonical(value):
    return json.dumps(value, sort_keys=True, allow_nan=False)


matches = [row for row in cases if canonical(row["input"]) == canonical(case["input"])]
passed = len(matches) == 1 and canonical(matches[0]["output"]) == canonical(
    case["output"]
)
reply = {"pass": passed}
if passed and matches[0].get("lesson"):
    reply.update(lesson=matches[0]["lesson"], compatible=True)
print(json.dumps(reply))

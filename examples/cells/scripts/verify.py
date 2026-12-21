"""Independently derive the expected value from the original input."""

import json
import sys

case = json.load(sys.stdin.buffer)
source = case["input"]
expected = " ".join(source.split())
print(
    json.dumps(
        {
            "pass": bool(expected) and expected == case["output"],
            "compatible": True
            if any(c.isspace() and c != " " for c in source)
            else None,
            "lesson": "Check pasted tabs and nonbreaking spaces before comparing identifiers.",
        }
    )
)

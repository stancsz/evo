"""Wrapper around a trusted skill's independent check."""

import json
from pathlib import Path
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import policy

data = policy.read_request()
case = data["payload"]
if not isinstance(case, dict) or set(case) != {"input", "output"}:
    raise SystemExit("Expected exactly input and output")
script = Path(data["skill"]) / "scripts" / "verify.py"
try:
    result = subprocess.run(
        [sys.executable, "-I", str(script)],
        timeout=30,
        input=json.dumps(case).encode(),
        capture_output=True,
    )
    reply = json.loads(result.stdout) if result.returncode == 0 else {}
except (subprocess.TimeoutExpired, ValueError):
    reply = {}
if not isinstance(reply, dict) or reply.get("pass") is not True:
    print(policy.PROMPT)
    raise SystemExit("Check did not pass. No learning credit.")
# Only a trusted checker can attest the lesson is consistent with stable rules.
if isinstance(reply.get("compatible"), bool) and reply.get("lesson"):
    key = policy.record(data, reply["lesson"], case["input"], reply["compatible"])
    print(
        "Verified evidence" if reply["compatible"] else "Conflicting advice withheld",
        key,
    )
else:
    print("Verified result only")

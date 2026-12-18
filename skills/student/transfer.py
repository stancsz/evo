"""Lead-only local evidence index. Only lite-skill active establishes eligibility."""
from datetime import datetime, timezone
import hashlib
import json
import math
import os
from pathlib import Path, PurePosixPath
import re
import sqlite3
import subprocess
import sys

STUDENTS = ("gpt-6-luna", "gpt-6.1-terra", "gpt-6.2-sol")
MASTER = "gpt-6.3-astra"
FIELDS = "Skill Environment Model Effort Version Digest Run Review Stage Outcome Lesson".split()
METRICS = ("Tokens", "AstraTokens", "USD", "Seconds")
STAGES = ("taught", "practice", "independent", "assisted", "instructor")
REPEAT_LIMIT = 2
LESSON_FIELDS = ("Family", "Problem", "Cause", "Method", "Boundary", "Evidence",
                 "Scope", "Positive", "Negative")
FIELD_CAP = 1024
METHOD_CAP = 2048
BODY_CAP = 8192
RETRIEVAL_CAP = 4096
ARTIFACT_CAP = 256
ARTIFACT_BYTES = 8 * 1024 * 1024
LITERAL_CAP = 128
LITERAL_LIMIT = 16
CANDIDATE_CAP = 8192
VALIDATOR_KEYS = ("Version", "Required", "Forbidden")
VALIDATOR_VERSION = 1
VISUAL_SUFFIXES = (".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp", ".avif")
ACTIONS = ("record", "history", "route", "register", "capabilities", "capture",
           "retrieve", "promote", "qualify", "withdraw", "retire", "validate")


def token(value):
    if not isinstance(value, str) or not re.fullmatch(r"[A-Za-z0-9_.:@+-]{1,128}", value):
        raise ValueError("Expected a compact identifier")
    return value


def digest(value):
    if not isinstance(value, str) or not re.fullmatch("[a-f0-9]{64}", value):
        raise ValueError("Expected a SHA256 evidence reference")
    return value


def bounded(value, cap=FIELD_CAP):
    if not isinstance(value, str):
        raise ValueError("Expected text")
    value = value.strip()
    if len(value) > cap:
        raise ValueError("Text exceeds the evidence size limit")
    return value


def expiry_stamp(value):
    """Normalize one explicit opt-in expiry to UTC."""
    if not isinstance(value, str) or not value.strip() or len(value) > 40:
        raise ValueError("Expected an ISO-8601 expiry")
    try:
        moment = datetime.fromisoformat(value.strip().replace("Z", "+00:00"))
    except ValueError:
        raise ValueError("Expected an ISO-8601 expiry")
    if moment.tzinfo is None:
        moment = moment.replace(tzinfo=timezone.utc)
    return moment.astimezone(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")


def expired(stamp, moment=None):
    """True only for a reviewed item that opted into an expiry that has passed."""
    if not stamp:
        return False
    now = moment or datetime.now(timezone.utc)
    return now >= datetime.fromisoformat(stamp.replace("Z", "+00:00"))


def artifact(project, spec):
    """Verify one project-local visual artifact reference and its hash."""
    if not isinstance(spec, dict):
        raise ValueError("Expected an artifact reference")
    path = bounded(spec.get("Path", ""), ARTIFACT_CAP)
    declared = digest(spec.get("Hash"))
    if not path or "://" in path or path.startswith(("/", "\\")) or re.match(r"^[A-Za-z]:", path):
        raise ValueError("Artifact reference must be a project-local relative path")
    if any(part == ".." for part in PurePosixPath(path.replace("\\", "/")).parts):
        raise ValueError("Artifact reference escapes the project")
    root = Path(project).resolve()
    walk = root
    for part in PurePosixPath(path.replace("\\", "/")).parts:
        walk = walk / part
        if walk.is_symlink():
            raise ValueError("Artifact reference must not be a symlink")
    target = (root / path).resolve()
    if target != root and root not in target.parents:
        raise ValueError("Artifact reference escapes the project")
    if not target.is_file():
        raise ValueError("Artifact reference is missing")
    if target.suffix.lower() not in VISUAL_SUFFIXES:
        raise ValueError("Artifact reference is not a visual file")
    if target.stat().st_size > ARTIFACT_BYTES:
        raise ValueError("Artifact exceeds the size limit")
    content = target.read_bytes()
    actual = hashlib.sha256(content).hexdigest()
    if actual != declared:
        raise ValueError("Artifact hash does not match the file")
    return {"Path": target.relative_to(root).as_posix(), "Hash": actual, "Bytes": len(content)}


def artifacts_verified(lesson, project):
    """Re-verify stored visual references against the current local bytes."""
    artifacts = lesson.get("Artifacts")
    if not artifacts:
        return True
    for label in ("Positive", "Negative"):
        spec = artifacts.get(label)
        if not spec:
            return False
        try:
            artifact(project, spec)
        except ValueError:
            return False
    return True


def validator_spec(value):
    """Accept only declarative required and forbidden literal properties."""
    if not isinstance(value, dict) or set(value) - set(VALIDATOR_KEYS):
        raise ValueError("Expected a declarative validator of required and forbidden properties")
    if value.get("Version", VALIDATOR_VERSION) != VALIDATOR_VERSION:
        raise ValueError("Unsupported validator version")
    spec = {}
    for key in ("Required", "Forbidden"):
        items = value.get(key, [])
        if not isinstance(items, list) or len(items) > LITERAL_LIMIT:
            raise ValueError("Invalid validator property")
        literals = []
        for item in items:
            if not isinstance(item, str) or not item.strip() or len(item) > LITERAL_CAP:
                raise ValueError("Invalid validator literal")
            literals.append(item)
        spec[key] = literals
    if not spec["Required"] and not spec["Forbidden"]:
        raise ValueError("A validator needs a required or forbidden property")
    if set(spec["Required"]) & set(spec["Forbidden"]):
        raise ValueError("A validator cannot require and forbid the same literal")
    spec["Version"] = VALIDATOR_VERSION
    return spec


def evaluate_validator(spec, candidate):
    """Check a bounded candidate against required and forbidden literal properties."""
    missing = [item for item in spec.get("Required", []) if item not in candidate]
    forbidden = [item for item in spec.get("Forbidden", []) if item in candidate]
    return {"accepted": not missing and not forbidden, "missing": missing, "forbidden": forbidden}


def capability_key(skill, environment):
    return skill + "@" + environment


def active(scope):
    command = ["lite-skill", "active"]
    override = os.environ.get("LITE_SKILL_BIN")
    if override:
        command = ([sys.executable, override] if override.endswith(".py") else [override]) + ["active"]
    proc = subprocess.run(command, input=json.dumps(scope),
                          capture_output=True, encoding="utf-8", timeout=15)
    if proc.returncode:
        if proc.stderr.strip() in ("lite-skill: sql: no rows in result set", "lite-skill: no approved revision"):
            return None
        raise ValueError("Qualification lookup failed. Hold and inspect lite-skill active.")
    row = json.loads(proc.stdout)
    token(row["version"])
    if not re.fullmatch("[a-f0-9]{64}", row["digest"]) or not row["instruction"]:
        raise ValueError("Invalid signed release response")
    return row


def attempts(db, skill, environment=None, model=None):
    rows = []
    for body, at in db.execute("SELECT body,at FROM events WHERE skill=? ORDER BY rowid", (skill,)):
        row = dict(json.loads(body), at=at)
        if environment is not None and row["Environment"] != environment:
            continue
        if model is not None and row["Model"] != model:
            continue
        rows.append(row)
    return rows


def summarize(rows):
    """Quality and cost per accepted work, counting every attempt and retry once."""
    accepted = sum(r["Outcome"] == "pass" and r["Stage"] == "independent" for r in rows)
    failures = sum(r["Outcome"] != "pass" for r in rows)
    per_accept = {}
    for key in METRICS:
        known = bool(rows) and all(r[key] is not None for r in rows)
        total = sum(r[key] for r in rows if r[key] is not None)
        per_accept[key] = total / accepted if accepted and known else None
    return {"attempts": len(rows), "accepted": accepted, "retries": failures,
            "pass_rate": accepted / len(rows) if rows else None, "per_accept": per_accept}


def record(db, data):
    row = {k: token(data[k]) for k in FIELDS}
    if row["Model"] not in STUDENTS or data["Reviewer"] != MASTER:
        raise ValueError("Require observed student and Astra 6.3 review")
    if row["Stage"] not in STAGES:
        raise ValueError("Unknown stage")
    if row["Outcome"] not in ("pass", "fail", "critical"):
        raise ValueError("Unknown outcome")
    for key in ("Run", "Review", "Digest"):
        if not re.fullmatch("[a-f0-9]{64}", row[key]):
            raise ValueError("Expected SHA256 evidence references")
    if row["Review"] == row["Run"]:
        raise ValueError("Separate review evidence required")
    for key in METRICS:
        value = data.get(key)
        if value is not None and (type(value) not in (int, float) or not math.isfinite(value) or value < 0
                                  or (key.endswith("Tokens") and type(value) is not int)):
            raise ValueError("Invalid metric")
        row[key] = value
    if data.get("Variant") is not None:
        row["Variant"] = token(data["Variant"])
    if row["Tokens"] is not None and (row["AstraTokens"] or 0) > row["Tokens"]:
        raise ValueError("Inconsistent token totals")
    seen = attempts(db, row["Skill"], row["Environment"], row["Model"])
    if row["Stage"] == "instructor" and not any(r["Stage"] == "independent" and r["Outcome"] == "pass"
                                                for r in seen):
        raise ValueError("Only a qualified student may teach")
    independent = [r for r in seen if r["Stage"] == "independent"
                   and r["Version"] == row["Version"] and r["Digest"] == row["Digest"]]
    consecutive = 0
    for past in reversed(independent):
        if past["Outcome"] == "pass":
            break
        consecutive += 1
    if row["Stage"] == "independent" and consecutive >= REPEAT_LIMIT:
        raise ValueError("Repeated mistake needs an Astra check before another independent attempt")
    payload = json.dumps(row, sort_keys=True)
    with db:
        db.execute("INSERT OR IGNORE INTO events VALUES (?, ?, ?, CURRENT_TIMESTAMP)",
                   (row["Run"], row["Skill"], payload))
        if db.execute("SELECT body FROM events WHERE run=?", (row["Run"],)).fetchone() != (payload,):
            raise ValueError("Run already recorded with different evidence")
    return {"recorded": row["Run"], "qualification_changed": False}


def evaluate(rows, release, effort, model):
    """Grade one student against the current signed release."""
    mine = [r for r in rows if r["Model"] == model and r["Effort"] == effort]
    current = [r for r in mine if r["Version"] == release["version"] and r["Digest"] == release["digest"]]
    independent = [r for r in current if r["Stage"] == "independent"]
    failures = 0
    for row in reversed(independent):
        if row["Outcome"] == "pass":
            break
        failures += 1
    passed = [r for r in independent if r["Outcome"] == "pass"]
    prior = [r for r in mine if r["Stage"] == "independent" and r["Outcome"] == "pass"
             and (r["Version"], r["Digest"]) != (release["version"], release["digest"])]
    return {"qualified": bool(passed) and failures == 0, "failures": failures,
            "repeated": failures >= REPEAT_LIMIT, "regression": bool(prior) and not passed,
            "passes": len(passed), "lesson": passed[-1]["Lesson"] if passed else None,
            "cost": summarize(mine)}


def route(db, skill, environment, data, rows, project):
    """Match the cheapest qualified student, or name the next learning step."""
    effort = token(data.get("Effort", "high"))
    mode = data["Mode"]
    result = {"dispatch": False, "reviewer": MASTER, "eligible": []}
    status = db.execute("SELECT status FROM capabilities WHERE capability=?",
                         (capability_key(skill, environment),)).fetchone()
    if status and status[0] != "active":
        return dict(result, next="retire", reason="capability_retired", model=MASTER, effort="high")
    invalid = invalidated_lessons(db, capability_key(skill, environment))
    invalid = invalid | drifted_lessons(db, capability_key(skill, environment), project)
    stale = expired_lessons(db, capability_key(skill, environment))
    stale_pass = {}
    for row in rows:
        if row["Lesson"] in stale and row["Stage"] == "independent" and row["Outcome"] == "pass":
            stale_pass[row["Model"]] = row
    if invalid:
        rows = [row for row in rows if row["Lesson"] not in invalid]
    if stale:
        rows = [row for row in rows if row["Lesson"] not in stale]
    if mode == "new":
        return dict(result, next="demonstrate", model=MASTER, effort="high", contrast=False)
    if mode == "taste":
        return dict(result, next="demonstrate", model=MASTER, effort="high", contrast=True)
    graded = []
    for model in STUDENTS:
        scope = dict(Project=project, Skill=skill, Environment=environment, Model=model, Effort=effort)
        release = active(scope)
        if not release:
            continue
        if not re.fullmatch("[a-f0-9]{64}", str(release.get("digest", ""))) or not release.get("instruction"):
            raise ValueError("Invalid signed release response")
        state = evaluate(rows, release, effort, model)
        graded.append((model, release, state))
        if state["qualified"]:
            result["eligible"].append(dict(model=model, effort=effort, version=release["version"],
                digest=release["digest"], audit=release.get("review_due"), **state["cost"]))
    if result["eligible"]:
        best = sorted(result["eligible"], key=lambda c: (
                        -(c["pass_rate"] if c["pass_rate"] is not None else 0.0),
                        c["per_accept"]["Tokens"] if c["per_accept"]["Tokens"] is not None else math.inf,
                        c["per_accept"]["Seconds"] if c["per_accept"]["Seconds"] is not None else math.inf,
                        c["per_accept"]["USD"] if c["per_accept"]["USD"] is not None else math.inf,
                        -c["accepted"], c["model"]))[0]
        lesson = next((state["lesson"] for model, release, state in graded
                       if model == best["model"] and state["lesson"]), None)
        return dict(result, next="independent", model=best["model"], effort=effort,
                    digest=best["digest"], version=best["version"], lesson=lesson)
    for model, release, state in graded:
        if model in stale_pass:
            return dict(result, next="requalify", model=model, effort=effort,
                        digest=release["digest"], reason="stale_guidance")
    for model, release, state in graded:
        if state["repeated"]:
            return dict(result, next="check", model=model, effort=effort, reviewer=MASTER,
                        reason="repeated_mistake", digest=release["digest"])
    for model, release, state in graded:
        if state["regression"]:
            return dict(result, next="requalify", model=model, effort=effort,
                        digest=release["digest"], reason="regression")
    for model, release, state in graded:
        if state["failures"]:
            return dict(result, next="check", model=model, effort=effort, reviewer=MASTER,
                        reason="repair", digest=release["digest"])
    taught = [r for r in rows if r["Stage"] in ("taught", "practice")]
    if taught:
        return dict(result, next="practice", model=taught[-1]["Model"], effort=effort)
    return dict(result, next="demonstrate", model=MASTER, effort="high")


def handle(db, action, data, project):
    ensure_tables(db)
    if action == "capabilities":
        return {"capabilities": list_capabilities(db)}
    if action == "withdraw":
        return withdraw(db, data)
    skill, environment = token(data["Skill"]), token(data["Environment"])
    if action == "record":
        return record(db, data)
    if action == "register":
        return register(db, skill, environment, data)
    if action == "retire":
        return retire(db, skill, environment)
    if action == "capture":
        return capture(db, skill, environment, data, project)
    if action == "retrieve":
        return retrieve(db, skill, environment, data, project)
    if action == "promote":
        return promote(db, skill, environment, data, project)
    if action == "validate":
        return validate(db, skill, environment, data)
    if action == "qualify":
        return qualify(db, skill, environment, data, project)
    rows = attempts(db, skill, environment)
    if action == "history":
        return {"latest": rows[-10:], **summarize(rows)}
    if action != "route" or data["Mode"] not in ("new", "taste", "repeat"):
        raise ValueError("Use route with new, taste or repeat")
    return route(db, skill, environment, data, rows, project)


def ensure_tables(db):
    db.execute("CREATE TABLE IF NOT EXISTS events(run TEXT PRIMARY KEY, skill TEXT, body TEXT, at TEXT)")
    db.execute("CREATE TABLE IF NOT EXISTS capabilities(capability TEXT PRIMARY KEY, skill TEXT, "
               "environment TEXT, status TEXT, at TEXT)")
    db.execute("CREATE TABLE IF NOT EXISTS lessons(ref TEXT PRIMARY KEY, capability TEXT, author TEXT, "
               "family TEXT, body TEXT, state TEXT, reason TEXT, variants TEXT, expires TEXT, at TEXT)")
    db.execute("CREATE TABLE IF NOT EXISTS graduates(capability TEXT, learner TEXT, ref TEXT, variant TEXT, "
               "digest TEXT, version TEXT, at TEXT, PRIMARY KEY(capability, learner, ref))")
    db.execute("CREATE TABLE IF NOT EXISTS checks(capability TEXT, learner TEXT, ref TEXT, criterion TEXT, "
               "evidence TEXT, validator TEXT, outcome TEXT, candidate TEXT, version TEXT, digest TEXT, at TEXT, "
               "PRIMARY KEY(capability, learner, ref))")
    for table, column in (("lessons", "expires"), ("checks", "validator"), ("checks", "outcome"),
                          ("checks", "candidate"), ("checks", "version"), ("checks", "digest")):
        columns = {row[1] for row in db.execute("PRAGMA table_info(%s)" % table)}
        if column not in columns:
            db.execute("ALTER TABLE %s ADD COLUMN %s TEXT" % (table, column))


def invalidated_lessons(db, capability):
    """Lessons withdrawn or superseded lose the eligibility they granted."""
    return {ref for ref, state in db.execute(
        "SELECT ref,state FROM lessons WHERE capability=?", (capability,)) if state != "active"}


def expired_lessons(db, capability):
    """Reviewed items that opted into an expiry that has passed."""
    return {ref for ref, stamp in db.execute(
        "SELECT ref,expires FROM lessons WHERE capability=?", (capability,)) if expired(stamp)}


def live_lesson(db, ref):
    """True while a lesson stays active and inside its opt-in expiry."""
    row = db.execute("SELECT state,expires FROM lessons WHERE ref=?", (ref,)).fetchone()
    return bool(row) and row[0] == "active" and not expired(row[1])


def drifted_lessons(db, capability, project):
    """Lessons whose visual references no longer match the local files."""
    return {ref for ref, body in db.execute(
        "SELECT ref,body FROM lessons WHERE capability=?", (capability,))
        if not artifacts_verified(json.loads(body), project)}


def list_capabilities(db):
    rows = []
    for key, skill, environment, status in db.execute(
            "SELECT capability,skill,environment,status FROM capabilities ORDER BY capability"):
        lessons = sum(1 for ref, in db.execute("SELECT ref FROM lessons WHERE capability=?", (key,))
                      if live_lesson(db, ref))
        graduates = sum(1 for ref, in db.execute("SELECT ref FROM graduates WHERE capability=?", (key,))
                         if live_lesson(db, ref))
        rows.append({"Capability": key, "Skill": skill, "Environment": environment, "Status": status,
                     "Lessons": lessons, "Graduates": graduates})
    return rows


def register(db, skill, environment, data):
    """Capability registry: one stable capability id per skill and environment."""
    status = data.get("Status", "active")
    if status not in ("active", "retired"):
        raise ValueError("Unknown capability status")
    key = capability_key(skill, environment)
    with db:
        db.execute("INSERT INTO capabilities(capability,skill,environment,status,at) VALUES (?,?,?,?,"
                   "CURRENT_TIMESTAMP) ON CONFLICT(capability) DO UPDATE SET status=excluded.status",
                   (key, skill, environment, status))
    return {"Capability": key, "Status": status}


def retire(db, skill, environment):
    """Retire a capability so no lesson, replay or graduation survives it."""
    key = capability_key(skill, environment)
    if not db.execute("SELECT 1 FROM capabilities WHERE capability=?", (key,)).fetchone():
        raise ValueError("Unknown capability")
    with db:
        db.execute("UPDATE capabilities SET status='retired' WHERE capability=?", (key,))
        db.execute("DELETE FROM graduates WHERE capability=?", (key,))
    return {"Capability": key, "Status": "retired"}


def capture(db, skill, environment, data, project):
    """Capture one reviewed demonstration as a bounded, scoped lesson."""
    key = capability_key(skill, environment)
    row = db.execute("SELECT status FROM capabilities WHERE capability=?", (key,)).fetchone()
    if not row:
        raise ValueError("Register the capability before capturing a demonstration")
    if row[0] != "active":
        raise ValueError("Capability is retired")
    if data.get("Reviewer") != MASTER:
        raise ValueError("A demonstration needs an Astra 6.3 review")
    review = digest(data["Review"])
    author = token(data["Author"]) if data.get("Author") else MASTER
    family = token(data["Family"])
    body = {}
    for field in LESSON_FIELDS:
        body[field] = bounded(data.get(field, ""), METHOD_CAP if field == "Method" else FIELD_CAP)
    scope = [token(part.strip()) for part in body["Scope"].split(",") if part.strip()]
    if not scope or not body["Method"]:
        raise ValueError("A lesson needs a method and a scope")
    body["Scope"] = ",".join(scope)
    if data.get("Taste") and not (body["Positive"] and body["Negative"]):
        raise ValueError("Taste demonstrations need positive and negative references")
    if data.get("Taste"):
        for label, field in (("Positive", "PositiveArtifact"), ("Negative", "NegativeArtifact")):
            if not data.get(field):
                raise ValueError("Taste demonstrations need positive and negative artifact references")
            body["Artifacts"] = body.get("Artifacts", {})
            body["Artifacts"][label] = artifact(project, data[field])
    if data.get("Validator") is not None:
        body["Validator"] = validator_spec(data["Validator"])
    body["Repeated"] = bool(data.get("Repeated"))
    if body["Repeated"] and not body.get("Validator"):
        raise ValueError("A repeated lesson needs a declarative validator")
    expires = expiry_stamp(data["Expires"]) if data.get("Expires") else None
    size = sum(len(value) if isinstance(value, str) else len(json.dumps(value))
               for value in body.values())
    if size > BODY_CAP:
        raise ValueError("Lesson exceeds the evidence size limit")
    variant = token(data["Variant"]) if data.get("Variant") else None
    supersedes = token(data["Supersedes"]) if data.get("Supersedes") else None
    if supersedes:
        prior = db.execute("SELECT capability FROM lessons WHERE ref=?", (supersedes,)).fetchone()
        if not prior:
            raise ValueError("Unknown superseded lesson")
        if prior[0] != key:
            raise ValueError("The superseded lesson belongs to another capability")
    payload = json.dumps({"capability": key, "author": author, "family": family, "body": body,
                          "scope": scope, "review": review, "supersedes": supersedes,
                          "expires": expires}, sort_keys=True)
    ref = hashlib.sha256(payload.encode("utf-8")).hexdigest()
    with db:
        db.execute("INSERT OR IGNORE INTO lessons(ref,capability,author,family,body,state,reason,variants,expires,at) "
                   "VALUES (?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP)",
                   (ref, key, author, family, json.dumps(body, sort_keys=True), "active", "",
                    json.dumps([variant] if variant else []), expires))
        if supersedes:
            db.execute("UPDATE lessons SET state='superseded', reason='astra_correction' WHERE ref=?",
                       (supersedes,))
    return {"Ref": ref, "Capability": key, "Family": family, "Scope": scope, "Expires": expires}


def retrieve(db, skill, environment, data, project):
    """Compact retrieval of a matching lesson for another learner."""
    key = capability_key(skill, environment)
    row = db.execute("SELECT status FROM capabilities WHERE capability=?", (key,)).fetchone()
    if not row:
        return {"retrieved": False, "reason": "unknown_capability"}
    if row[0] != "active":
        return {"retrieved": False, "reason": "capability_retired"}
    context = token(data["Context"])
    family = token(data["Family"]) if data.get("Family") else None
    candidates = []
    stale = False
    drifted = False
    for ref, author, name, body, state, variants, stamp in db.execute(
            "SELECT ref,author,family,body,state,variants,expires FROM lessons WHERE capability=?", (key,)):
        if state != "active":
            continue
        if expired(stamp):
            stale = True
            continue
        if family and name != family:
            continue
        lesson = json.loads(body)
        if not artifacts_verified(lesson, project):
            drifted = True
            continue
        candidates.append((ref, author, name, lesson, json.loads(variants)))
    if not candidates:
        if drifted:
            return {"retrieved": False, "reason": "artifact_changed"}
        return {"retrieved": False, "reason": "expired_lesson" if stale else "no_active_lesson"}
    scoped = [item for item in candidates if context in item[3]["Scope"].split(",")]
    if not scoped:
        return {"retrieved": False, "reason": "wrong_context"}
    ref, author, name, lesson, variants = scoped[-1]
    compact = {"Ref": ref, "Capability": key, "Family": name, "Problem": lesson["Problem"],
               "Method": lesson["Method"], "Boundary": lesson["Boundary"], "Evidence": lesson["Evidence"],
               "Scope": lesson["Scope"]}
    if lesson["Positive"] or lesson["Negative"]:
        compact["References"] = {"Positive": lesson["Positive"], "Negative": lesson["Negative"]}
    if lesson.get("Artifacts"):
        compact["Artifacts"] = lesson["Artifacts"]
    if lesson.get("Validator"):
        compact["Validator"] = lesson["Validator"]
    if len(json.dumps(compact)) > RETRIEVAL_CAP:
        return {"retrieved": False, "reason": "evidence_too_large"}
    return {"retrieved": True, **compact}


def promote(db, skill, environment, data, project):
    """Promote a pupil with a deterministic check after an instructor review."""
    key = capability_key(skill, environment)
    learner = token(data["Learner"])
    ref = token(data["Ref"])
    evidence = digest(data["Evidence"])
    lesson = db.execute("SELECT capability,state,body,expires FROM lessons WHERE ref=?", (ref,)).fetchone()
    if not lesson:
        raise ValueError("Unknown lesson")
    if lesson[0] != key:
        raise ValueError("Lesson belongs to another capability")
    if lesson[1] != "active":
        raise ValueError("A withdrawn lesson cannot be promoted")
    if expired(lesson[3]):
        raise ValueError("An expired lesson cannot be promoted")
    body = json.loads(lesson[2])
    if not artifacts_verified(body, project):
        raise ValueError("The visual references no longer match the local files")
    spec = body.get("Validator")
    criterion = bounded(data.get("Criterion", "")) or ("declarative validator" if spec else "")
    if not criterion:
        raise ValueError("A promotion needs a criterion")
    taught = [row for row in attempts(db, skill, environment)
              if row["Stage"] == "instructor" and row["Outcome"] == "pass" and row["Lesson"] == ref]
    if not taught:
        raise ValueError("A pupil needs a qualified instructor record first")
    with db:
        db.execute("INSERT OR REPLACE INTO checks(capability,learner,ref,criterion,evidence,validator,outcome,at) "
                   "VALUES (?,?,?,?,?,?,NULL,CURRENT_TIMESTAMP)",
                   (key, learner, ref, criterion, evidence,
                    json.dumps(spec, sort_keys=True) if spec else None))
    return {"Capability": key, "Learner": learner, "Ref": ref, "Criterion": criterion,
            "Validator": bool(spec)}


def validate(db, skill, environment, data):
    """Run the declarative validator bound to a promoted lesson."""
    key = capability_key(skill, environment)
    ref = token(data["Ref"])
    candidate = data.get("Candidate", "")
    if not isinstance(candidate, str):
        raise ValueError("Expected a candidate text")
    if len(candidate) > CANDIDATE_CAP:
        raise ValueError("Candidate exceeds the input limit")
    lesson = db.execute("SELECT capability,state,body FROM lessons WHERE ref=?", (ref,)).fetchone()
    if not lesson:
        raise ValueError("Unknown lesson")
    if lesson[0] != key:
        raise ValueError("Lesson belongs to another capability")
    if lesson[1] != "active":
        raise ValueError("A withdrawn lesson cannot be validated")
    spec = json.loads(lesson[2]).get("Validator")
    if not spec:
        return {"Ref": ref, "accepted": False, "reason": "no_validator"}
    version = token(data["Version"]) if data.get("Version") else None
    release_digest = digest(data["Digest"]) if data.get("Digest") else None
    result = evaluate_validator(spec, candidate)
    learner = token(data["Learner"]) if data.get("Learner") else None
    if learner:
        if not version or not release_digest:
            raise ValueError("A verdict must name the release version and digest")
        check = db.execute("SELECT validator FROM checks WHERE capability=? AND learner=? AND ref=?",
                           (key, learner, ref)).fetchone()
        if not check:
            return {"Ref": ref, "accepted": False, "reason": "not_promoted"}
        bound = json.loads(check[0]) if check[0] else None
        if bound != spec:
            return {"Ref": ref, "accepted": False, "reason": "validator_changed"}
        with db:
            db.execute("UPDATE checks SET outcome=?, candidate=?, version=?, digest=? "
                       "WHERE capability=? AND learner=? AND ref=?",
                       ("pass" if result["accepted"] else "fail",
                        hashlib.sha256(candidate.encode("utf-8")).hexdigest(), version, release_digest,
                        key, learner, ref))
    return {"Ref": ref, **result}


def qualify(db, skill, environment, data, project):
    """Graduate a learner on an unseen variant with a signed active release."""
    key = capability_key(skill, environment)
    learner = token(data["Learner"])
    ref = token(data["Ref"])
    variant = token(data["Variant"])
    version = token(data["Version"])
    release_digest = digest(data["Digest"])
    row = db.execute("SELECT capability,author,state,variants,body,expires FROM lessons WHERE ref=?", (ref,)).fetchone()
    if not row:
        return {"qualified": False, "reason": "unknown_lesson"}
    if row[0] != key:
        return {"qualified": False, "reason": "capability_mismatch"}
    if row[2] != "active":
        return {"qualified": False, "reason": "lesson_withdrawn"}
    if expired(row[5]):
        return {"qualified": False, "reason": "lesson_expired"}
    if not artifacts_verified(json.loads(row[4]), project):
        return {"qualified": False, "reason": "artifact_changed"}
    if row[1] == learner:
        return {"qualified": False, "reason": "same_learner"}
    status = db.execute("SELECT status FROM capabilities WHERE capability=?", (key,)).fetchone()
    if not status or status[0] != "active":
        return {"qualified": False, "reason": "capability_retired"}
    seen = json.loads(row[3])
    if variant in seen:
        return {"qualified": False, "reason": "variant_not_unseen"}
    release = active({"Project": project, "Skill": skill, "Environment": environment,
                      "Model": learner, "Effort": token(data.get("Effort", "high"))})
    if not release:
        return {"qualified": False, "reason": "no_active_release"}
    if release.get("version") != version or release.get("digest") != release_digest:
        return {"qualified": False, "reason": "release_mismatch"}
    replay = [r for r in attempts(db, skill, environment, learner)
              if r["Stage"] == "independent" and r["Outcome"] == "pass"
              and r["Lesson"] == ref and r.get("Variant") == variant]
    if not replay:
        return {"qualified": False, "reason": "no_unseen_replay"}
    if not [r for r in replay
            if r["Version"] == release["version"] and r["Digest"] == release["digest"]]:
        return {"qualified": False, "reason": "replay_release_mismatch"}
    if not db.execute("SELECT 1 FROM checks WHERE capability=? AND learner=? AND ref=?",
                      (key, learner, ref)).fetchone():
        return {"qualified": False, "reason": "no_deterministic_check"}
    spec = json.loads(row[4]).get("Validator")
    if spec:
        bound, outcome, candidate, check_version, check_digest = db.execute(
            "SELECT validator,outcome,candidate,version,digest FROM checks "
            "WHERE capability=? AND learner=? AND ref=?",
            (key, learner, ref)).fetchone()
        if (json.loads(bound) if bound else None) != spec:
            return {"qualified": False, "reason": "validator_changed"}
        if not check_version or not check_digest:
            return {"qualified": False, "reason": "check_not_bound"}
        if check_version != release["version"] or check_digest != release["digest"]:
            return {"qualified": False, "reason": "check_release_mismatch"}
        if outcome != "pass" or not candidate:
            return {"qualified": False, "reason": "check_not_passed"}
    with db:
        db.execute("INSERT OR REPLACE INTO graduates(capability,learner,ref,variant,digest,version,at) "
                   "VALUES (?,?,?,?,?,?,CURRENT_TIMESTAMP)",
                   (key, learner, ref, variant, release_digest, version))
        db.execute("UPDATE lessons SET variants=? WHERE ref=?", (json.dumps(seen + [variant]), ref))
    return {"qualified": True, "Capability": key, "Learner": learner, "Ref": ref,
            "Variant": variant, "Digest": release_digest}


def withdraw(db, data):
    """Withdraw a lesson and revoke the graduations that relied on it."""
    ref = token(data["Ref"])
    if data.get("Reviewer") != MASTER:
        raise ValueError("A withdrawal needs an Astra 6.3 review")
    digest(data["Review"])
    reason = bounded(data.get("Reason", "")) or "unspecified"
    if not db.execute("SELECT 1 FROM lessons WHERE ref=?", (ref,)).fetchone():
        raise ValueError("Unknown lesson")
    with db:
        db.execute("UPDATE lessons SET state='withdrawn', reason=? WHERE ref=?", (reason, ref))
        db.execute("DELETE FROM graduates WHERE ref=?", (ref,))
    return {"Ref": ref, "withdrawn": True, "Reason": reason}


def main():
    project = str(Path.cwd().resolve())
    key = hashlib.sha256(os.path.normcase(project).encode()).hexdigest()
    root = Path.home() / ".lite-skill" / "student-index"
    root.mkdir(parents=True, exist_ok=True)
    if root.resolve() != root.absolute() or any((p / ".git").exists() for p in (root, *root.parents)):
        raise ValueError("Private store required")
    with sqlite3.connect(root / (key + ".sqlite3")) as db:
        print(json.dumps(handle(db, sys.argv[1], json.load(sys.stdin), project)))


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, sqlite3.Error, subprocess.SubprocessError, OSError) as exc:
        sys.exit(f"Hold Student routing: {exc}")

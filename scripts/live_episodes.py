"""Read only Codex lifecycle metadata for new sessions and fill missing Lite Skill events."""

import argparse
import sys
from contextlib import closing
import hashlib
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import time


def digest(text):
    return hashlib.sha256(text.encode()).hexdigest()


def connect(path):
    return closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True, timeout=2))


def local_path(cwd):
    prefix = chr(92) * 2 + "?" + chr(92)
    if os.name == "nt" and cwd.startswith(prefix) and cwd[5:7] == ":" + chr(92):
        return cwd[4:]
    return cwd


def project(cwd):
    cwd = local_path(cwd)
    if not Path(cwd).is_absolute() or cwd.startswith(("//", "\\\\")):
        return None
    path = Path(cwd).resolve(strict=True)
    if not path.is_dir():
        return None
    base = next((d for d in (path, *path.parents) if (d / ".git").exists()), path)
    return digest(str(base).lower() if os.name == "nt" else str(base))


class Observer:
    def __init__(self, host, home, cli, scope, now):
        self.host, self.home, self.cli = host, home, cli
        self.scope = None if scope is None else project(str(scope))
        if scope is not None and not self.scope:
            raise ValueError("invalid project")
        self.start = now
        self.seen = set()
        self.finished = {}
        self.generation = None

    def active(self):
        flag = self.home / "enabled"
        if not flag.exists() or flag.read_bytes() != b"1":
            return False
        return (
            os.getenv("OTEL_SDK_DISABLED", "").lower() != "true"
            and os.getenv("CODEX_ORCHESTRATOR_TELEMETRY", "").lower() != "off"
        )

    def poll(self):
        if not self.active():
            self.seen.clear()
            self.finished.clear()
            self.start = int(time.time() * 1000)
            return 0
        generation = (self.home / "enabled").stat().st_mtime_ns
        if generation != self.generation:
            self.generation = generation
            self.start = max(self.start, generation // 1000000)
        count = 0
        with connect(self.host / "state_5.sqlite") as sessions, connect(
            self.host / "thread_history_1.sqlite"
        ) as turns:
            rows = sessions.execute(
                """select id,cwd,updated_at_ms from threads
                where created_at_ms>=? and archived=0 and attached_thread_parent_id is null
                and source in ('exec','cli','vscode','appServer','app_server')""",
                (self.start,),
            ).fetchall()
            for sid, cwd, updated in rows:
                if (
                    sid in self.finished
                    and self.finished[sid][0] == updated
                    and time.monotonic() - self.finished[sid][1] < 60
                ):
                    continue
                if not cwd or not sid:
                    continue
                try:
                    cwd = local_path(cwd)
                    key = project(cwd)
                except (OSError, ValueError):
                    continue
                if key is None or self.scope and key != self.scope:
                    continue
                complete = True
                latest = False
                for turn, status, duration in turns.execute(
                    "select turn_id,status,duration_ms from thread_turns where thread_id=?",
                    (sid,),
                ):
                    if not turn:
                        continue
                    latest = True
                    if status not in ("completed", "interrupted", "failed"):
                        complete = False
                    actions = [("SessionStart", ""), ("UserPromptSubmit", turn)]
                    if status in ("completed", "failed", "interrupted"):
                        actions.append(
                            ("Stop" if status == "completed" else "Interrupt", turn)
                        )
                    for kind, tid in actions:
                        tag = (key, sid, tid, kind)
                        if tag in self.seen:
                            continue
                        if not self.active():
                            return count
                        db = self.home / key / "private.sqlite"
                        session = digest(key + ":" + sid)
                        ep = digest(session + ":" + tid)

                        def exists():
                            if db.is_symlink() or db.parent.is_symlink():
                                raise RuntimeError("unsafe ledger")
                            if not db.is_file():
                                return False
                            with connect(db) as c:
                                return (
                                    c.execute(
                                        "select 1 from events where sid=? and episode=? and kind=?",
                                        (session, ep, kind),
                                    ).fetchone()
                                    is not None
                                )

                        if not exists():
                            data = dict(
                                hook_event_name=kind,
                                source="startup",
                                cwd=cwd,
                                session_id=sid,
                                turn_id=tid,
                                origin="codex-metadata",
                                status=status,
                                duration_ms=duration,
                            )
                            subprocess.run(
                                [self.cli, "collect", "observe"],
                                input=json.dumps(data).encode(),
                                stdout=subprocess.DEVNULL,
                                stderr=subprocess.DEVNULL,
                                timeout=10,
                                check=True,
                            )
                            if not exists():
                                raise RuntimeError("missing observation")
                            count += 1
                        self.seen.add(tag)
                if latest and complete:
                    self.finished[sid] = (updated, time.monotonic())
        return count


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--cli", type=Path, required=True)
    group = parser.add_mutually_exclusive_group(required=True)
    group.add_argument("--project", type=Path)
    group.add_argument("--all-projects", action="store_true")
    args = parser.parse_args()
    if not args.cli.is_absolute() or not args.cli.is_file():
        parser.error("absolute installed CLI required")
    home = (
        Path(
            os.environ.get(
                "LITE_SKILL_HOME", Path(os.environ["APPDATA"]) / "lite-skill"
            )
        )
        / "episodes-v1"
    )
    host = Path(os.environ.get("CODEX_HOME", Path.home() / ".codex"))
    obs = Observer(host, home, args.cli, args.project, int(time.time() * 1000))
    first = True
    while True:
        try:
            n = obs.poll()
            if (first or n) and sys.stdout is not None and sys.stdout.isatty():
                print(json.dumps({"ready": True, "added": n}), flush=True)
            first = False
        except (
            sqlite3.Error,
            OSError,
            subprocess.SubprocessError,
            RuntimeError,
        ) as err:
            if sys.stderr is not None:
                print(type(err).__name__, file=sys.stderr, flush=True)
        time.sleep(2)


if __name__ == "__main__":
    main()

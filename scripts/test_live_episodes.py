import json
from contextlib import closing
from pathlib import Path
import os
import sqlite3
import tempfile
import unittest
from unittest.mock import patch

from live_episodes import Observer, digest, project


class LiveTests(unittest.TestCase):
    def test_forward_only_scope_dedup_and_disable(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            a, b = root / "a", root / "b"
            a.mkdir()
            b.mkdir()
            with closing(sqlite3.connect(root / "state_5.sqlite")) as c, c:
                c.execute(
                    "create table threads(id,cwd,created_at_ms,updated_at_ms,archived,attached_thread_parent_id,source)"
                )
                for sid, path, start in [
                    ("old", a, 20),
                    ("new", a, 100),
                    ("other", b, 101),
                ]:
                    c.execute(
                        "insert into threads values(?,?,?,?,0,null,'exec')",
                        (sid, str(path), start, start),
                    )
            with closing(sqlite3.connect(root / "thread_history_1.sqlite")) as c, c:
                c.execute(
                    "create table thread_turns(thread_id,turn_id,status,duration_ms)"
                )
                for sid in ["old", "new", "other"]:
                    c.execute(
                        "insert into thread_turns values(?, 't','completed',52)", (sid,)
                    )
            flag = root / "enabled"
            flag.write_bytes(b"1")
            os.utime(flag, (0, 0))
            got = []

            def fake(cmd, input, **kwargs):
                body = json.loads(input)
                got.append(body)
                key = project(body["cwd"])
                session = digest(key + ":" + body["session_id"])
                with closing(sqlite3.connect(root / key / "private.sqlite")) as c, c:
                    c.execute(
                        "insert into events values(?,?,?)",
                        (
                            session,
                            digest(session + ":" + body["turn_id"]),
                            body["hook_event_name"],
                        ),
                    )

            folder = root / project(str(a))
            folder.mkdir()
            with closing(sqlite3.connect(folder / "private.sqlite")) as c, c:
                c.execute("create table events(sid,episode,kind)")
            obs = Observer(root, root, Path("cli"), a, 50)
            with patch.dict(
                os.environ,
                {"OTEL_SDK_DISABLED": "false", "CODEX_ORCHESTRATOR_TELEMETRY": "on"},
            ), patch("live_episodes.subprocess.run", side_effect=fake):
                self.assertEqual(obs.poll(), 3)
                self.assertEqual(obs.poll(), 0)
                self.assertEqual(
                    [x["hook_event_name"] for x in got],
                    ["SessionStart", "UserPromptSubmit", "Stop"],
                )
                self.assertEqual({x["session_id"] for x in got}, {"new"})
                flag.write_bytes(b"0")
                self.assertEqual(obs.poll(), 0)
                self.assertFalse((root / project(str(b))).exists())


if __name__ == "__main__":
    unittest.main()

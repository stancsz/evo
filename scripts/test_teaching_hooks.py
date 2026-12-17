import json
from pathlib import Path
import tempfile
import unittest
from teaching_hooks import install


class HookTest(unittest.TestCase):
    def test_preview_apply_and_repeat(self):
        with tempfile.TemporaryDirectory() as root:
            home = Path(root)
            exe = home / "fake.exe"
            exe.touch()
            dest = home / ".claude" / "settings.json"
            dest.parent.mkdir()
            before = b'{"env":{"NO_PROXY":"a","no_proxy":"b"},"hooks":{"Stop":[{"hooks":[]}]}}'
            dest.write_bytes(before)
            backup = home / "backup"
            self.assertEqual(install(home, exe, backup), 1)
            self.assertFalse(backup.exists())
            self.assertEqual(dest.read_bytes(), before)
            self.assertEqual(install(home, exe, backup, True), 1)
            self.assertEqual(install(home, exe, backup, True), 0)
            saved = json.loads(dest.read_bytes())
            self.assertEqual(saved["env"], json.loads(before)["env"])
            self.assertEqual(len(saved["hooks"]["Stop"]), 2)
            self.assertEqual((backup / dest.name).read_bytes(), before)


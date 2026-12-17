import json
import tempfile
import unittest
from pathlib import Path
from episode_hooks import install, EVENTS


class Hooks(unittest.TestCase):
    def test_preview_apply_repeat(self):
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            exe = home / "demo.exe"
            exe.touch()
            old = b'{"hooks":{"Stop":[{"hooks":[{"command":"keep"}]}]}}'
            dest = home / "hooks.json"
            dest.write_bytes(old)
            backup = home / "backup"
            self.assertTrue(install(home, exe, backup)["changed"])
            self.assertEqual(dest.read_bytes(), old)
            install(home, exe, backup, True)
            self.assertEqual((backup / "hooks.json").read_bytes(), old)
            hooks = json.loads(dest.read_bytes())["hooks"]
            self.assertEqual(set(hooks), set(EVENTS))
            self.assertEqual(hooks["Stop"][0]["hooks"][0]["command"], "keep")
            self.assertFalse(install(home, exe, backup, True)["changed"])
            other = home / "other.exe"
            other.touch()
            with self.assertRaises(ValueError):
                install(home, other, backup, True)


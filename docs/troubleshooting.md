# Troubleshooting

Only the lead initiates repairs. Keep results local. Never use a student to repair its own evaluation.

- CLI unavailable or wrong version. Run `powershell -NoProfile -File scripts/diagnose-lite-skill.ps1` from a trusted checkout. Compare PATH and hashes against the reviewed build and backups. Restore matching binaries and both skill packages together after preserving local edits.
- Manifest or observer warning. Compare both packages with the reviewed source. Preview teaching_hooks.py before any change. Preserve other hooks and resolve duplicates individually. Recheck doctor and run each host package with --evidence education and --evidence recovery.
- Missing database on first use. No repair needed for a fresh profile. For unexpected loss check the user home and backups before writing. For busy, WAL or corrupt stores stop writers, preserve the database and sidecars together, inspect an isolated copy and have the lead restore only a verified consistent backup. Never delete journals or invent receipts.
- Broken binding, key, index, curriculum or qualification. Quarantine affected work. Compare source receipts and lesson digest. Start a fresh isolated revision if provenance cannot be verified. Never promote from mock data.
- Repeated coaching or unknown dispatch. Pause, reconcile the original session and use [lead recovery](recovery.md). Missing or stale authorization leaves work held. Use targeted review or a new isolated drill for a skill gap.
- After repairs rerun doctor and the offline suite. Verify affected real sessions separately before dispatch.

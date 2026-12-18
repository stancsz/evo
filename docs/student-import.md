# Student subskill import

The Student subskill in `skills/student` is an import of the reviewed agents-md
Student files. The import is byte-exact, pinned to one source commit and
reproducible from the patch trail in `docs/provenance/student-fc46ede.patch`.

## Source

| Field | Value |
| --- | --- |
| Repository | `stancsz/agents-md` |
| Commit | `fc46edef71779a14fa6f79534de66f12cc5cc417` (merge `Student integration #44`) |
| Path | `managed/codex/skills/student` |
| Patch trail | `docs/provenance/student-fc46ede.patch` |

## Pinned files

| File | Bytes | SHA-256 |
| --- | --- | --- |
| `SKILL.md` | 1880 | `c6a86583cd5a632cb1f6e8b01a14ec9527a1bc238ed1dd835247e0915cc65151` |
| `knowledge/index.md` | 11812 | `796a67aa207c63ef64646885a9a8d6be9f01084404c02f610da7ddf1d8bad84b` |
| `lite-skill.yaml` | 1626 | `22c16b4e7f3be2d181b7416b396f55c2831b2005bd564a8a7797a69c43a27d78` |
| `memory.py` | 4061 | `bf0d2deaa8b91a1953d999101e436de6935af9d2e24a90b1c3858a52165f02e2` |
| `transfer.py` | 36647 | `f1deb267bb8d83b0658ff0a83d075bcf7d04b012be1a04e14838ca038a676aa4` |

The same digests are declared by `skills/student/lite-skill.yaml`, so the
manifest check of the subskill fails on any changed file.

## Verify the import

```
python -c "import hashlib,pathlib;[print(p, hashlib.sha256(p.read_bytes()).hexdigest()) for p in sorted(pathlib.Path('skills/student').rglob('*')) if p.is_file() and p.name!='lite-skill.yaml'])"
git -C ../agents-md show fc46ede:managed/codex/skills/student/SKILL.md
```

## Install on a host

`lite-skill install skills/lite-skill --out HOST/lite-skill` installs only the
parent entry, so a fresh parent-only install carries one `SKILL.md` and no
second skill discovery. The parent reaches the subskill with the relative
paths `../student/SKILL.md` and `../student/knowledge/index.md`.

The Student helper files are Python, so `lite-skill install` refuses them.
Use the staged compatibility installer instead. It is a dry run without
`--apply`, verifies the pinned digests, keeps a backup and rolls back:

```
python scripts/install_student_subskill.py --staged STAGE --home HOME
python scripts/install_student_subskill.py --staged STAGE --home HOME --apply
python scripts/install_student_subskill.py --staged STAGE --home HOME --rollback STAGE/backups
```

The installer never touches a file it did not stage, so an unmanaged file in
the destination and the private qualification history in
`HOME/.lite-skill/student-index` survive an install and a rollback.

## Checks

```
go test ./...
python -m unittest discover -s skills/student/tests -p "test_student_*.py"
python scripts/test_student_bridge.py
```

No private note, transcript or qualification record is part of this import.

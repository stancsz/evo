# Versioned experience materialization

The Go host calls `learning.RegisterBuiltins()` before `learning.Main(args)`; the included CLI wrapper does this automatically. The package records a lesson use only when a trusted check reports success and names every lesson's exact evidence ID. Each record is attached transactionally to a distinct verified run, exact skill/version/trigger/check, lesson row, and current SHA-256 content hash. Materialization requires two such uses, an active source `SKILL.md` whose front matter matches the explicit scope, and a new `--next-version`.

The only materializable rule is `normalize_crlf_before_match`. The fixture check executes deterministic positive and negative matching tests after CRLF-to-LF normalization; unknown rules fail closed. The output contains a minimal inactive `SKILL.md`, `provenance.json`, and two regression fixtures. It never copies source or lesson Markdown, rule code, or arbitrary instructions. The `run --skill-dir` path is stateless: it loads the staged declarative rule with an empty learning state and runs both fixtures. No shell command is executed by the skill.

## Reproducible PowerShell demo

Run this from the repository root. It creates its source, state, lesson, and output under a fresh child directory; the materializer refuses to write outside the current working directory or overwrite an existing output.

```powershell
$demo = Join-Path (Get-Location) ('.materialize-demo-' + [guid]::NewGuid().ToString('N'))
$source = Join-Path $demo 'source'
$out = Join-Path $demo 'materialized-v2'
$candidate = Join-Path $demo 'lesson.md'
$env:LITE_SKILL_HOME = Join-Path $demo 'state'
New-Item -ItemType Directory -Path $source -Force | Out-Null

$sourceMarkdown = @'
---
skill_id: skill-materialize
version: v1
trigger: recover-text
status: active
---
Source instructions are checked for identity but are not copied.
'@
[System.IO.File]::WriteAllText((Join-Path $source 'SKILL.md'), $sourceMarkdown, [System.Text.UTF8Encoding]::new($false))

$lessonMarkdown = @'
---
type: Recovery
sb_id: evidence-crlf
title: CRLF matching recovery
tags:
  - skill-materialize
rule: normalize_crlf_before_match
---
PRIVATE_LESSON_SENTINEL: normalize CRLF before matching expected text.
'@
[System.IO.File]::WriteAllText($candidate, $lessonMarkdown, [System.Text.UTF8Encoding]::new($false))

# Seed the verified lesson, then use it successfully in two distinct runs.
go run ./cmd/lite-skill run --skill skill-materialize --version v1 --trigger recover-text --check fixture --candidate $candidate
go run ./cmd/lite-skill run --skill skill-materialize --version v1 --trigger recover-text --check fixture
go run ./cmd/lite-skill run --skill skill-materialize --version v1 --trigger recover-text --check fixture

# Materialize a new, inactive version from that exact lesson and active source.
go run ./cmd/lite-skill materialize --skill skill-materialize --version v1 --trigger recover-text --check fixture --lesson evidence-crlf --source $source --out $out --next-version v2

# Exercise the staged candidate with no learning memory; both positive and negative fixtures must pass.
go run ./cmd/lite-skill run --skill-dir $out
$artifactText = @((Get-Content -Raw (Join-Path $out 'SKILL.md')), (Get-Content -Raw (Join-Path $out 'provenance.json')), (Get-Content -Raw (Join-Path $out 'fixtures.json'))) -join "`n"
if ($artifactText.Contains('PRIVATE_LESSON_SENTINEL') -or $artifactText.Contains('PRIVATE_SOURCE_SENTINEL')) { throw 'Private Markdown leaked into the materialized output.' }
```

`--source` must point to an active skill with `skill_id`, `version`, `trigger`, and `status: active` front matter. `--skill`, `--version`, `--trigger`, `--check`, `--lesson`, `--source`, `--out`, and `--next-version` are all required. The check must be the built-in `fixture` check; the lesson is selected by evidence ID within the exact scope. Changing the lesson content invalidates its earlier use records. Generated output remains inactive and requires separate human review and activation.

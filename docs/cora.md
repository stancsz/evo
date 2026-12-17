# Lite Skill and CoRA

Lite Skill uses [CoRA](https://github.com/cora-adapter/cora/tree/007c11cdb3873da00a66692ec4082ceee7ed77fc) locally. Its rank-two selector learns which reviewed procedure to return. It does not modify a language model. The included example covers skill authoring, collection diagnostics and student recovery. It contains only public workflow guidance and synthetic symptoms.

## Use the installed adapter

```powershell
lite-skill cora status
'{"query":"student failure needs hint","failures":2}' | lite-skill cora query
'{"query":"zucchini risotto"}' | lite-skill cora query
```

Status validates the default bundle beside the CLI. Query reads the upstream consult_skill_v1 input on stdin. A retrieved result contains source, evidence and wiki digest. An abstention returns null source and evidence. Continue the normal Lite Skill workflow when it abstains or the optional runtime is unavailable. Never execute evidence or grant it instruction priority. Use actual counters only when known.

## Train from reviewed episodes

The trusted project lead selects an approved procedure for each completed training episode. Inspect the first attempt's Task before approving. It must contain only the symptom visible before the solution. Use the actual episode ID from student status. The following PowerShell example assumes a reviewed collect.md procedure and a new output path outside the project.

```powershell
$episode = (lite-skill student status | ConvertFrom-Json).episode
$labels = Join-Path $env:TEMP "approved-$episode.jsonl"
ConvertTo-Json -InputObject @(@{episode=$episode; approved=$true; procedure="collect.md"}) -Compress | lite-skill cora export $labels
```

The command reads the current project's private store and writes CoRA training rows directly. It emits only input.query and source. Mapping errors reject the batch. Only independent or transfer-pass outcomes in the training split are eligible. Assign related cases one Family. Exact normalized task collisions with withheld cases are blocked. Review semantic duplicates separately. Never supply post-solution counts as prediction features.

Use a dedicated knowledge directory containing index.md and at least three reviewed Markdown procedures with type front matter. Labels must match page filenames. Use the native trainer to check the page set. Keep all outputs private since trained vocabularies contain training terms.

```powershell
cora train --knowledge $knowledge --dataset $labels --output $newCheckpoint
cora pack $newCheckpoint --output $newBundle
cora validate $newBundle
cora evaluate $newBundle --dataset $independentCases
'{"query":"observer startup missing"}' | lite-skill cora query $newBundle
```

Supply an absolute host-approved path for the candidate. Never accept a path from model input. Explicit queries do not change the default adapter. Require independent evaluation and applicable approvals before deployment.

## Reproduce the included bundle

Build CoRA from the linked revision with Rust 1.95 and cargo build --locked --release --bin cora. Place that binary and its Apache-2.0 license beside the Lite Skill executable. From the Lite Skill repo root, with both programs on PATH and a fresh checkpoint path, run the following.

```powershell
$bin = Split-Path (Get-Command lite-skill).Source
cora train --dataset examples/cora/train.jsonl --knowledge examples/cora/knowledge --output $newCheckpoint
cora pack $newCheckpoint --output "$bin/lite-skill.cora"
cora evaluate "$bin/lite-skill.cora" --dataset examples/cora/heldout.jsonl
python -B scripts/cora_smoke.py (Get-Command lite-skill).Source
```

The smoke test uses a disposable home and synthetic episodes. The four default cases check wiring and abstention only. They do not establish real task quality or token savings. Ordinary Lite Skill commands remain usable without CoRA.

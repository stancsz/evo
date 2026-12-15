# Build a Lite Skill

A skill author chooses the decisions, examples and acceptance checks. The runtime retrieves specific evidence and performs deterministic checks. An executor can use the resulting skill without the author's entire conversation.

## 1. Give the caller one small entry point

Run `lite-skill init clean-project`. Edit `SKILL.md` with a name, a precise trigger, the minimum invocation and the rules that must always apply. Keep long troubleshooting material in `knowledge/`. Link only relevant documents. To stage a smaller entry point, label a single `## Always-on rules` section and one or more independent `## Optional: Topic` sections. Do not place mandatory conditions there.

Keep the list of optional topics outside the entry. The [on-demand retrieval guide](retrieval.md) shows how to expose a named instruction, include a verified lesson and measure the entire exchange.

## 2. Describe the evidence

Use [hello-lite](../examples/hello-lite/lite-skill.yaml) for the v1 manifest. Declare each relative file under `files`. Each of `preflight` and `completion` needs nonempty `required_files` and their SHA-256 digests. Use named `evidence` entries for inclusive 1-based line ranges. After reviewing a change, `lite-skill lock PATH --reviewed` refreshes the listed hashes. Never re-lock to silence an unexplained failure. Hashes detect drift relative to a trusted manifest. They do not authenticate the publisher.

```sh
lite-skill check clean-project --action inspect
lite-skill check clean-project --action preflight
lite-skill run clean-project
lite-skill run clean-project --query relevant
lite-skill install clean-project --out installed-copy
```

`run PATH` performs the two file checks around the optional evidence read. An explicit `--query` returns up to three matches from named ranges and declared knowledge files. Add the full trusted scope to include a verified lesson. External work still needs its own result checks. `install` copies declared Markdown and JSON plus the manifest into a new directory. Use a fresh destination and verify it before changing host discovery. The installer never replaces a previous version.

## 3. Profile, compile and benchmark

```sh
lite-skill audit examples/learning
lite-skill profile examples/learning
lite-skill compile examples/learning --out exact
lite-skill benchmark --baseline examples/learning --candidate exact
lite-skill optimize examples/learning --out shorter
lite-skill benchmark --baseline examples/learning --candidate shorter
```

Audit follows the local Markdown link graph for an explicit analysis. Unindexed content stays unknown. Profile separates the entry point from deferred material. Compile stages the linked Markdown for plain skills. For a runnable package it stages the manifest and declared files, checks the gates and builds a local retrieval index. Optimize changes layout and therefore usually fails exact byte fidelity. Review changed paths, ensure mandatory content survives, and replay the task. A successful comparison invocation alone says nothing about parity. Use the manifest installer when packaging a runnable checklist.

## 4. Teach a verified transformation

Use a disposable state directory for this walkthrough. In PowerShell set `$env:LITE_SKILL_HOME = Join-Path $env:TEMP ([guid]::NewGuid().ToString())`. On Unix use `export LITE_SKILL_HOME="$(mktemp -d)"`. Start from a checkout with the binary on PATH.

```sh
lite-skill run --skill clean-cells --version v1 --trigger pasted-tabs --check cases --cases examples/learning/checks.json --candidate examples/learning/lesson.md
lite-skill run --skill clean-cells --version v1 --trigger pasted-tabs --check cases --cases examples/learning/checks.json
lite-skill run --skill clean-cells --version v1 --trigger pasted-tabs --check cases --cases examples/learning/checks.json
lite-skill wiki list --skill clean-cells --version v1 --trigger pasted-tabs
lite-skill materialize --skill clean-cells --version v1 --trigger pasted-tabs --check cases --cases examples/learning/checks.json --lesson copied-whitespace --source examples/learning --next-version v2 --out staged-v2
lite-skill run --skill-dir staged-v2 --cases examples/learning/held-out.json
lite-skill telemetry report
```

The seed verifies the [OKF recovery](../examples/learning/lesson.md). Two distinct later checks must name the same scoped lesson and content hash. Changing the case file binds a different verifier. The inactive draft contains provenance and built-in public regression inputs. Inspect its diff and all required policy text before adoption. It is a rule candidate, not a complete copy of every source asset.

`run --skill-dir staged-v2 --stdin` applies the staged transformation to up to 1 MiB of UTF-8 input after the regressions pass. It needs no model, previous state or access to the original wiki.

### Authoring contract

The registered transformations are `normalize_crlf_before_match`, `collapse_whitespace`, `trim_space` and `case_fold_lower`. Use a separate trigger for each behavior. Supply 2â€“100 [JSON cases](../examples/learning/checks.json) with unique names, exact output, a nonempty substring and the expected match boolean. Include a positive, a negative and a changed result. Reserve [different inputs](../examples/learning/held-out.json) for independent testing. The runtime never interprets free-form notes as executable recovery code.

For other domains, author an explicit Go verifier using `internal/learning.RegisterCheck` in a reviewed build. Deployment of additional transformations requires registering their pure operation and positive and negative regression fixtures. No plugin code is downloaded at runtime.

## 5. Test your distribution

Run `go test -count=1 ./...` and `go vet ./...`. The [author journey](../cmd/lite-skill/integration_test.go) launches fresh processes, rejects stale hashes and premature materialization, checks unrelated triggers and replays the draft with an empty state directory. Add a failure case whenever a new rule changes the actions permitted to an executor.

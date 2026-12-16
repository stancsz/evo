# Lite Skill - AI Agent Skill Runtime

**Big skills. Tiny context.** [中文](README.zh-CN.md) · [Author guide](docs/author.md) · [Host integration](docs/host.md) · [Telemetry](docs/telemetry.md)

Teach a skill once, check what it learned, and stage the useful parts for the next executor. Lite Skill is a Go CLI that combines Markdown discovery, scoped Wiki memory, executable checks and local OpenTelemetry. The runtime requires no model, Python interpreter, or background server.

## Measured on installed host skills

A local replay over ten captured host sessions - five installed skills on two hosts (Codex and Claude) - reproduced a previously recorded aggregate exactly. The sanitized subset is published in [`docs/evidence/host-replay.json`](docs/evidence/host-replay.json).

| Host | Metric | Before | After | Saved |
| --- | --- | ---: | ---: | ---: |
| Codex | Entry prompt, 5 components | 16,150 | 1,478 | 90.85% |
| Codex | Full replay, entry + commands + replies | 27,062 | 11,034 | 59.23% |
| Claude | Entry prompt, 5 components | 16,434 | 1,478 | 91.01% |
| Claude | Full replay, entry + commands + replies | 25,401 | 9,089 | 64.22% |

All ten pairs are lower after the change, and every per-component entry prompt stays under 400 tokens.

| Component | Codex entry, before -> after | Claude entry, before -> after |
| --- | ---: | ---: |
| A | 7,648 -> 371 | 7,648 -> 371 |
| B | 4,469 -> 296 | 4,469 -> 296 |
| C | 2,156 -> 213 | 2,440 -> 213 |
| D | 1,004 -> 394 | 1,004 -> 394 |
| E | 873 -> 204 | 873 -> 204 |
| **Total** | **16,150 -> 1,478** | **16,434 -> 1,478** |

The replay rebuilds host-visible context locally from captured transcripts. Installed skill paths are normalized before any text is counted, hook and import text is modeled, and command replies come from the local runtime. Counting uses the `o200k_base` tokenizer. No live paid model workload ran, so these are modeled context-token reductions and not a billing claim.

Aggregate the published rows from a repo root:

```sh
jq -r '.rows | group_by(.host)[] | "\(.[0].host): entry \(map(.entry_before)|add) -> \(map(.entry_after)|add), replay \(map(.replay_before)|add) -> \(map(.replay_after)|add)"' docs/evidence/host-replay.json
```

That command reproduces the table above from the committed subset. The captured host sessions stay private and are not published.

## Token savings

With **100 unrelated sections**, Lite Skill loaded **104 tokens** at startup and used **506 tokens** for the full lookup, the same as with just one extra section.

| Tokens | Before | After | Saved |
| --- | ---: | ---: | ---: |
| Entry · 1 extra section | 130 | 104 | 20% |
| Entry · 100 extra sections | 1,813 | 104 | **94.3%** |
| Full lookup · 1 extra section | 698 | 506 | 27.5% |
| Full lookup · 100 extra sections | 2,382 | 506 | **78.8%** |
| Reply without retrieval | 26 | 26 | 0% |

One synthetic `clean-cells` run compared [`385c939`](https://github.com/stancsz/lite-skill/commit/385c93944b73d92f87749df37e4b17bdddab8764) with [`712ba32`](https://github.com/stancsz/lite-skill/commit/712ba323cddea46bdd04651e48e08f93599130ef) using the same verified lesson and `o200k_base`. Full lookup counts the entry, commands and replies through recall and expansion. Generated lesson IDs can shift the old totals slightly. These counts exclude host prompts and model reasoning. [Replay the benchmark](docs/retrieval.md#measure-the-exchange).

## Retrieve only what the task needs

Already know the procedure? Use `lite-skill run skills/lite-skill --evidence learn`. Otherwise try `lite-skill ask skills/lite-skill learn`. It finds the named instructions even without a knowledge directory. Expand just one result with `lite-skill show skills/lite-skill learn`.

[On-demand retrieval](docs/retrieval.md) covers the thin entry, scoped lesson recall, the local index and a replay that counts tokens through expansion.

## Start in a checkout

Use Go 1.25 or newer. Run `go install ./cmd/lite-skill` and put the Go bin directory on PATH. Alternatively build a single binary with `go build -o lite-skill ./cmd/lite-skill` and invoke it by path.

```sh
lite-skill run examples/hello-lite --evidence workflow
lite-skill audit examples/learning
lite-skill optimize examples/learning --out shorter
lite-skill benchmark --baseline examples/learning --candidate shorter
lite-skill telemetry report
```

The first command checks the declared files and returns one named passage. The next three inspect and stage a shorter entry. A changed layout is expected to fail exact byte fidelity. Review the differences and run the relevant behavior tests before adopting it.

| Tool | Question | Command |
|---|---|---|
| Context Profiler | What gets loaded at entry? What is deferred or repeated? | `profile PATH`, `audit PATH` |
| Skill Compiler | Can an explicitly optional section move out of the initial prompt? | `optimize PATH --out NEW` |
| Skill Benchmark | Which bytes and paths changed? | `benchmark --baseline A --candidate B` |
| Lite Memory | Which verified recovery applies to this skill, version and trigger? | `wiki list`, `memory recall` |
| Materializer | Can a candidate handle fresh inputs without the original wiki? | `materialize`, `run --skill-dir NEW --cases FILE` |
| Telemetry | How often did checks pass with and without recall? | `telemetry report` |

## Try the learning loop

In [clean-cells](examples/learning/SKILL.md), copied table cells may contain tabs, repeated spaces or line breaks. A strong author provides [one rule](examples/learning/lesson.md) and [tests](examples/learning/checks.json). After two verified reuses, the runtime stages an inactive candidate with source and lesson hashes, run IDs and regression cases. The new executor can apply the rule directly to stdin, including when the original memory store is unavailable.

Follow the [copyable walkthrough](docs/author.md#4-teach-a-verified-transformation), or run `go test ./cmd/lite-skill -run TestAuthorJourney -count=1`. The automated walkthrough includes a rejected premature promotion, an unrelated trigger, a changed document and two [held-out cases](examples/learning/held-out.json).

## Connect a host

Install [the small agent entry](skills/lite-skill/SKILL.md) into a **new** host skill directory with `lite-skill install skills/lite-skill --out DESTINATION`. For a scoped read-only MCP server, use `lite-skill mcp --root examples/hello-lite`. Use [local search](docs/search.md) for skill, project and general wikis. Personal notes and public web requests have separate options.

## What is measured

The CLI reports bytes and approximate token counts for indexed documents. It cannot see every message injected by an external host. The benchmark compares artifacts. The integration tests exercise real behavior. Neither establishes model savings or stronger performance on an unseen workload. External dispatch and live host policy remain under the host's control.

Local state defaults to the OS configuration directory under `lite-skill`. Set `LITE_SKILL_HOME` to a private directory per trust boundary. Reports and memory are local by default. See [storage, export and privacy](docs/telemetry.md).

## Development

```sh
go test -count=1 ./...
go vet ./...
go build ./cmd/lite-skill
```

For optional legacy compatibility tests only, run `python -B scripts/check_sbfs.py PATH_TO_BINARY PATH_TO_SECOND_BRAIN_CHECKOUT`. See the [migration record](docs/migration.md) for the distinction between the runtime and live product migration.

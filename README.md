# Lite Skill - AI Agent Skill Runtime

**Big skills. Tiny context.** [中文](README.zh-CN.md) · [Author guide](docs/author.md) · [Host integration](docs/host.md) · [Telemetry](docs/telemetry.md)

Teach a skill once, check what it learned, and stage the useful parts for the next executor. Lite Skill is a Go CLI that combines Markdown discovery, scoped Wiki memory, executable checks and local OpenTelemetry. The runtime requires no model, Python interpreter, or background server.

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

# Lite Skill - AI Agent Skill Runtime

Lite Skill is a local Go CLI for creating, validating, searching, inspecting and safely staging agent skills. It indexes only explicitly supplied roots, treats Markdown as data, and never executes skill content.

## Quickstart

Requires Go 1.23+. From this checkout:

```sh
go run ./cmd/lite-skill help
go run ./cmd/lite-skill init ./my-skill
go run ./cmd/lite-skill validate ./my-skill
go run ./cmd/lite-skill inspect ./my-skill
go run ./cmd/lite-skill doctor ./my-skill
go run ./cmd/lite-skill list .
```

`init` creates `SKILL.md`, `lite-skill.yaml` and `knowledge/index.md`. It refuses existing paths. For an exact-copy staging check:

```sh
go run ./cmd/lite-skill audit ./my-skill
go run ./cmd/lite-skill compile ./my-skill --out ./my-skill-copy
go run ./cmd/lite-skill benchmark --baseline ./my-skill --candidate ./my-skill-copy
```

`benchmark` should report fidelity for an untouched copy. `profile` reports a byte-based token heuristic only; it is not a model tokenizer or a savings claim.

## Capabilities

- Skill lifecycle: `init`, `validate`, `inspect`, `doctor` and `list` operate on explicit local paths. `optimize PATH --out NEW` is opt-in and only extracts sections explicitly titled `## Optional: ...`; it preserves the YAML frontmatter and checks the `## Always-on rules` section before publishing a new candidate.
- Indexing: `audit`, `profile`, `compile` and `benchmark` follow the reachable inline relative Markdown links in a skill's `SKILL.md` and optional `knowledge/index.md`.
- Search: `search --root PATH --scope skill|project|wiki --query TERMS` searches only the given root. Public web search is separate and opt-in with `--web --public-query`; see [search behavior and limits](docs/search.md).
- Learning: `run`, `memory`, `wiki`, `telemetry` and `cost` call the local SQLite-backed learning package. State defaults to the OS config directory; `LITE_SKILL_HOME` can select a private test directory. Telemetry export is local OTLP JSONL, not network reporting.

## Safety and current limits

- Filesystem commands require explicit paths and do not scan sibling or default personal directories. Indexed links escaping the root, absolute file links, symlinks and unsafe output overlap are rejected.
- Web search rejects private-looking queries before provider access. The Brave API uses a fixed HTTPS endpoint and does not follow redirects. The chromedp/CDP adapter is disabled pending an isolation proof; it does not fall back to another provider.
- `optimize` refuses to cut content unless the source has one explicit always-on section and explicitly marked optional sections. It writes a new destination and never edits the source.
- Built-in fixture verification can [stage a versioned skill from a verified lesson](docs/materialize.md). Use [the host adapter](docs/host.md) to check manifests and limit evidence.
- No token savings, quality uplift or cost reduction is claimed. Learning `cost` reports observed local runtime and counts only.

## Development

```sh
go test ./...
go vet ./...
go build ./cmd/lite-skill
```

The sanitized workstation skill metadata baseline is in [docs/baseline.md](docs/baseline.md). Local search's opt-in boundaries and provider status are described in [docs/search.md](docs/search.md).

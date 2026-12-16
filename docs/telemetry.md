# Memory and observability

Use a private `LITE_SKILL_HOME` per project or trust boundary. If unset, Lite Skill uses `os.UserConfigDir()/lite-skill`. Do not commit state. Local SQLite stores verification records and Markdown lessons. Commands are scoped by skill ID, version and trigger within that home. Reusing a home and tuple intentionally shares memory.

## Retrieval signals

The on-demand path records the operation, status, elapsed time, response bytes, estimated response tokens (UTF-8 bytes divided by four, rounded up), result count and experience count. In `telemetry report`, divide WithHits by Queries for the observed nonempty fraction per operation. Show counts expansions separately. These counters do not certify successful reuse. No query text, document content, paths or IDs are added. The local index under `LITE_SKILL_HOME/indexes` contains terms and paths. Protect it like the source. It can be rebuilt independently of the learning database.

## Local defaults

- `memory status|enable|disable` controls learning runs. Disabled learning blocks new verification runs and materialization. It does not erase stored records. Explicit Wiki inspection is still available.
- `telemetry status|enable|disable` controls the local signal file. `OTEL_SDK_DISABLED=true` suppresses new signals. Provenance records required for verification are separate from telemetry.
- `telemetry report` summarizes local spans by operation and compares recent runs with and without recall. Elapsed time is observed runtime. Input sizes are heuristic where token metering is unavailable. Missing charges stay unknown.
- `cost` reports observed checks and time. Neither command infers savings from an unmatched comparison.
- `telemetry purge --confirm` deletes the signal file only. SQLite prunes old learning records on commits with a 90-day window and count limits. Local JSONL uses size-triggered rotation. Export any evidence you need to retain.
- Signal payloads contain operation names, random identifiers, hashed scope, outcomes, counts and timings. The signal file omits notes, CLI arguments, prompts, search text, and provider keys. Do not put secrets in lessons or skill metadata.

## Export

```sh
lite-skill telemetry export --out snapshot.jsonl
lite-skill telemetry export --otlp http/protobuf
lite-skill telemetry export --otlp grpc
```

The first command creates a new local file. The last two explicitly send the current snapshot to `OTEL_EXPORTER_OTLP_ENDPOINT`. Use a base URL such as `http://127.0.0.1:4318` for HTTP or `http://127.0.0.1:4317` for gRPC. Non-loopback endpoints require TLS. Use a trusted collector. Export is manual, does not clear the file and can resend prior spans. Check the receiver before retrying incomplete delivery.

The file interleaves traces, metrics and logs, one OTLP JSON request per line. Use the network commands for a standard Collector OTLP receiver. Learning trace IDs match the run IDs in candidate provenance. Metrics are Lite Skill operations, not model inference spans. See the [OTLP protocol](https://opentelemetry.io/docs/specs/otlp/).

## Share a lesson without sharing a database

```sh
lite-skill wiki export --skill clean-cells --version v1 --trigger pasted-tabs --out okf-copy
lite-skill search --root okf-copy --scope wiki --query whitespace
lite-skill sbfs export --root sbfs-copy --skill clean-cells --version v1 --trigger pasted-tabs
lite-skill sbfs recall --root sbfs-copy --skill clean-cells --version v1 --trigger pasted-tabs
```

The [OKF bundle](https://github.com/GoogleCloudPlatform/knowledge-catalog/blob/main/okf/SPEC.md) contains scoped Markdown and an index. The SBFS schema-1 snapshot contains backed activation records and fixed descriptions of recognized rules. Use a new output directory. Legacy recall reads an explicitly selected store in read-only mode. The bridge never registers or invokes legacy code. Use the optional compatibility script with Second Brain revision `581f746` to exercise the independent reference reader.

## Automatic local telemetry

The optional Codex Orchestrator kernel collects local telemetry without a daemon, an extra database or a network call. The state lives in `LITE_SKILL_HOME`, or in `os.UserConfigDir()/lite-skill/codex-orchestrator` when that variable is unset. The new actions use that home only.

```sh
lite-skill orchestrate ROOT observe     # one raw Codex hook payload on stdin
lite-skill orchestrate ROOT reconcile   # refresh the late tail of every transcript
lite-skill orchestrate ROOT report      # totals and per-source details
lite-skill orchestrate ROOT learn       # inactive local learning candidates
lite-skill orchestrate ROOT evaluate    # replay of comparable committed outcomes
```

- `observe` takes the raw hook payload on standard input, always prints `{}` on standard output and never fails the host. A malformed payload, an unknown event or a missing session is ignored.
- `reconcile`, `report`, `learn` and `evaluate` take `{}` or `{"project":"/absolute/path"}` and answer one JSON object with `totals`, `sources` and, where they apply, `groups`, `candidates` and `evaluations`.
- `CODEX_ORCHESTRATOR_TELEMETRY=off` switches the automatic path off: the observer reads nothing and writes nothing. The manual actions stay available and answer from the facts that are already committed.

### Hook wiring

The installed orchestrator points every event at the same command. The observer needs no task environment variable; it namespaces by session, project and turn.

```json
{
  "hooks": {
    "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "lite-skill orchestrate .agents/skills/codex-orchestrator observe", "timeout": 5 }] }],
    "SubagentStart": [{ "hooks": [{ "type": "command", "command": "lite-skill orchestrate .agents/skills/codex-orchestrator observe", "timeout": 5 }] }],
    "SubagentStop": [{ "hooks": [{ "type": "command", "command": "lite-skill orchestrate .agents/skills/codex-orchestrator observe", "timeout": 5 }] }],
    "PostToolUse": [{ "hooks": [{ "type": "command", "command": "lite-skill orchestrate .agents/skills/codex-orchestrator observe", "timeout": 5 }] }],
    "Stop": [{ "hooks": [{ "type": "command", "command": "lite-skill orchestrate .agents/skills/codex-orchestrator observe", "timeout": 5 }] }],
    "Interrupt": [{ "hooks": [{ "type": "command", "command": "lite-skill orchestrate .agents/skills/codex-orchestrator observe", "timeout": 5 }] }]
  }
}
```

Only an exact initial `$codex-orchestrator` invocation activates a thread. A quoted name, a mention or a prompt that only mentions the skill later never activates anything, and a thread that was never activated is never observed. The observer never authorizes, never dispatches and never activates another thread.

### Sources

- The Codex transcript under `CODEX_HOME/sessions` is read incrementally. The path the host supplies is trusted only when it stays under that root and its name carries the same session. Only complete lines are consumed and a partial line is left for the next read. A prompt hook must name its `turn_id`: only that turn is bound, the reading stops at its `task_complete`, and the cumulative reading at the start of the turn is the baseline, so the earlier history is never a usage and a later turn is never counted. A turn that is still open keeps its baseline, so a later call measures the same turn.
- The local Offload ledger is read only, through the existing `~/.codex/skill-memories/offload/telemetry.sqlite3` store. A turn is joined on the key that the ledger uses: the hashed host turn digest, hashed once more. A distinct attempt is counted once, a failure is counted once, the charges of the workers are joined by their attempt key, and the lead is never added a second time as a usage. An unknown value stays unknown instead of becoming a zero.
- Billed amounts come from the joined charge of the ledger. Local estimates come from the local price list of the host tools, are computed from the delta of the turn and keep the version of that list. A model outside the list has no estimate, and no price is ever invented.
- Only an independent verdict gives a verified credit. A stop event, an exit code of zero or a completed turn never proves the quality of a turn.
- A native child is linked through the parent session and turn, the agent identifier and the transcript of the child. The child names its parent in its own transcript, and a child that does not is excluded. The delta of a child is counted once, with its reuse, and the sources stay separate: main, native and offload.

### Privacy

The telemetry records carry allowlisted values only: an event name, a source, a model, an effort, bounded counts, durations, token counters with explicit semantics, coverage and quality flags. They never carry raw text, a prompt, code, a credential, a filesystem path, or a session, thread or turn identifier. The private state keeps the identifiers it needs to find a transcript again; the exported records and the answers of the actions never repeat them.
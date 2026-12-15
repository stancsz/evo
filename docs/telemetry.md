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

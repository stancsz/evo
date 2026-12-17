# Continuous learning in Codex

This opt-in observer covers new local Codex sessions, including work outside orchestration. Existing teacher observation, orchestration, open-book exams, signed releases and telemetry export remain separate. The host lead owns evidence and dispatch. Keep workers isolated from the private ledger. CLI attestations require a trusted lead and OS boundary. They do not authenticate the caller or check a receipt with a provider.

## Setup and recovery

Build the CLI with Go. Preview `python scripts/episode_hooks.py --exe ABSOLUTE_EXE --backup NEW_BACKUP`, then repeat with `--apply`. Back up prior executables and installed skills before replacing them. Review the exact seven new commands with Codex /hooks. Run `lite-skill collect enable` and start a fresh session in a project. Run `lite-skill collect doctor` there. Check for SessionStart, UserPromptSubmit and Stop after a complete turn. Enabled alone says nothing about delivery. Compare the installer SHA-256 with the executable in hooks.json if events are missing. Check hook trust, current project, telemetry opt-outs and CLI versions. No history is imported.

Run `collect disable` to stop writes. To roll back, remove only the matching collect observe hook groups, restore backed-up executables and skill files, and preserve unrelated hook changes. Use `collect retain 30` to remove sessions inactive for 30 days or `collect purge --confirm` to clear this project's events. Retention is explicit. Protect exported snapshots separately.

Each Git worktree root, or exact working directory outside Git, gets its own private SQLite ledger under the local Lite Skill home. A startup event admits its session. Resuming a pre-install session does not admit it. A prompt starts a turn episode. The observer records event order, times, OS, opaque identifiers, tool categories and numeric exit when available. Tool success is not task success. No prompt, raw command, tool output, transcript, screenshots, hidden reasoning or model answer is retained by the observer.

## Trusted lead workflow

Use the episode ID delivered on the prompt. Check `student status EPISODE` before recording. Omit the ID only to inspect the latest turn. Pipe one JSON object per `lite-skill student record`. Responses contain Next, Outcome and failure counts. A repeated identical ID is safe. Supply a distinct SHA-256 receipt digest per event, tied to the real actor and observed evidence. Never invent model attribution. Keep examples small and review every field for confidential information before setting Reviewed. Automated screening is defense in depth.

Example shape for an attempt, with placeholders for the actual hashes.

```json
{"Episode":"<episode>","ID":"try-1","Kind":"attempt","Family":"null-default","Model":"<actual student>","Receipt":"<digest>","Reviewed":true,"Task":"Preserve valid zero values","Method":"Boolean fallback","Language":"JavaScript","Acceptance":"Zero remains zero"}
```

- Record `attempt` with Task and Method. Add reviewed Constraints, Environment, Version, Difficulty, Skill, Effort, Role, Diff, InputTokens, CachedTokens, ReasoningTokens, OutputTokens, DurationMS and CostMicrosUSD when observed. Keep missing values null. Use `retrieval` or `feedback` with Skill and Evidence for recommendations, use, rejection or user response.
- Record `failure` with Method, normalized Cause and Evidence or `correction` with Correction. Retry with another attempt. After two failures of one cause or explicit correction, handle request-hint via the existing learn help/next route. Send only the blocker to Advisor. Record one Hint with kind `hint`. Resume the same student.
- On request-astra the lead requests a bounded verified Astra 6.3 demonstration under existing permissions. Record `demo` with Explanation, Example, Boundary, Counterexample and Check. Record `teacher-pass` or `teacher-fail`. Only after pass let the original student reproduce the fix and record `teach-back` with Explanation and Example.
- Use `verified` only with an independent check of the student's work. An assisted pass requires a fresh, isolated student of the same model on a different Variation without teacher help. Record `transfer-pass` or `transfer-fail`. Use `regression` to withdraw a result. All verdicts require Independent=true, Check and Evidence. Keep answer keys out of the exercise. These events do not grant qualification.
- Keep Family stable across all related tasks, retries and near duplicates. Record corrections against the original episode. Keep unverified records pending. The CLI emits decisions and never launches a paid model.

## Local training example

Run `dataset stats`, `dataset validate` and `dataset export ABSOLUTE_NEW_DIRECTORY` from the project. Keep exports outside repositories. Verify the version 1 manifest and hashes. Files contain JSON lines of reviewed records and an ordered timeline. Family hashes reserve 2/16 each for validation and held-out evaluation. Training-family failures go to negative.jsonl. Never train on validation or heldout, including their failed examples. Review family assignments for semantic duplicates and regenerate snapshots after corrections.

Suppose the student tries `value || 10` twice and fails a zero test. A hint fails, then the teacher demonstrates `value ?? 10`. After independent verification the student reproduces it and passes a different unaided case. The future Rust trainer can turn the train-partition example into a supervised pair.

| Field | Example |
| --- | --- |
| Input available before the intervention | JavaScript fallback, zero becomes 10, two falsy-value failures, prior hint failed |
| Target from the verified demonstration | Check for null or undefined. Use value ?? 10 when zero must be preserved. |
| Boundary | Boolean fallback is appropriate if every falsy value should trigger the default. |
| Separate evaluation family | Preserve false in a configuration override without revealing the answer. |

Freeze the external helper model. Minimize next-token loss on the target only, updating the low-rank matrices. Never include future checks or the teacher answer in the input. Train abstention from independently successful attempts. Compare with retrieval alone on frozen unseen families, including wrong-context controls. This repository does not train or load weights.

Start experiments at rank 8 on query and value projections. With 24 layers, two square 2048-wide projections per layer and 2-byte parameters, the payload is 24 × 2 × 8 × (2048 + 2048) × 2 = 3,145,728 bytes (3 MiB), plus the safetensors header. Actual dimensions determine file size. Exclude base weights and optimizer state.

## Portable student lessons

With collection and memory enabled, a trusted lead on Codex or Claude Code can pipe a reviewed JSON summary to `lite-skill student record --lesson` in the project. This does not require a prompt event and never counts toward qualification. Use a stable lowercase SHA-256 Receipt of scoped evidence, a lowercase Family slug (up to 31 characters), nonempty Problem, Cause, Method, Evidence and Boundary, Help (none, advisor, sol, astra or mixed), Outcome (verified, failed or withdrawn) and Reviewed true. Optional nonnegative integer fields are DurationMS, InputTokens and OutputTokens. Never submit private identifiers, credentials or raw transcripts.

Repeat identical input to recover a lost response. A changed payload with the same receipt is rejected. The response gives Ref and Telemetry. The project ledger atomically stores a summary and, when telemetry is enabled, one OTLP JSON log with an opaque reference, outcome, assistance category and supplied measurements. This separate local log stays out of general telemetry exports. Disabling telemetry suppresses new signals without backfill. Use collect disable to stop explicit summaries too. The existing collect retain and purge commands cover lessons and their signals.

Use `lite-skill student recall FAMILY` to inspect the latest five summaries, `lite-skill student lesson REF` for private details and `lite-skill student otel REF` for the log alone. A missing signal returns a nonzero exit. Check newer withdrawals before reuse and verify a private Second Brain note separately by its Concept ID.

See [live episode collection and controlled CoRA trials](live-cora.md) for the optional metadata companion and direct demonstrations.

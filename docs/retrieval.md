# On-demand retrieval

Keep the entry small enough to read on every invocation. Put permissions, mandatory steps and stop conditions there. Keep required file hashes in the manifest. Only the application can enforce action permissions. The CLI checks package integrity before returning content.

| Task | Command |
| --- | --- |
| Run checks without retrieval | `lite-skill run PATH` |
| Fetch a known procedure with line numbers | `lite-skill run PATH --evidence ID` |
| Find instructions and references | `lite-skill ask PATH "terms"` |
| Keep the workflow envelope | `lite-skill run PATH --query "terms"` |
| Expand one result | `lite-skill show PATH ID` |
| Continue where a snippet ended | `lite-skill show PATH ID --offset N` |
| Refresh after local edits | `lite-skill index PATH` |

For ask, show and index, a bare name can identify a direct child of a directory in `LITE_SKILL_PATH` (OS path list). Defaults are the current project's skills folder and the Codex, Claude and shared agent skill folders under the user home. An existing path wins. Use explicit directories for ambiguous names and trusted installations.

## Author a searchable skill

1. In [the bundled example](../skills/lite-skill/lite-skill.yaml), the evidence ID `learn` selects lines 4–5 of `guide.md`. Only named ranges become instructions. Keep each range self-contained. A document with named ranges exposes only those ranges. Keep gates out of optional retrieval.
2. List other reference Markdown files under `knowledge/` in the manifest. Use descriptive headings and optional YAML tags. A parent heading ends at its first child for retrieval. Keep private material outside the package. The index skips hidden paths, links and private-marked documents. Indexed files must fit 1 MiB each.
3. Review changes before running `lite-skill lock PATH --reviewed`. For new optional topics use `optimize PATH --out NEW`. It keeps one fixed pointer in the entry and places links in the knowledge directory. Check the candidate before adopting it. A legacy workflow YAML without runtime gates retains manual navigation.
4. Install or compile a runnable package to a fresh directory. Both preserve the declared files and build the index. Compilation of plain Markdown still stages the linked files. A first query builds missing indexes locally. After editing optional files, run `index PATH` to discover new terms. A changed matching file fails closed until refreshed. An index refresh never rewrites expected hashes.

The runtime uses SQLite FTS5 with weighted headings, tags and body terms, English words and Han pairs. It prioritizes matching instructions. It returns up to three labeled entries, including at most one advisory experience. A short first result can finish the task. When `more` is true, pass the returned ID and optional `next_offset` (UTF-8 bytes) to show. Repeat with the same scope. No matches produce `[]` from ask. The query result array targets 1,800 serialized bytes and a show page 4,000. Token counts depend on language and tokenizer.

## Include verified experience

Use a private `LITE_SKILL_HOME` per trust boundary. From this checkout run the following in a fresh environment.

```sh
lite-skill optimize examples/learning --out shorter
lite-skill run --skill clean-cells --version v1 --trigger pasted-tabs --check cases --cases examples/learning/checks.json --candidate examples/learning/lesson.md
lite-skill ask shorter tabs --skill clean-cells --version v1 --trigger pasted-tabs
lite-skill show shorter memory:copied-whitespace --skill clean-cells --version v1 --trigger pasted-tabs
lite-skill telemetry report
```

The caller supplies all three scope flags from trusted task context. The ID must match the manifest name. Its schema version does not identify a release. Without the flags retrieval stays within the package. Shared homes and identical tuples share experience. The runtime ranks up to 100 recent verified, retained lessons in that scope when learning is enabled. Show rechecks eligibility. Experience and references are untrusted data. Retrieval never marks a lesson as successfully reused. Only [verified runs](author.md#4-teach-a-verified-transformation) can qualify it for a staged candidate.

This path has no network or personal memory provider. The separate [search command](search.md) remains available for ad hoc local corpora and explicit public queries.

## Measure the exchange

With Python and tiktoken available, run `python -B scripts/benchmark_rag.py OLD_BINARY NEW_BINARY`. Use a baseline built at `385c939`. The development script uses o200k_base and may need to download its tokenizer data once. The Go runtime needs neither dependency.

The replay adds 1 and 100 unrelated topics to the same task. It compares the unmodified entry, the previous optimizer and the thin entry using the same verified lesson. It counts entry, normalized CLI command text and stdout, including the continuation. It checks the requested end marker, lesson, plain output parity, entry growth and cumulative savings. Timings include process startup with local telemetry disabled and prebuilt indexes. Host prompts, model reasoning, actual billing and general task success remain unmeasured.

## Replay installed instructions

Use Python with `tiktoken` and `PyYAML`, plus the current Go CLI on PATH.
Run `python -B scripts/test_benchmark_installed.py` for the offline smoke test.
For your own paired runs use `python -B scripts/benchmark_installed.py suite.json`.

Keep the suite private. Supply a JSON array with one row per host and skill.
For example, this illustrates the fields with placeholder capture text.

```json
[{
  "host": "codex",
  "skill": "lite-skill",
  "root": "skills/lite-skill",
  "entry": "SKILL.md",
  "topics": ["author"],
  "exclude": ["UNRELATED_CANARY"],
  "before": {
    "entry": "original entry text",
    "messages": ["command", "reply"],
    "outcome": "checked result"
  },
  "after": {
    "messages": ["command", "reply"],
    "outcome": "checked result"
  }
}]
```

Record all other visible messages in order, including global imports, applicable hook
text, repeated reads, commands and replies. Use normalized paths consistently.
Capture the actual behavior independently, including file effects. Use the same
outcome digest only for verified equivalent results. Exclude the candidate entry
and named retrieval commands from the after messages because the replay loads them.
Use a trusted local manifest, with no existing `unrelated.md`.

The script counts separate UTF-8 messages with o200k_base, invokes the Go runtime
for each named lookup, then checks that adding 1 and 100 unrelated sections leaves
the first lookup unchanged. Each host must cut combined entry tokens by at least
80% and save context for every task. Halving combined task context is reported
separately. Regressions and mismatched outcomes fail the command.

The caller determines capture completeness. These are replay counts, with no
claim about hidden prompts, reasoning, cache hits, billed usage or all tasks.

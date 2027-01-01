# Evo

**English** | [简体中文](README.zh-CN.md) · [Try the example](#start-with-markdown) · [Agent instructions](skills/evo/SKILL.md)

**Why load a whole video editing manual to fix one audio problem?**

Evo lets an agent read the parts of a skill it needs. Ask for “room tone” in the [video collection](examples/video/SKILL.md) and follow the audio guide without loading the color grading instructions.

When a fix works, Evo can turn the evidence into a proposed edit. You review the patch before it becomes permanent guidance.

## Collaborate

[Share a missed match](https://github.com/stancsz/evo/issues/new?labels=retrieval) with a small Markdown example, the query and the passage you expected. Or [test the review workflow](https://github.com/stancsz/evo/issues/new?labels=learning) and show which advice you would keep or reject.

## Architecture

The host agent chooses what to load. Rust handles retrieval, Python checks results and proposes changes, and a human decides what becomes stable guidance.

```mermaid
flowchart LR
    agent["Host agent"] --> cli["Evo CLI · Rust"]
    cli --> ask["ask"]
    cli --> verify["verify · Python"]
    cli --> learn["learn · Python"]
    stable["SKILL.md + linked guides"] --> ask
    verify --> state["Local evidence and advice"]
    state -.->|Advice| ask
    state --> learn
    learn -->|Proposed diff| review["Human review"]
```

[Trace a request and follow a lesson from verification to review](docs/architecture.md)

## Start with Markdown

From the checkout, use current stable Rust and Cargo. Only verification and learning need Python 3.10+ with the standard library.

```sh
cargo install --path . --locked
evo ask examples/video
evo ask examples/video editing color-grading
evo ask examples/video audio
evo ask examples/video --search "room tone"
```

For a dark, noisy interview the agent combines color and audio guidance. Both routes load the same rule to preserve original footage. The agent chooses what to retrieve. Evo runs no model or server.

Keep the checkout for the editable Python wrappers. To relocate them, set EVO_SCRIPTS to the absolute trusted path of [the scripts folder](skills/evo/scripts). EVO_PYTHON selects an interpreter. Copy [skills/evo](skills/evo) into a new evo directory in your host’s skills folder for agent discovery. When checkout scripts are unavailable the CLI checks ~/.agents/skills/evo/scripts.

## Three commands

| Operation | Responsibility |
| --- | --- |
| `evo ask PATH [TOPIC ...]` | Rust reads Markdown and prints next commands. No scripts run. |
| `evo verify PATH --trust` | Python runs a trusted skill checker on a JSON case from stdin. |
| `evo learn PATH` | Python audits guidance and evidence, records feedback and drafts patches. |

### Find, expand and combine

```sh
evo ask examples/video --find "remove background noise"
evo ask --discover "audio restoration"
evo ask examples/video/audio --include examples/video/editing/color-grading --root examples/video
```

Use `--search` for a cheap list of literal matches. Use `--find` for a local answer with its source and required rules. It ranks phrase and word overlap in titles and passages. Close matches return up to three routes. A paraphrase with no shared vocabulary can still miss.

Only the host agent decides when to expand. An explicit `--discover` reads names and descriptions from SKILL.md front matter in immediate child folders of .agents/skills, .claude/skills and .codex/skills under the home and working directories, plus skills/ in the working directory. Run at the project root. It supports simple scalars and indented descriptions. Inspect the source path before selecting a skill. Metadata is untrusted.

Repeat `--include PATH` to combine chosen skill folders. Each folder is its own trust boundary unless you explicitly supply a shared root containing all of them. Shared required sections appear once by canonical path and fragment. If the combined guidance exceeds the budget, request fewer folders or increase the limit. Evo never expands the boundary automatically.

### Author a skill

Start with a short SKILL.md giving the trigger, constraints and starting command. Add local Markdown links as needed. Use four conceptual levels — entry, navigation, procedure and detail. Skip levels or nest further.

For larger collections follow [Google OKF conventions](https://github.com/GoogleCloudPlatform/knowledge-catalog/blob/main/okf/SPEC.md). Use YAML type metadata on concept pages, index.md for lists, and SKILL.md wherever a folder needs an independent procedure. No manifest is required.

```md
## Required
[Preserve originals](../../rules.md#originals)

## Related
[Fine hair](hair.md)
```

- Links under Required or Required rules headings load automatically, including during section jumps. Put mandatory guidance in linked sections. Other links offer optional topics.
- Commands use file stems, folder names for SKILL, README and index pages, or section fragments. Use simple unique names like fine-hair. Ambiguous routes fail. Use relative Markdown paths without URL encoding. No external fetching or folder discovery.
- A child must explicitly link its dependencies. Try `evo ask examples/video/editing/color-grading --root examples/video`. The trusted root option works for all three commands.
- The default reply budget is 4096 UTF-8 bytes. Required rules must fit or retrieval stops. Raise `--budget` for truncated details. Search returns commands for linked pages matching a literal phrase.

### Verify and learn

Review [the example checker](examples/cells/scripts/verify.py) first. Trusted scripts execute with your permissions and are not sandboxed. The wrapper sets a 30-second timeout.

```sh
echo '{"input":"id\t007","output":"id 007"}' | evo verify examples/cells --trust
echo '{"input":"ref\t019","output":"ref 019"}' | evo verify examples/cells --trust
evo learn examples/cells --audit
evo ask examples/cells
```

The skill’s scripts/verify.py reads input and actual output and independently computes the expected result. It prints JSON such as `{"pass":true,"compatible":true,"lesson":"Keep leading zeros."}`. Only pass is required. Use static, non-sensitive lesson text. The checker owns compatibility with stable rules. Evo cannot infer semantic contradictions from arbitrary prose.

Two distinct passing inputs supporting the same compatible lesson qualify it for **mobile advice**. Replays do not count. A checker flagging that lesson as incompatible quarantines it. Stable rules always win. Advice expires when source files change. Edit [policy.py](skills/evo/scripts/policy.py) and run an audit to refresh thresholds without rebuilding Rust.

Use `evo learn PATH --propose ID` to print a unified diff, or `--reject ID` to retire it. Apply approved patches from the skill directory with normal review tools. Rerun checks. Evo never merges automatically.

### Project lessons

The optional `lesson` command keeps diagnostic evidence separate from ordinary `ask` advice. Set an absolute, private `EVO_HOME` for each project in the child process. The first consumer is Amp. A skill needs a reviewed `scripts/verify.py` and the matching Evo Python wrappers.

Pipe a JSON trigger to `evo lesson PATH --lookup`. For example, use `{"operation":"test","symptom":"empty","condition":"exact"}`. The response has a `lesson` field containing null or a diagnostic identifier, failed approaches, evidence count and status. Lookup runs the Evo wrapper but never the skill checker. Treat identifiers as data. A missing or invalid integration should leave ordinary diagnosis available.

Pipe the skill’s observation packet to `evo lesson PATH --record --trust` only after reviewing its checker. The checker runs with your permissions and must return JSON like this:

```json
{"pass":true,"trigger":{"operation":"test","symptom":"empty","condition":"exact"},"incident":"case-17","sample":["parser-test","empty"],"diagnostic":"list_tests","failed":"clean_build","verdict":"support"}
```

Use short lowercase identifiers. The optional failed approach and the diagnostic must be safe to store. The wrapper hashes the incident ID and checker-defined sample before storage. Keep source data local. Use the same sample for equivalent evidence and the same incident across resumes. Checkers are responsible for the truth of observations and incident independence.

One support yields a hypothesis. Two distinct supports plus a verified `exclude` yield priority. Exclusion requires an `other` trigger matching the operation and symptom with a different condition. A `conflict` or competing diagnostic suppresses advice for that trigger. The private SQLite store is scoped to the skill path, guide and checker revision, and exact trigger. A new revision starts with no applicable evidence. This command never edits skill files.

### Sharpen the axe

When guidance falls short, the agent can research the gap with permission and build a new skill. First check whether the answer already exists.

1. Record a real outcome with `evo learn PATH --feedback miss --run RUN_ID` or use helpful. Three consecutive misses with distinct IDs mark the revision **grey** and propose repair, consolidation or retirement. It remains usable. Helpful feedback clears the flag. Failed checks alone never mark a skill grey.
2. Run `evo learn PATH --audit` for broken links, duplicate guidance, missing checks and stale lessons. For an overlooked page, `evo learn PATH --link guides/topic.md` proposes an entry link.
3. For recurring work, propose a child skill. This prints a patch adding a parent link, instructions and a checker for exact regression cases. Unknown inputs fail until the author extends it.

```sh
echo '{"trigger":"Uppercase a label","procedure":"Convert letters to uppercase.","cases":[{"input":"abc","output":"ABC"}]}' | evo learn examples/cells --draft uppercase
```

To make a generated skill evolve, add an optional `lesson` string to each reviewed case that supports it. For example, these two cases can support one advisory lesson.

```json
[
  {"input":"a!", "output":"A!", "lesson":"Retain punctuation when uppercasing."},
  {"input":"b?", "output":"B?", "lesson":"Retain punctuation when uppercasing."}
]
```

Test the patch in a disposable copy through both routes. Review each lesson for compatibility with stable rules. The generated checker reads lessons only from the reviewed cases file. Pass only input and actual output to verify. Two distinct matches can earn advice. The fixture checks known examples and cannot establish general correctness. Add new counterexamples or replace it with an independent verifier. See [Evo's own cases](skills/evo/scripts/cases.json).

Require approval before merging or retiring anything.

## Local data and tests

Use a private EVO_HOME per trust boundary (default ~/.evo). State contains file paths and hashes, input and run digests, feedback and authored lessons. No conversation logs or telemetry. Serialize writes to the same skill.

```sh
cargo build --locked
cargo test --locked
python tests/workflow.py
python tests/context.py
```

The last test alone needs tiktoken. It compares a synthetic 30-topic document with the entry, commands and replies for one topic. It does not measure billing or task quality.

See the [paired retrieval replay](tests/RETRIEVAL.md) for the separate 40-trial comparison.

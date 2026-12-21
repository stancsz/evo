# Evo

Give an agent just the parts of a skill it needs. Try verified advice across runs and merge improvements after review.

[中文](README.zh-CN.md) · [Agent instructions](skills/evo/SKILL.md) · [Example collection](examples/video/SKILL.md)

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

### Sharpen the axe

When guidance falls short, the agent can research the gap with permission and build a new skill. First check whether the answer already exists.

1. Record a real outcome with `evo learn PATH --feedback miss --run RUN_ID` or use helpful. Three consecutive misses with distinct IDs mark the revision **grey** and propose repair, consolidation or retirement. It remains usable. Helpful feedback clears the flag. Failed checks alone never mark a skill grey.
2. Run `evo learn PATH --audit` for broken links, duplicate guidance, missing checks and stale lessons. For an overlooked page, `evo learn PATH --link guides/topic.md` proposes an entry link.
3. For recurring work, propose a child skill. This prints a patch adding a parent link, instructions and a checker for exact regression cases. Unknown inputs fail until the author extends it.

```sh
echo '{"trigger":"Uppercase a label","procedure":"Convert letters to uppercase.","cases":[{"input":"abc","output":"ABC"}]}' | evo learn examples/cells --draft uppercase
```

Test the patch in a disposable copy through both routes. Require approval before merging or retiring anything.

## Local data and tests

Use a private EVO_HOME per trust boundary (default ~/.evo). State contains file paths and hashes, input and run digests, feedback and authored lessons. No conversation logs or telemetry. Serialize writes to the same skill.

```sh
cargo build --locked
cargo test --locked
python tests/workflow.py
python tests/context.py
```

The last test alone needs tiktoken. It compares a synthetic 30-topic document with the entry, commands and replies for one topic. It does not measure billing or task quality.

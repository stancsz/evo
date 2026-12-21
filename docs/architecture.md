# Evo architecture

[Back to Evo](../README.md) · [Agent instructions](../skills/evo/SKILL.md)

Evo separates the instructions an agent can use today from the changes it might adopt later. A single `SKILL.md` is enough for retrieval. Python enters the workflow only when the agent invokes `verify` or `learn`.

## How an agent finds guidance

For a dark interview with background noise, the agent can select two procedures and receive the shared preservation rule once.

```sh
evo ask examples/video/audio --include examples/video/editing/color-grading --root examples/video
```

```mermaid
flowchart TD
    agent["Host agent"] -->|ask| route{"Request"}
    route -->|Local lookup| local["Follow Markdown links"]
    route -->|Include skills| compose["Resolve each selected folder"]
    route -->|Explicit discovery| meta["Read installed and project skill metadata"]
    meta --> choices["Up to three candidate commands"]
    local -->|Clear match| rules["Resolve required rules"]
    local -->|Ambiguous match| choices
    compose --> rules
    rules --> budget{"Required rules fit?"}
    budget -->|No| stop["Stop and explain the limit"]
    budget -->|Yes| reply["Return guidance within budget"]
    advice["Current mobile advice"] -.->|If space remains| reply
```

The [audio guide](../examples/video/audio/SKILL.md) and [color guide](../examples/video/editing/color-grading/SKILL.md) both link to [the same rule](../examples/video/rules.md#originals). Evo identifies a rule by its canonical file path and section. Equal wording in different files remains separate.

- **Search stays local.** `--search` lists literal matches. `--find` ranks passages and returns a sourced answer or choices. A miss can suggest a wider search. The agent decides whether to run `--discover`.
- **Paths define trust.** Each selected folder is its own boundary unless the caller supplies a shared `--root`. Discovery reads metadata only. No retrieval path executes a skill script.
- **The budget covers the reply.** Direct navigation can shorten optional text. A selected passage or combined answer that cannot fit returns an error. Required rules always take priority.

## How a skill evolves

The [Evo skill](../skills/evo/SKILL.md) ships with [reviewed cases](../skills/evo/scripts/cases.json). Two different examples support the same lesson about checking the index before creating a new skill. Generated skills can use the same mechanism.

```mermaid
flowchart TD
    input["Input and actual output"] --> verify["evo verify PATH --trust"]
    verify --> check{"Trusted checker passes?"}
    check -->|No| stop["No learning credit"]
    check -->|Yes| lesson{"Compatible lesson supplied?"}
    lesson -->|No| hold["No new advice"]
    lesson -->|Yes| evidence["Record distinct input digest"]
    evidence --> threshold{"Enough evidence for this revision?"}
    threshold -->|No| pending["Keep pending"]
    threshold -->|Yes| mobile["Mobile advice"]
    mobile -.->|Tentative guidance| ask["evo ask"]
    mobile --> propose["evo learn PATH --propose ID"]
    propose --> review{"Human review"}
    review -->|Reject| retire["Withdraw advice"]
    review -->|Approve and apply| stable["Updated skill files"]
    stable -->|Stable guidance| ask
```

By default, two distinct passing inputs must support the same lesson. A replay adds no credit. The checker decides compatibility. An explicit conflict quarantines that lesson. The generated checker accepts exact reviewed cases and cannot establish correctness on unseen inputs.

Local state lives under `EVO_HOME` or `~/.evo`. The skill path separates stores. File hashes tie advice to a revision. A source change invalidates old advice. Only applying a reviewed patch changes stable files.

**Drafts and index repairs can start immediately.** The evidence threshold applies to learned proposals. An author can run `evo learn PATH --draft NAME` to propose a child skill or `evo learn PATH --link FILE` to connect an existing guide without prior verification runs. Both print a patch for review.

**Usefulness is a separate signal.** Three consecutive explicit misses from distinct runs mark the revision grey and prompt a review. A failed check alone cannot mark a skill grey. The skill remains available.

## Where to make a change

| Change | Source |
| --- | --- |
| CLI dispatch, trust boundaries and advice loading | [Rust entry point](../src/main.rs) |
| Markdown traversal and shared rules | [Guide](../src/guide.rs) |
| Passage selection and metadata discovery | [Passages](../src/guide/find.rs) and [ranking](../src/rank.rs) |
| Trusted checker execution | [Verification wrapper](../skills/evo/scripts/evo_verify.py) |
| Thresholds, evidence and feedback | [Python policy](../skills/evo/scripts/policy.py) |
| Drafts, audits and proposals | [Learning wrapper](../skills/evo/scripts/evo_learn.py) |
| Agent decisions and recovery | [Navigation](../skills/evo/navigate.md) and [Sharpen the axe](../skills/evo/sharpen.md) |

See [workflow tests](../tests/workflow.py) for executable examples and the [retrieval replay](../tests/RETRIEVAL.md) for benchmark coverage.

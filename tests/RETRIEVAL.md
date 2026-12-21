# Retrieval replay

Compare release builds from commit 92a5b7c and the current checkout. Build each with `cargo build --release --locked` and run `python tests/retrieval.py BASELINE_BINARY CANDIDATE_BINARY` with tiktoken installed. Use full paths to both executables.

The fixture contains 10 target skills and 5 distractors. Ten discovery tasks each have literal and paraphrased forms. Another 10 tasks request a procedure and 10 combine pairs. Each trial starts a fresh CLI process with the same synthetic library, empty local state, 4096-byte default reply budget and at most two calls. The driver counts command lines, stdout and stderr with o200k_base, including misses.

| Task | Correct before → after | Calls before → after | Tokens before → after |
| --- | --- | --- | --- |
| Literal discovery | 10 → 10 | 10 → 10 | 160 → 575 |
| Paraphrased discovery | 0 → 10 | 10 → 10 | 413 → 420 |
| Direct lookup | 10 → 10 | 20 → 10 | 735 → 575 |
| Composition | 10 → 10 | 20 → 10 | 1,247 → 735 |
| Total | 30 → 40 | 60 → 40 | 2,555 → 2,305 |

Each discovery trial accepts the expected route in the first three or a direct answer with the expected instruction and mandatory rule. Lookup and composition require actual guidance and expected rules. Baseline lookup follows the first literal search route. Composition uses two separate calls on the baseline. The extra candidate-only metadata discovery trials found 10/10 literal and 10/10 paraphrased targets. These are excluded from the paired totals.

The measured rate rose from 11.74 to 17.35 successful trials per 1,000 retrieval tokens. Literal discovery alone is more expensive with direct answers. Prefer --search when only paths are needed.

These are synthetic CLI measurements on Windows, not a live agent study. The cases were fixed before implementation and two near ties informed ranking changes. This is a regression suite, not a held-out estimate of performance. The driver reuses the literal discovery queries for lookup, with different acceptance criteria. Results do not measure whether an agent can execute the procedure or generalize to unseen tasks.

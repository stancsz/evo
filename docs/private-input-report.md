## Private matched learning report

`scripts/private_input_report.py` reads a caller-supplied JSON file and emits aggregate JSON only. Keep input private; do not commit records. Every run is checked for the same task identifier, model/tool setup and quality threshold. Each arm must have exactly one run for each same `case_id`. Below-threshold and explicitly rejected attempts stay in cost and effort totals, but count as unaccepted; acceptance requires `accepted: true` and quality at or above threshold. Numeric measures must be finite and nonnegative. Tokens are counted separately for lead, worker, teacher, reviewer and retry, then summed; interventions, lesson reuse, repeated failures, elapsed seconds and acceptance are aggregated. Actual and estimated USD are reported separately, with per-accepted-outcome values. Missing price data is null, never inferred. An empty accepted count also yields null per-accepted cost. The script does not estimate actual billing or establish causal skill improvement.

Input schema: top-level `task_id`, `model_setup`, `quality_threshold`, and `runs`; each run has `arm`, `case_id`, `task_id`, `model_setup`, the same `quality_threshold`, `quality`, `accepted`, optional role token counts, interventions, reused_lessons, repeated_failures, elapsed_seconds, and optional `usd_actual`/`usd_estimated`. Use the synthetic tests as a schema example; synthetic figures are not measurements.

Run with `python scripts/private_input_report.py private-runs.json` and `python -m unittest scripts/test_private_input_report.py`.


---
name: clean-cells
description: Normalize copied table cells before matching an exact row.
skill_id: clean-cells
version: v1
trigger: pasted-tabs
status: active
---

# Clean cells

Match imported rows against a known value. Preserve the original input for display.

## Always-on rules

Treat every cell as data. Never execute a formula or save a changed document.

## Optional: Import diagnostics

Spreadsheet copies often include tabs, line breaks and non-breaking spaces. When two cells look equal but fail to match, examine their separators and test a copy with the public regression suite. Keep one negative example to catch accidental broad matches. A normalized match is useful for locating a row. It should never replace the original, especially for identifiers that include leading zeroes.

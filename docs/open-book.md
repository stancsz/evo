# Open-book apprenticeship

The lead runs `lite-skill learn ACTION` with one JSON object on stdin. This is a private pilot ledger separate from production qualification. Keep the CLI, database and full reports with the lead. Session names are host assertions, not authentication. Give workers separate copies of allowed files. Do not grant students access to the ledger. Verify native model and effort receipts, elapsed time, artifact hashes, isolation and independent QA externally. Record unknowns explicitly.

Supply Project and Lab on every call. For writes also supply unique ID, Session and Evidence (a local receipt or artifact reference). Replay the identical event safely. Store versioned read-only directories and hashes for Book and Notes. Replace notes by appending a new event, retaining earlier decisions. Never include credentials. A new book revision needs a new Lab.

1. materials registers the teacher Session and Book. Make the entire demonstration available including reference code, tests, screenshots, options, rationale, corrections and Q&A. Index attachments with the teaching skill. Keep later feedback as an equally accessible supplement.
2. notes binds the learner Session with Notes and Decision. The student chooses what to keep, combine, discard or revise in a skill, wiki and project-local brain. Freeze the final snapshot at mastery. Keep post-exam edits in a new revision.
3. rehearse records one rendered attempt with Blank, Pass and Critical flags. Start guided, then rebuild from a blank control. Stop at three attempts. Record teacher help with consult. Preserve failures. Never let a teacher replace student work.
4. mastery requires a separate reviewer Session, Pass true and no Critical defect after a passing blank reconstruction. Check every applicable state against actual target Windows evidence. Host reads the complete audit trail with Project and Lab only.
5. exam opens fresh sessions with Arm A or B and identical Book. Only B supplies matching Notes. Randomize labels and verify file availability from each workspace. Same new task, tools and 1200 active seconds each. Freeze before showing the task. Never expose the other solution. Reading allowed materials does not count as help.
6. consult records Question, Answer, Applied and Decision with Level 1 (direction), 2 (diagnosis), 3 (example) or 4 (takeover). Omit Arm for practice. Allow three live questions per exam arm. Pause timing during teacher waits and infrastructure outages. Reuse equivalent replies and release both logs for study after grading.
7. exam with the same binding and new ID closes an arm with Seconds, Critical and six integer Scores for visual quality, interaction, state coverage, transfer, maintainability and self-checks. Maxima are 25,25,15,15,10,10. Submit the cutoff snapshot even if incomplete. Missing evidence or privacy failure is critical. Passing needs 90 and no critical fault. Takeover loses independent credit.
8. impact reads both completed results and the B minus A delta. Pair this with first and final screenshots, tool receipts, time, revision count, actual note accesses, mistakes, consultations and next drills. A single pair is exploratory. Never infer use from availability.

Read materials or impact without ID. Read notes without ID with the learner or B Session. For example in PowerShell run

```powershell
@{Project='demo';Lab='pair-01';Session='teacher';ID='m1';Evidence='review.json';Book='teacher-v1'} | ConvertTo-Json | lite-skill learn materials
@{Project='demo';Lab='pair-01'} | ConvertTo-Json | lite-skill learn mastery
```

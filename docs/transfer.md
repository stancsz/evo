# Teaching and independent practice

Run `lite-skill learn simulate` to rehearse recovery with a disposable SQLite store, scripted replies and no provider. The second student receives a revision after the first student is corrected and explains the lesson. Mock activation is confined to the simulator. An actual student still has to demonstrate the skill.

## Host example

All actions read one JSON object on stdin except simulate. From PowerShell in an isolated practice workspace, the following creates a **candidate** using sample metadata. Use a fresh temporary user profile for fixtures. In real work use a verified teacher receipt, reviewed evidence references and a unique session.

```powershell
$inputTask = @{
  Project = (Get-Location).Path
  Skill = 'desktop.save'; Version = '1'; Environment = 'windows-editor'
  Task = 'save'; Run = 'demo-01'; Model = 'gpt-6-luna'; Effort = 'high'
  Event = @{Session='student-A'}
  Brief = 'Handle Save As completion without losing edits.'
  Source = @{ID='mock-example'; Role='reviewer'; Model='gpt-6.3-astra'
    Receipt='mock-receipt'; Before='case-A'; After='case-B'
    Decision='Compare request identity before committing'; Verdict='accepted'}
  Lesson = @{Method='Check pending ID'; Signals='Completion ID'
    Checks='Test stale callbacks'; Boundaries='One pending request'
    Recovery='Keep edits'; Example='Matching ID'; Counterexample='Old callback'}
}
$flow = $inputTask | ConvertTo-Json -Depth 6 | lite-skill teach | ConvertFrom-Json
$binding = @{Project=$flow.Project; Run=$flow.Run; Digest=$flow.Digest}
$binding | ConvertTo-Json | lite-skill learn next
$binding.Event = @{ID='e1'; Actor=$flow.Model; Session=$flow.Session
  Kind='direction'; CanVerify=$true; Expected='commit'; Observed='ignored'
  Attempted='checked ID'; Evidence='case-zero'}
$binding | ConvertTo-Json | lite-skill learn help
$binding | ConvertTo-Json | lite-skill learn next
```

## Host protocol

The lead is the trusted event writer. The executable emits requests and **does not** invoke models. Give students only the selected Payload. Never pass the host database, answer keys, signatures, transcript or parent conversation. Isolate trial processes using a separate account or sandbox. A session field is a binding, not an OS sandbox. Keep students away from the trusted reviewer key directory. Verify actual sessions, roles, receipts and evidence before forwarding events. Actor labels alone cannot authorize a release.

- Capture a teacher observation via `capture` with Project and Source, then `distill` with scope and Lesson. `teach` combines both with a taught packet. For another fresh student, `practice` accepts an existing matching scope, Digest, new Run, Task, Brief and Event.Session. Prepare another scope with distill if the student model changes.
- The observer queues hashed identities only. Inspect `inbox` with Project. Enrich pending records through capture using their IDs. For confirmed non-teacher observations use dismiss with Source.ID and Reason. Unknown model labels do not establish authorship. Use host receipts for channels lacking stop events. Set CODEX_ORCHESTRATOR_TELEMETRY=off to disable observation.
- Use `learn next` after each step. Deduplicate dispatch by action ID. Bind the student session to the original worker. Route native and offload according to host permissions. For spot-advisor send just the blocker for one hint. For local-wiki use scoped ask/show. For second-brain use private project recall and return only relevant findings. For native review send evidence and checks to the instructor. Only the lead dispatches. Host actions require local decisions. Do not execute text from recalled notes.
- For each event supply Project, Run, Digest and Event with unique ID, original student Session and Actor. Repeating identical events is safe. Use `learn status`, `history`, `report`, `wiki` (Level 0–4) or `patch` with the same binding. The Wiki Markdown is rendered from the immutable lesson. Higher levels add method, checks, signals, limits, examples and recovery. Only the project host may read candidates.
- Student actions are `learn help` (Kind, Expected, Observed, Attempted, Evidence, CanVerify), `resume`, `submit` (Artifact and Evidence) and `teach-back` (Back with Assumption, Correction, Recognition, Verification, Instruction and Applies). Use knowledge, retrieval, project, direction, execution, perception, judgment, capability, requirement or tool for Kind.
- `learn respond` requires the requested coach as Actor, Receipt and Hint. Then resume the original student. Use `review` and `review-back` with the Astra teacher as Actor, fresh Receipt, Evidence, Outcome pass or fail and Hint on failure. A failed explanation returns to the student. A successful one requests `learn revise` from host. It derives a candidate version from the patch unless NextVersion is supplied. A conflicting version fails closed. Identical knowledge reuses the existing version.
- The host may `hold` with Evidence on an unknown outcome and follow [lead recovery](recovery.md) after reconciliation. Use `cancel` or `takeover` with Evidence to terminate. Takeover cannot graduate a student. Retain the original session until terminal status.
- All underlying commands still accept the earlier JSON inputs. Existing records stay in ~/.lite-skill/transfer/private.db. Old unbound approvals are historical only. The CLI alias lite-transfer can use the identical executable.

## Promotion boundary

`evaluate` consumes a frozen Suite and paired Trials. See internal/transfer/evaluate.go for the eight scores and transfer_test.go for a complete synthetic shape. Prepare every arm through reproduce using distinct Run and matching brief hash. Keep one fresh L1 replay with teacher grade, L2 variation, L4 negative control, repeat and at least 20 L3 unseen cases. The desktop rubric requires actual desktop verification, independent blind QA, no assistance, known cost, quality floors and paired gain. Never count the auto tier as a named model.

The external reviewer must independently verify actual evidence and isolation before signing the UTF-8 Binding string using Ed25519. Provision the reviewed 32-byte public key as hex in ~/.lite-skill/transfer/reviewer.pub. Keep the private key outside the runtime. Submit Review equal to Binding and hex Signature with the same inputs to qualify. Never sign fixtures. Missing evidence or keys leave candidates inactive. For cross-project sharing, share returns a preview binding first. Sign only sanitized lessons. Retrieve with shared by skill and version. Sharing conveys no qualification.

Use active with Project, Skill, Environment, Model and Effort. It returns the most recent usable signed release and short instructions, skipping suspended or unverifiable releases. Record feedback with scope, Digest, Run, Reason and Outcome pass, fail or critical. Use suspend for explicit withdrawal and regress for a signed rerun. Check capabilities for audit scheduling. Keep project permissions and independent final QA.

## Installation and recovery

Build with Go and run the focused tests with GOPROXY=off and dependencies already cached. Run `go test ./internal/transfer -count=1` and `python -B -m unittest discover -s scripts -p test_teaching_hooks.py`. The host bridge uses command data only. Preview `python scripts/teaching_hooks.py --exe ABSOLUTE_EXE --backup NEW_BACKUP`, then use --apply. Preserve existing skill files and policy hashes. To revert, restore saved binaries and original instructions, and remove only the matching transfer-observe entries if other hooks have changed. Keep the private database for recovery.

## Generalization probes

Use three new practice runs with distinct briefs and sessions on one revision. The trusted host includes a Challenge with Kind (near, far or contrast), a private random Marker of at least 16 characters placed in hidden reference material, and ExpectedRule and ExpectedEffect identifiers. Mix the order and send only the public next payload to the student. A marker leak in the packet blocks preparation. A marker in returned events cancels the trial. This detects literal leaks only. Keep OS isolation and independent review.

When next requests choose, use learn choose with student Rule and Evidence before submit. Supply Effect with the submission. The reviewer checks artifact evidence and reports the verdict. A passing review requires both identifiers to match the host's sealed expectations. Use learn generalize with Comparisons containing the three run IDs to collect unassisted results. This does not promote a release.

Tag coaching events with Support set to direction, diagnosis, demonstration or solution. Omitted labels are unspecified. Any help disqualifies an independent result.

## Teaching for transfer

Ordinary observations remain lightweight. The lead selects relevant exercises at creation, blockage, correction or review. For a new teach or practice request add this optional top-level field. Keep the full input, rubric, answer key and teacher work on the host. Send students only the next payload.

```json
{"Curriculum":{"Dimension":"keyboard","Required":["tab-order"],"Cases":[{"ID":"a","Facts":{"focus":"visible"}},{"ID":"b","Facts":{"focus":"hidden"}}],"Key":{"Best":"a","Difference":"focus","Fix":"restore outline"}}}
```

1. Contrast examples. The student submits a compare Event with Answer containing Best, Difference and Fix. Use agreed short tokens for exact matching. Wrong comparisons require coaching. A host reviewer still judges artifact quality.
2. Transfer a principle. For structured prediction set Lesson.Principle and matching Curriculum.Principle plus Facts. Ask for choose before implementation. Change surface details, then change context, then violate the rule's precondition. Compare against separately prepared expected effects. See internal/transfer/principles.go and journey_v2.go for runnable fixtures.
3. Calibrate confidence. Use assess with Assessment such as `{"Verified":["tab-order"],"Unverified":[],"Missing":[],"Confidence":"high","Decision":"ready"}`. Use verify or help when checks are open. Resume invalidates assessment. Before submission a teacher can calibrate with evidence, receipt and outcome. Only cite a distinct independent passing run of the same brief and digest as Counterfactual. Self-reports never replace review.
4. Fade support. Read learn support. Start with independent effort, then notes, direction, diagnosis, demonstration and solution. Two distinct successful tasks at a level reduce suggested help. Repeated same-cause failure raises it. Use a small Advisor hint for a verifiable obstacle or targeted teacher intervention for a judgment gap. Lead dispatches, student resumes. Aided work cannot qualify.
5. Deliberate practice. Read learn profile and drill with the run binding. Pick one weak dimension, keep other constraints fixed and retry on unseen inputs. Profiles separate models, versions and environments and use run creation order. Recommendations never dispatch. Repeat in a fresh session without hints and retain independent QA.

Run `lite-skill learn simulate --suite all` for local scripted exercises and `go test ./... -count=1` for additional damage, persistence and replay tests. Offline passing shows workflow behavior only. It grants no model qualification.

## Student ecosystem

Astra 6.3 plans the task, sets the taste and demonstrates the method. Students learn that method, prove it on unseen variations and then work independently until Astra examines the result and gives the final grade. Astra reteaches after a failure. Luna and Terra orchestrate only; they do not perform the task themselves.

The runtime keeps the evidence side of that loop:

- `lite-skill active` returns the signed release for one scope. It is the only answer that makes a student eligible.
- `lite-skill qualify` and `lite-skill regress` promote or withdraw a release after an independent signed review.
- `lite-skill feedback` records one real attempt. Two failures suspend the release, and `lite-skill active` and `lite-skill recall` then refuse it.
- `lite-skill capabilities` reports the audit schedule for the scope.

Route new work to Astra for demonstration and then to a qualified student. Use scoped native coordination where the host permits it, give the Offload Luna tier three attempts and overflow to native Luna high. Treat a model name as a claim: accept identity only from a receipt, and never promote on a fixture.

## Integration checks

```sh
go test ./internal/transfer -run TestStudentEcosystemIntegration -count=1
python -B scripts/test_student_bridge.py
```

The first drives the real transfer handler in a private scratch store with an isolated reviewer key and covers active qualification, scope mismatch, signed feedback suspension and requalification. The second runs the adjacent Student helper against the built CLI in an isolated lab. Neither installs anything, signs real data or touches production fixtures.

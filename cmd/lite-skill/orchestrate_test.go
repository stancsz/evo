package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const orchestratorPolicyJSON = `{"version":1,"max_workers":2,"leads":{"routine":{"model":"gpt-6.1-terra","effort":"low"},"complex":{"model":"gpt-6.2-sol","effort":"low"},"planning":{"model":"gpt-6.2-sol","effort":"medium"},"creative":{"model":"gpt-6.2-sol","effort":"high"},"frontier":{"model":"gpt-6.3-astra","effort":"high"}},"workers":{"luna-worker":{"model":"gpt-6-luna","effort":"low"},"terra-specialist":{"model":"gpt-6.1-terra","effort":"low"},"sol-fixer":{"model":"gpt-6.2-sol","effort":"medium"},"astra-breaker":{"model":"gpt-6.3-astra","effort":"high"}}}`

// newOrchestratorFixture builds a skill folder with a hash-locked policy and
// a project directory to work in.
func newOrchestratorFixture(t *testing.T) (string, string) {
	t.Helper()
	base := t.TempDir()
	skillRoot := filepath.Join(base, "codex-orchestrator")
	project := filepath.Join(base, "project")
	for _, dir := range []string{skillRoot, project} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	skill := "# codex-orchestrator\n"
	writeOrchestratorFile(t, skillRoot, "SKILL.md", skill)
	writeOrchestratorFile(t, skillRoot, "policy.json", orchestratorPolicyJSON)
	skillSum := sha256.Sum256([]byte(skill))
	policySum := sha256.Sum256([]byte(orchestratorPolicyJSON))
	manifest := "version: 1\n" +
		"name: codex-orchestrator\n" +
		"files:\n  - SKILL.md\n  - policy.json\n" +
		"preflight:\n  required_files: [SKILL.md, policy.json]\n  sha256:\n" +
		"    SKILL.md: " + hex.EncodeToString(skillSum[:]) + "\n" +
		"    policy.json: " + hex.EncodeToString(policySum[:]) + "\n" +
		"completion:\n  required_files: [SKILL.md]\n  sha256:\n" +
		"    SKILL.md: " + hex.EncodeToString(skillSum[:]) + "\n"
	writeOrchestratorFile(t, skillRoot, "lite-skill.yaml", manifest)
	return skillRoot, project
}

func writeOrchestratorFile(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runOrchestrate(t *testing.T, root, action, input string) (map[string]any, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	err := orchestrateCommand([]string{root, action}, &stdout, &stderr, strings.NewReader(input))
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if decodeErr := json.Unmarshal(stdout.Bytes(), &result); decodeErr != nil {
		t.Fatalf("decode %q output: %v", stdout.String(), decodeErr)
	}
	return result, nil
}

func mustOrchestrate(t *testing.T, root, action, input string) map[string]any {
	t.Helper()
	result, err := runOrchestrate(t, root, action, input)
	if err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	return result
}

func TestOrchestrateRouteAnswersLeadAndWorker(t *testing.T) {
	skillRoot, _ := newOrchestratorFixture(t)
	result := mustOrchestrate(t, skillRoot, "route", `{"kind":"creative","worker":"luna-worker"}`)
	lead, ok := result["lead"].(map[string]any)
	if !ok || lead["model"] != "gpt-6.2-sol" || lead["effort"] != "high" {
		t.Fatalf("lead: %v", result["lead"])
	}
	worker, ok := result["worker"].(map[string]any)
	if !ok || worker["name"] != "luna-worker" || worker["model"] != "gpt-6-luna" || worker["effort"] != "low" {
		t.Fatalf("worker: %v", result["worker"])
	}
	capabilities, ok := result["capabilities"].(map[string]any)
	if !ok || capabilities["dispatch"] != false || capabilities["permission"] != false {
		t.Fatalf("capabilities: %v", result["capabilities"])
	}
	if result["max_workers"] != float64(2) {
		t.Fatalf("max_workers: %v", result["max_workers"])
	}
}

func TestOrchestrateRouteOmitsUnrequestedWorker(t *testing.T) {
	skillRoot, _ := newOrchestratorFixture(t)
	result := mustOrchestrate(t, skillRoot, "route", `{"kind":"routine"}`)
	if _, present := result["worker"]; present {
		t.Fatalf("worker should be absent: %v", result["worker"])
	}
	lead, ok := result["lead"].(map[string]any)
	if !ok || lead["model"] != "gpt-6.1-terra" || lead["effort"] != "low" {
		t.Fatalf("lead: %v", result["lead"])
	}
}

func TestOrchestrateRouteRejectsUnknownKindAndWorker(t *testing.T) {
	skillRoot, _ := newOrchestratorFixture(t)
	if _, err := runOrchestrate(t, skillRoot, "route", `{"kind":"unknown"}`); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if _, err := runOrchestrate(t, skillRoot, "route", `{"kind":"routine","worker":"ghost-worker"}`); err == nil {
		t.Fatal("unknown worker accepted")
	}
	if _, err := runOrchestrate(t, skillRoot, "route", `{"kind":"routine","typo":true}`); err == nil {
		t.Fatal("unknown input field accepted")
	}
}

func useOrchestratorHome(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("LITE_SKILL_HOME", home)
	return home
}

func orchestratorJSON(t *testing.T, value map[string]any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOrchestrateLifecycleTransitions(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	base := map[string]any{
		"task":     "task-1",
		"owner":    "lead",
		"revision": "r1",
		"action":   "implement",
		"project":  project,
		"scope":    []string{"cmd/lite-skill/main.go"},
		"kind":     "creative",
		"goal":     "ship the kernel",
	}
	begin := orchestratorJSON(t, mergeOrchestrator(base, map[string]any{"authorized": true}))
	if _, err := runOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base)); err == nil {
		t.Fatal("begin without authorization accepted")
	}
	result := mustOrchestrate(t, skillRoot, "begin", begin)
	if result["status"] != "active" || result["dispatch"] != "none" || result["escalation"] != "none" {
		t.Fatalf("begin result: %v", result)
	}
	if _, err := runOrchestrate(t, skillRoot, "begin", begin); err == nil {
		t.Fatal("duplicate begin accepted; dispatch repeated")
	}
	first := mustOrchestrate(t, skillRoot, "status", `{"task":"task-1","project":`+orchestratorQuote(t, project)+`}`)
	second := mustOrchestrate(t, skillRoot, "status", `{"task":"task-1","project":`+orchestratorQuote(t, project)+`}`)
	if !bytes.Equal([]byte(orchestratorJSON(t, first)), []byte(orchestratorJSON(t, second))) {
		t.Fatalf("status is not idempotent: %v vs %v", first, second)
	}
	if first["status"] != "active" {
		t.Fatalf("status: %v", first)
	}
	cause := orchestratorJSON(t, mergeOrchestrator(base, map[string]any{"cause": "compile error"}))
	failed := mustOrchestrate(t, skillRoot, "fail", cause)
	if failed["status"] != "active" || failed["consecutive_failures"] != float64(1) {
		t.Fatalf("first failure: %v", failed)
	}
	paused := mustOrchestrate(t, skillRoot, "fail", cause)
	if paused["status"] != "paused" || paused["requires_reassessment"] != true {
		t.Fatalf("second same-cause failure: %v", paused)
	}
	if _, err := runOrchestrate(t, skillRoot, "resume", orchestratorJSON(t, mergeOrchestrator(base, map[string]any{"cause": ""}))); err == nil {
		t.Fatal("resume without authorization accepted")
	}
	resumed := mustOrchestrate(t, skillRoot, "resume", begin)
	if resumed["status"] != "active" || resumed["consecutive_failures"] != float64(0) {
		t.Fatalf("resume: %v", resumed)
	}
	finish := mergeOrchestrator(base, map[string]any{
		"verified": true,
		"receipt":  "run-42",
		"evidence": "go test ./... passed",
		"changed":  []string{"cmd/lite-skill/main.go"},
	})
	if _, err := runOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, mergeOrchestrator(base, map[string]any{"receipt": "run-42", "evidence": "x", "changed": []string{"cmd/lite-skill/main.go"}}))); err == nil {
		t.Fatal("finish without verification accepted")
	}
	outOfScope := mergeOrchestrator(finish, map[string]any{"changed": []string{"docs/other.md"}})
	if _, err := runOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, outOfScope)); err == nil {
		t.Fatal("out-of-scope change accepted")
	}
	completed := mustOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, finish))
	if completed["status"] != "complete" || completed["verified"] != true {
		t.Fatalf("finish: %v", completed)
	}
	candidate, ok := completed["learning_candidate"].(string)
	if !ok || candidate == "" {
		t.Fatalf("learning candidate missing: %v", completed)
	}
	data, err := os.ReadFile(candidate)
	if err != nil {
		t.Fatal(err)
	}
	var staged map[string]any
	if err := json.Unmarshal(data, &staged); err != nil {
		t.Fatal(err)
	}
	if staged["status"] != "inactive" {
		t.Fatalf("candidate is not inactive: %v", staged)
	}
	if _, err := runOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, finish)); err == nil {
		t.Fatal("finish accepted twice")
	}
	if _, err := runOrchestrate(t, skillRoot, "pause", orchestratorJSON(t, base)); err == nil {
		t.Fatal("pause accepted on a complete task")
	}
}

func TestOrchestrateRejectsMismatchedBinding(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	base := map[string]any{
		"task":       "task-2",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	if _, err := runOrchestrate(t, skillRoot, "resume", orchestratorJSON(t, mergeOrchestrator(base, map[string]any{"owner": "other"}))); err == nil {
		t.Fatal("owner mismatch accepted")
	}
	if _, err := runOrchestrate(t, skillRoot, "status", `{"task":"task-2","project":`+orchestratorQuote(t, project)+`,"revision":"r9"}`); err == nil {
		t.Fatal("revision mismatch accepted")
	}
	if _, err := runOrchestrate(t, skillRoot, "status", `{"task":"task-2","project":`+orchestratorQuote(t, project)+`,"scope":["docs/other.md"]}`); err == nil {
		t.Fatal("scope mismatch accepted")
	}
	if _, err := runOrchestrate(t, skillRoot, "status", `{"task":"task-2","project":`+orchestratorQuote(t, project)+`}`); err != nil {
		t.Fatalf("matching status rejected: %v", err)
	}
}

func orchestratorQuote(t *testing.T, value string) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
func mergeOrchestrator(base, extra map[string]any) map[string]any {
	merged := map[string]any{}
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range extra {
		merged[key] = value
	}
	return merged
}

func TestOrchestrateHookIsInactiveOutsideAnOptedInTask(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "")
	t.Setenv("CODEX_ORCHESTRATOR_PROJECT", project)
	result := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1"}`)
	if result["active"] != false || result["reason"] != "no_task_binding" {
		t.Fatalf("hook should be inactive: %v", result)
	}
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "ghost-task")
	result = mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1"}`)
	if result["decision"] != "deny" {
		t.Fatalf("a bound tool call for a missing task must be denied: %v", result)
	}
	hookOutput, ok := result["hookSpecificOutput"].(map[string]any)
	if !ok || hookOutput["permissionDecision"] != "deny" {
		t.Fatalf("missing task deny is not hook specific: %v", result)
	}
}

func TestOrchestrateHookGuardsEditsAndSpawns(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	base := map[string]any{
		"task":       "hook-task",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "hook-task")
	t.Setenv("CODEX_ORCHESTRATOR_PROJECT", project)

	start := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"SessionStart","session_id":"s1"}`)
	if start["active"] != true || start["decision"] != "observe" {
		t.Fatalf("session start: %v", start)
	}
	allowed := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Edit","tool_input":{"file_path":"cmd/lite-skill/main.go"}}`)
	if allowed["decision"] != "allow" {
		t.Fatalf("in-scope edit denied: %v", allowed)
	}
	denied := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Write","tool_input":{"file_path":"docs/other.md"}}`)
	if denied["decision"] != "deny" {
		t.Fatalf("out-of-scope edit allowed: %v", denied)
	}
	hookOutput, ok := denied["hookSpecificOutput"].(map[string]any)
	if !ok || hookOutput["hookEventName"] != "PreToolUse" || hookOutput["permissionDecision"] != "deny" {
		t.Fatalf("hook specific deny missing: %v", denied)
	}
	malformed := mustOrchestrate(t, skillRoot, "hook", `not json`)
	if malformed["decision"] != "deny" {
		t.Fatalf("malformed event did not fail closed: %v", malformed)
	}
	unknownEvent := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"Notification"}`)
	if unknownEvent["decision"] != "deny" {
		t.Fatalf("unknown event did not fail closed: %v", unknownEvent)
	}
	spawn := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Task","tool_input":{"model":"gpt-6-luna","effort":"low","prompt":"secret worker prompt"}}`)
	if spawn["decision"] != "allow" {
		t.Fatalf("assigned spawn denied: %v", spawn)
	}
	rendered, err := json.Marshal(spawn)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rendered, []byte("secret worker prompt")) {
		t.Fatalf("hook receipt leaked a prompt: %s", rendered)
	}
	badSpawn := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Task","tool_input":{"model":"gpt-6-luna","effort":"high"}}`)
	if badSpawn["decision"] != "deny" {
		t.Fatalf("mismatched spawn effort allowed: %v", badSpawn)
	}
	unknownModel := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Task","tool_input":{"model":"gpt-9"}}`)
	if unknownModel["decision"] != "deny" {
		t.Fatalf("unknown spawn model allowed: %v", unknownModel)
	}
	mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"SubagentStart","session_id":"s1"}`)
	mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"SubagentStart","session_id":"s1"}`)
	exhausted := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Task","tool_input":{"model":"gpt-6-luna","effort":"low"}}`)
	if exhausted["decision"] != "deny" {
		t.Fatalf("worker budget exceeded: %v", exhausted)
	}
	mismatch := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"other","tool_name":"Edit","tool_input":{"file_path":"cmd/lite-skill/main.go"}}`)
	if mismatch["decision"] != "deny" {
		t.Fatalf("unbound session allowed: %v", mismatch)
	}
	post := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"Edit","tool_input":{"file_path":"cmd/lite-skill/main.go"}}`)
	if post["decision"] != "observe" {
		t.Fatalf("post tool use: %v", post)
	}
}

func TestOrchestrateHookDeniesToolCallsForPausedTasks(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	base := map[string]any{
		"task":       "paused-task",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	mustOrchestrate(t, skillRoot, "pause", orchestratorJSON(t, base))
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "paused-task")
	t.Setenv("CODEX_ORCHESTRATOR_PROJECT", project)
	result := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Edit","tool_input":{"file_path":"docs/other.md"}}`)
	if result["decision"] != "deny" {
		t.Fatalf("a paused task must deny tool calls: %v", result)
	}
	hookOutput, ok := result["hookSpecificOutput"].(map[string]any)
	if !ok || hookOutput["permissionDecision"] != "deny" {
		t.Fatalf("paused task deny is not hook specific: %v", result)
	}
}

// TestOrchestrateCLIEndToEnd exercises the published command: JSON on
// standard input, one JSON object on standard output, nonzero exit on a
// rejected request.
func TestOrchestrateCLIEndToEnd(t *testing.T) {
	if os.Getenv("LITE_TEST_CHILD") == "1" {
		for index, value := range os.Args {
			if value == "--" {
				os.Args = append([]string{os.Args[0]}, os.Args[index+1:]...)
				main()
				return
			}
		}
		t.Fatal("missing CLI args")
	}
	skillRoot, project := newOrchestratorFixture(t)
	base := t.TempDir()
	home := filepath.Join(base, "home")
	run := func(ok bool, input string, args ...string) string {
		t.Helper()
		command := exec.Command(os.Args[0], append([]string{"-test.run=^TestOrchestrateCLIEndToEnd$", "--"}, args...)...)
		command.Dir = base
		command.Env = []string{"LITE_TEST_CHILD=1", "LITE_SKILL_HOME=" + home, "SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + base, "TMP=" + base, "HOME=" + base}
		command.Stdin = strings.NewReader(input)
		out, err := command.CombinedOutput()
		if (err == nil) != ok {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return string(out)
	}
	out := run(true, `{"kind":"creative","worker":"luna-worker"}`, "orchestrate", skillRoot, "route")
	if !strings.Contains(out, `"gpt-6.2-sol"`) || !strings.Contains(out, `"gpt-6-luna"`) {
		t.Fatalf("route output: %s", out)
	}
	missing := run(false, `{"task":"ghost","project":`+orchestratorQuote(t, project)+`}`, "orchestrate", skillRoot, "status")
	if !strings.Contains(missing, "not found") {
		t.Fatalf("missing task output: %s", missing)
	}
}

func TestOrchestrateResumeRequiresExplicitBinding(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	base := map[string]any{
		"task":       "resume-task",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	mustOrchestrate(t, skillRoot, "pause", orchestratorJSON(t, base))
	for _, field := range []string{"owner", "revision", "action", "project", "scope"} {
		input := map[string]any{}
		for key, value := range base {
			input[key] = value
		}
		delete(input, field)
		if _, err := runOrchestrate(t, skillRoot, "resume", orchestratorJSON(t, input)); err == nil {
			t.Fatalf("resume without %s accepted", field)
		}
	}
	mismatched := mergeOrchestrator(base, map[string]any{"scope": []string{"docs/other.md"}})
	if _, err := runOrchestrate(t, skillRoot, "resume", orchestratorJSON(t, mismatched)); err == nil {
		t.Fatal("resume with a mismatched scope accepted")
	}
	if _, err := runOrchestrate(t, skillRoot, "resume", orchestratorJSON(t, base)); err != nil {
		t.Fatalf("matching resume rejected: %v", err)
	}
}

func TestOrchestrateInspectAssignmentFinishesWithoutChanges(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	base := map[string]any{
		"task":       "inspect-task",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "inspect",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "routine",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "inspect-task")
	t.Setenv("CODEX_ORCHESTRATOR_PROJECT", project)
	edit := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Edit","tool_input":{"file_path":"cmd/lite-skill/main.go"}}`)
	if edit["decision"] != "deny" {
		t.Fatalf("a read-only assignment must deny edits: %v", edit)
	}
	finish := mergeOrchestrator(base, map[string]any{"verified": true, "receipt": "run-1", "evidence": "read-only review"})
	completed := mustOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, finish))
	if completed["status"] != "complete" {
		t.Fatalf("inspect finish: %v", completed)
	}
	mutating := mergeOrchestrator(base, map[string]any{"task": "implement-task", "action": "implement"})
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, mutating))
	empty := mergeOrchestrator(mutating, map[string]any{"verified": true, "receipt": "run-2", "evidence": "no files touched"})
	if _, err := runOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, empty)); err == nil {
		t.Fatal("a mutating assignment finished without a changed file")
	}
}

func TestOrchestrateHookAppliesPatchCommandPaths(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	base := map[string]any{
		"task":       "patch-task",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "patch-task")
	t.Setenv("CODEX_ORCHESTRATOR_PROJECT", project)
	outside := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Update File: docs/other.md\n*** End Patch"}}`)
	if outside["decision"] != "deny" {
		t.Fatalf("out-of-scope patch allowed: %v", outside)
	}
	inside := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Update File: cmd/lite-skill/main.go\n*** End Patch"}}`)
	if inside["decision"] != "allow" {
		t.Fatalf("in-scope patch denied: %v", inside)
	}
}

func TestOrchestrateHookChecksTheAssignedWorker(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	base := map[string]any{
		"task":       "worker-task",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"worker":     "luna-worker",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "worker-task")
	t.Setenv("CODEX_ORCHESTRATOR_PROJECT", project)
	allowed := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"spawn_agent","tool_input":{"model":"gpt-6-luna","reasoning_effort":"low"}}`)
	if allowed["decision"] != "allow" {
		t.Fatalf("assigned worker spawn denied: %v", allowed)
	}
	wrongModel := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"spawn_agent","tool_input":{"model":"gpt-6.2-sol","reasoning_effort":"medium"}}`)
	if wrongModel["decision"] != "deny" {
		t.Fatalf("wrong worker model allowed: %v", wrongModel)
	}
	wrongEffort := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"spawn_agent","tool_input":{"model":"gpt-6-luna","reasoning_effort":"high"}}`)
	if wrongEffort["decision"] != "deny" {
		t.Fatalf("wrong worker effort allowed: %v", wrongEffort)
	}
	missingModel := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"spawn_agent","tool_input":{"reasoning_effort":"low"}}`)
	if missingModel["decision"] != "deny" {
		t.Fatalf("spawn without a model allowed: %v", missingModel)
	}
	claimed := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"spawn_agent","tool_input":{"agent_type":"sol-fixer","model":"gpt-6-luna","reasoning_effort":"low"}}`)
	if claimed["decision"] != "allow" {
		t.Fatalf("a payload agent_type must not select the worker: %v", claimed)
	}
	mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"SubagentStart","session_id":"s1","tool_name":"spawn_agent","tool_input":{"model":"gpt-6-luna","reasoning_effort":"low"}}`)
	duplicate := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"spawn_agent","tool_input":{"model":"gpt-6-luna","reasoning_effort":"low"}}`)
	if duplicate["decision"] != "deny" {
		t.Fatalf("a duplicate worker spawn allowed: %v", duplicate)
	}
}

func TestOrchestrateHookRejectsReplayedApprovals(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	base := map[string]any{
		"task":       "replay-task",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "replay-task")
	t.Setenv("CODEX_ORCHESTRATOR_PROJECT", project)
	call := `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Edit","tool_input":{"file_path":"cmd/lite-skill/main.go"}}`
	first := mustOrchestrate(t, skillRoot, "hook", call)
	if first["decision"] != "allow" {
		t.Fatalf("first call denied: %v", first)
	}
	replay := mustOrchestrate(t, skillRoot, "hook", call)
	if replay["decision"] != "deny" {
		t.Fatalf("replayed call allowed: %v", replay)
	}
	hookOutput, ok := replay["hookSpecificOutput"].(map[string]any)
	if !ok || hookOutput["permissionDecision"] != "deny" {
		t.Fatalf("replay deny is not hook specific: %v", replay)
	}
}

func TestOrchestrateHookDeniesSpawnForPausedTask(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	base := map[string]any{
		"task":       "paused-spawn",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	mustOrchestrate(t, skillRoot, "pause", orchestratorJSON(t, base))
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "paused-spawn")
	t.Setenv("CODEX_ORCHESTRATOR_PROJECT", project)
	result := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"spawn_agent","tool_input":{"model":"gpt-6-luna","reasoning_effort":"low"}}`)
	if result["decision"] != "deny" {
		t.Fatalf("a paused task must deny a spawn: %v", result)
	}
	hookOutput, ok := result["hookSpecificOutput"].(map[string]any)
	if !ok || hookOutput["permissionDecision"] != "deny" {
		t.Fatalf("paused spawn deny is not hook specific: %v", result)
	}
}

func TestOrchestrateRouteAdapterNamesTheTierOnly(t *testing.T) {
	skillRoot, _ := newOrchestratorFixture(t)
	result := mustOrchestrate(t, skillRoot, "route", `{"kind":"routine","worker":"luna-worker","adapter":"offload"}`)
	adapter, ok := result["adapter"].(map[string]any)
	if !ok || adapter["name"] != "offload" || adapter["logical_tier"] != "luna-worker" {
		t.Fatalf("adapter: %v", result["adapter"])
	}
	if adapter["dispatch"] != "none" {
		t.Fatalf("adapter claims a dispatch: %v", adapter)
	}
	plain := mustOrchestrate(t, skillRoot, "route", `{"kind":"routine"}`)
	if _, present := plain["adapter"]; present {
		t.Fatalf("adapter should be absent: %v", plain["adapter"])
	}
	for _, input := range []string{
		`{"kind":"routine","worker":"luna-worker","adapter":"codex"}`,
		`{"kind":"routine","worker":"sol-fixer","adapter":"offload"}`,
		`{"kind":"routine","adapter":"offload"}`,
	} {
		if _, err := runOrchestrate(t, skillRoot, "route", input); err == nil {
			t.Fatalf("adapter request accepted: %s", input)
		}
	}
}

func TestOrchestrateRouteProjectsTokenCounts(t *testing.T) {
	skillRoot, _ := newOrchestratorFixture(t)
	routine := mustOrchestrate(t, skillRoot, "route", `{"kind":"routine","project_tokens":400000,"astra_tokens":1000,"expected_tokens":5000}`)
	projection, ok := routine["projection"].(map[string]any)
	if !ok || projection["counts_complete"] != true {
		t.Fatalf("projection: %v", routine["projection"])
	}
	if projection["astra_share_percent"] != 0.2 || projection["total_tokens"] != float64(405000) || projection["astra_tokens"] != float64(1000) {
		t.Fatalf("routine projection: %v", projection)
	}
	if warning, _ := projection["warning"].(string); warning != "" {
		t.Fatalf("a routine route must not warn: %v", projection)
	}
	if projection["quota_enforced"] != false {
		t.Fatalf("the projection must not enforce a quota: %v", projection)
	}
	frontier := mustOrchestrate(t, skillRoot, "route", `{"kind":"frontier","project_tokens":400000,"astra_tokens":1000,"expected_tokens":5000}`)
	frontierProjection, _ := frontier["projection"].(map[string]any)
	if frontierProjection["astra_share_percent"] != 1.5 || frontierProjection["total_tokens"] != float64(405000) || frontierProjection["astra_tokens"] != float64(6000) {
		t.Fatalf("frontier projection: %v", frontierProjection)
	}
	if warning, _ := frontierProjection["warning"].(string); warning == "" {
		t.Fatalf("an astra share at or above 1%% must warn: %v", frontierProjection)
	}
	astraWorker := mustOrchestrate(t, skillRoot, "route", `{"kind":"routine","worker":"astra-breaker","project_tokens":400000,"astra_tokens":1000,"expected_tokens":5000}`)
	workerProjection, _ := astraWorker["projection"].(map[string]any)
	if workerProjection["astra_share_percent"] != 1.5 || workerProjection["astra_tokens"] != float64(6000) {
		t.Fatalf("astra worker projection: %v", workerProjection)
	}
	both := mustOrchestrate(t, skillRoot, "route", `{"kind":"frontier","worker":"astra-breaker","project_tokens":400000,"astra_tokens":1000,"expected_tokens":5000}`)
	bothProjection, _ := both["projection"].(map[string]any)
	if bothProjection["astra_tokens"] != float64(6000) {
		t.Fatalf("the increment must be counted once: %v", bothProjection)
	}
	partial := mustOrchestrate(t, skillRoot, "route", `{"kind":"routine","project_tokens":1000}`)
	partialProjection, _ := partial["projection"].(map[string]any)
	if partialProjection["counts_complete"] != false {
		t.Fatalf("partial counts must be incomplete: %v", partialProjection)
	}
	if warning, _ := partialProjection["warning"].(string); warning == "" {
		t.Fatalf("unknown counts must warn: %v", partialProjection)
	}
	blank := mustOrchestrate(t, skillRoot, "route", `{"kind":"frontier"}`)
	blankProjection, ok := blank["projection"].(map[string]any)
	if !ok || blankProjection["counts_complete"] != false {
		t.Fatalf("an astra route without counts must be unknown: %v", blank["projection"])
	}
	if warning, _ := blankProjection["warning"].(string); warning == "" {
		t.Fatalf("an astra route without counts must warn: %v", blankProjection)
	}
	if _, present := blankProjection["astra_tokens"]; present {
		t.Fatalf("an unknown count must not be reported as zero: %v", blankProjection)
	}
	plain := mustOrchestrate(t, skillRoot, "route", `{"kind":"routine"}`)
	if _, present := plain["projection"]; present {
		t.Fatalf("projection should be absent without counts: %v", plain["projection"])
	}
	for _, input := range []string{
		`{"kind":"routine","astra_tokens":-1}`,
		`{"kind":"routine","project_tokens":100,"astra_tokens":200}`,
		`{"kind":"routine","project_tokens":90000000000000000000}`,
	} {
		if _, err := runOrchestrate(t, skillRoot, "route", input); err == nil {
			t.Fatalf("an impossible count was accepted: %s", input)
		}
	}
}

func TestOrchestrateCandidateKeepsDigestsAndProposesARoute(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	base := map[string]any{
		"task":       "candidate-task",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "routine",
		"worker":     "luna-worker",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	cause := orchestratorJSON(t, mergeOrchestrator(base, map[string]any{"cause": "compile error"}))
	mustOrchestrate(t, skillRoot, "fail", cause)
	mustOrchestrate(t, skillRoot, "fail", cause)
	mustOrchestrate(t, skillRoot, "resume", orchestratorJSON(t, base))
	finish := mergeOrchestrator(base, map[string]any{
		"verified": true,
		"receipt":  "run-42",
		"evidence": "go test ./... passed",
		"changed":  []string{"cmd/lite-skill/main.go"},
	})
	completed := mustOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, finish))
	candidate, ok := completed["learning_candidate"].(string)
	if !ok || candidate == "" {
		t.Fatalf("candidate path missing: %v", completed)
	}
	data, err := os.ReadFile(candidate)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("run-42")) || bytes.Contains(data, []byte("go test ./... passed")) || bytes.Contains(data, []byte("compile error")) {
		t.Fatalf("candidate kept private text: %s", data)
	}
	var staged map[string]any
	if err := json.Unmarshal(data, &staged); err != nil {
		t.Fatal(err)
	}
	if staged["status"] != "inactive" {
		t.Fatalf("candidate is not inactive: %v", staged)
	}
	for _, field := range []string{"receipt_digest", "evidence_digest", "cause_digest"} {
		if value, _ := staged[field].(string); value == "" {
			t.Fatalf("%s missing: %v", field, staged)
		}
	}
	if staged["proposal_status"] != "proposed" {
		t.Fatalf("proposal status: %v", staged["proposal_status"])
	}
	proposal, ok := staged["proposal"].(map[string]any)
	if !ok || proposal["worker"] != "sol-fixer" || proposal["model"] != "gpt-6.2-sol" || proposal["effort"] != "medium" {
		t.Fatalf("proposal: %v", staged["proposal"])
	}
	other := mergeOrchestrator(base, map[string]any{"task": "plain-task", "worker": ""})
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, other))
	plainFinish := mergeOrchestrator(other, map[string]any{"verified": true, "receipt": "run-43", "evidence": "ok", "changed": []string{"cmd/lite-skill/main.go"}})
	plainCompleted := mustOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, plainFinish))
	plainData, err := os.ReadFile(plainCompleted["learning_candidate"].(string))
	if err != nil {
		t.Fatal(err)
	}
	var plainStaged map[string]any
	if err := json.Unmarshal(plainData, &plainStaged); err != nil {
		t.Fatal(err)
	}
	if plainStaged["proposal_status"] != "not_applicable" {
		t.Fatalf("proposal status without a repeated cause: %v", plainStaged["proposal_status"])
	}
}

func orchestrateStopTask(t *testing.T, skillRoot, project, id, next string) {
	t.Helper()
	base := map[string]any{
		"task":       id,
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"next":       next,
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
}

func TestOrchestrateStopBlocksOnlyOnce(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	orchestrateStopTask(t, skillRoot, project, "stop-task", "run the checks")
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "stop-task")
	t.Setenv("CODEX_ORCHESTRATOR_PROJECT", project)
	first := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"Stop","session_id":"s1"}`)
	if first["decision"] != "block" {
		t.Fatalf("the stop must be blocked: %v", first)
	}
	hookOutput, ok := first["hookSpecificOutput"].(map[string]any)
	if !ok || hookOutput["decision"] != "block" || hookOutput["reason"] == "" {
		t.Fatalf("block output: %v", first)
	}
	second := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"Stop","session_id":"s1"}`)
	if second["decision"] != "observe" {
		t.Fatalf("the stop must be blocked only once: %v", second)
	}
	orchestrateStopTask(t, skillRoot, project, "stop-active", "run the checks")
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "stop-active")
	active := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"Stop","session_id":"s1","stop_hook_active":true}`)
	if active["decision"] != "observe" {
		t.Fatalf("an active stop hook must not block again: %v", active)
	}
	orchestrateStopTask(t, skillRoot, project, "stop-explicit", "run the checks")
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "stop-explicit")
	explicit := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"Stop","session_id":"s1","stop_reason":"user"}`)
	if explicit["decision"] != "observe" {
		t.Fatalf("an explicit stop must not be blocked: %v", explicit)
	}
	orchestrateStopTask(t, skillRoot, project, "stop-done", "")
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "stop-done")
	done := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"Stop","session_id":"s1"}`)
	if done["decision"] != "observe" {
		t.Fatalf("a task without a next step must not block: %v", done)
	}
}

func TestOrchestrateRecoveryHintOnSessionStartAndPreCompact(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	orchestrateStopTask(t, skillRoot, project, "hint-task", "run the checks")
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "hint-task")
	t.Setenv("CODEX_ORCHESTRATOR_PROJECT", project)
	for _, event := range []string{"SessionStart", "PreCompact"} {
		result := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"`+event+`","session_id":"s1"}`)
		hint, ok := result["recovery"].(map[string]any)
		if !ok || hint["task"] != "hint-task" || hint["next"] != "run the checks" {
			t.Fatalf("%s recovery hint: %v", event, result["recovery"])
		}
		if hint["scope_files"] != float64(1) {
			t.Fatalf("%s recovery hint scope: %v", event, hint)
		}
	}
	plain := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"Read","tool_input":{"file_path":"cmd/lite-skill/main.go"}}`)
	if _, present := plain["recovery"]; present {
		t.Fatalf("the recovery hint must not repeat: %v", plain["recovery"])
	}
}

func TestOrchestratePostToolUseRecordsCodesAndScopeBreaches(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	home := useOrchestratorHome(t)
	orchestrateStopTask(t, skillRoot, project, "code-task", "run the checks")
	t.Setenv("CODEX_ORCHESTRATOR_TASK", "code-task")
	t.Setenv("CODEX_ORCHESTRATOR_PROJECT", project)
	result := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"Edit","tool_input":{"file_path":"docs/other.md"},"tool_response":{"exit_code":2,"failure_code":500}}`)
	receipt, ok := result["receipt"].(map[string]any)
	if !ok || receipt["exit_code"] != float64(2) || receipt["failure_code"] != float64(500) {
		t.Fatalf("post tool use receipt: %v", result["receipt"])
	}
	if reason, _ := result["reason"].(string); reason == "" {
		t.Fatalf("an out-of-scope edit must be reported: %v", result)
	}
	start := mustOrchestrate(t, skillRoot, "hook", `{"hook_event_name":"SubagentStart","session_id":"s1","agent_id":"agent-7","tool_input":{"model":"gpt-6-luna","reasoning_effort":"low"}}`)
	agent, _ := start["receipt"].(map[string]any)["agent"].(string)
	if agent == "" || agent == "agent-7" {
		t.Fatalf("the agent id must be kept as a digest: %v", start["receipt"])
	}
	found := false
	filepath.Walk(filepath.Join(home, "orchestrator"), func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".json") {
			return err
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if bytes.Contains(data, []byte("agent-7")) {
			t.Fatalf("the raw agent id was stored: %s", path)
		}
		if strings.Contains(path, "code-task.json") && bytes.Contains(data, []byte(`"out_of_scope_edits": 1`)) {
			found = true
		}
		return nil
	})
	if !found {
		t.Fatal("the out-of-scope edit was not counted")
	}
}

func TestOrchestrateRouteUsesProjectTotals(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	useOrchestratorHome(t)
	base := map[string]any{
		"task":       "usage-task",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	finish := mergeOrchestrator(base, map[string]any{
		"verified": true,
		"receipt":  "run-9",
		"evidence": "verified",
		"changed":  []string{"cmd/lite-skill/main.go"},
		"usage":    map[string]any{"total_tokens": 1000, "astra_tokens": 50},
	})
	completed := mustOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, finish))
	usage, ok := completed["project_usage"].(map[string]any)
	if !ok || usage["total_tokens"] != float64(1000) || usage["astra_tokens"] != float64(50) {
		t.Fatalf("project usage: %v", completed["project_usage"])
	}
	route := mustOrchestrate(t, skillRoot, "route", `{"kind":"routine","project":`+orchestratorQuote(t, project)+`}`)
	projection, ok := route["projection"].(map[string]any)
	if !ok {
		t.Fatalf("projection missing: %v", route)
	}
	if warning, _ := projection["warning"].(string); warning == "" {
		t.Fatalf("the accumulated astra share must warn: %v", projection)
	}
	quiet := mustOrchestrate(t, skillRoot, "route", `{"kind":"routine","project":`+orchestratorQuote(t, project)+`,"project_tokens":100000,"astra_tokens":0,"expected_tokens":100000}`)
	quietProjection, _ := quiet["projection"].(map[string]any)
	if warning, _ := quietProjection["warning"].(string); warning != "" {
		t.Fatalf("a small astra share must not warn: %v", quietProjection)
	}
	if quietProjection["total_tokens"] != float64(200000) {
		t.Fatalf("the ledger and the request baseline must not be summed: %v", quietProjection)
	}
}

// orchestrateTelemetryRecords returns the flat attributes of every local log
// record of the telemetry log.
func orchestrateTelemetryRecords(t *testing.T, home string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "telemetry.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var records []map[string]any
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(line), &payload); err != nil {
			continue
		}
		logs, ok := payload["resourceLogs"].([]any)
		if !ok || len(logs) == 0 {
			continue
		}
		resource, _ := logs[0].(map[string]any)
		scopes, _ := resource["scopeLogs"].([]any)
		if len(scopes) == 0 {
			continue
		}
		scope, _ := scopes[0].(map[string]any)
		entries, _ := scope["logRecords"].([]any)
		if len(entries) == 0 {
			continue
		}
		entry, _ := entries[0].(map[string]any)
		attributes, _ := entry["attributes"].([]any)
		flat := map[string]any{}
		for _, attribute := range attributes {
			item, _ := attribute.(map[string]any)
			key, _ := item["key"].(string)
			key = strings.TrimPrefix(key, "lite_skill.orchestrate.")
			value, _ := item["value"].(map[string]any)
			for _, raw := range value {
				flat[key] = raw
			}
		}
		records = append(records, flat)
	}
	return records
}

// orchestrateNumber reads a recorded counter that may be a JSON number or an
// integer rendered as a string.
func orchestrateNumber(record map[string]any, key string) float64 {
	switch value := record[key].(type) {
	case float64:
		return value
	case string:
		parsed, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return -1
		}
		return parsed
	}
	return -1
}

func TestOrchestrateTelemetryWritesOneBoundedRecord(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	home := useOrchestratorHome(t)
	result := mustOrchestrate(t, skillRoot, "route", `{"kind":"creative","worker":"luna-worker","adapter":"offload"}`)
	if result["action"] != "route" {
		t.Fatalf("route: %v", result)
	}
	records := orchestrateTelemetryRecords(t, home)
	if len(records) != 1 {
		t.Fatalf("expected one record, got %d", len(records))
	}
	record := records[0]
	if record["action"] != "route" || record["status"] != "ok" {
		t.Fatalf("record: %v", record)
	}
	if record["route_kind"] != "creative" {
		t.Fatalf("route kind: %v", record)
	}
	if record["requested_worker"] != "luna-worker" || record["requested_adapter"] != "offload" {
		t.Fatalf("requested fields: %v", record)
	}
	if record["requested_model"] != "gpt-6-luna" || record["requested_effort"] != "low" {
		t.Fatalf("requested worker fields: %v", record)
	}
	if record["recommended_lead_model"] != "gpt-6.2-sol" || record["recommended_lead_effort"] != "high" {
		t.Fatalf("recommended lead fields: %v", record)
	}
	if _, present := record["actual_model"]; present {
		t.Fatalf("a recommendation must never be recorded as actual: %v", record)
	}
	if _, present := record["actual_effort"]; present {
		t.Fatalf("a recommendation must never be recorded as actual: %v", record)
	}
	if record["policy_digest"] == nil || record["policy_digest"] == "" {
		t.Fatalf("policy digest missing: %v", record)
	}
	if record["elapsed_ms"] == nil {
		t.Fatalf("elapsed missing: %v", record)
	}
	data, err := os.ReadFile(filepath.Join(home, "telemetry.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	hexTrace := false
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.Contains(line, "resourceSpans") {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(line), &payload); err != nil {
			t.Fatal(err)
		}
		spans := payload["resourceSpans"].([]any)
		resource := spans[0].(map[string]any)
		scopes := resource["scopeSpans"].([]any)
		scope := scopes[0].(map[string]any)
		entries := scope["spans"].([]any)
		span := entries[0].(map[string]any)
		trace, _ := span["traceId"].(string)
		if _, err := hex.DecodeString(trace); err == nil && len(trace) == 32 {
			hexTrace = true
		}
	}
	if !hexTrace {
		t.Fatal("the trace identifier must be hex")
	}
	for _, secret := range []string{project, skillRoot, "creative", "luna-worker"} {
		if strings.Contains(string(data), secret) && secret != "creative" && secret != "luna-worker" {
			t.Fatalf("the record leaked %q", secret)
		}
	}
}

func TestOrchestrateTelemetryCanBeDisabled(t *testing.T) {
	skillRoot, _ := newOrchestratorFixture(t)
	home := useOrchestratorHome(t)
	t.Setenv("CODEX_ORCHESTRATOR_TELEMETRY", "off")
	mustOrchestrate(t, skillRoot, "route", `{"kind":"routine"}`)
	if records := orchestrateTelemetryRecords(t, home); len(records) != 0 {
		t.Fatalf("records written while disabled: %v", records)
	}
	t.Setenv("CODEX_ORCHESTRATOR_TELEMETRY", "on")
	mustOrchestrate(t, skillRoot, "route", `{"kind":"routine"}`)
	if records := orchestrateTelemetryRecords(t, home); len(records) != 1 {
		t.Fatalf("records after enabling: %v", records)
	}
}

func TestOrchestrateTelemetryRecordsMetricsAndErrors(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	home := useOrchestratorHome(t)
	base := map[string]any{
		"task":       "metric-task",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	finish := mergeOrchestrator(base, map[string]any{
		"verified": true,
		"receipt":  "run-77",
		"evidence": "go test ./... passed",
		"changed":  []string{"cmd/lite-skill/main.go"},
		"metrics": map[string]any{
			"actual_model":        "gpt-6.2-sol",
			"actual_effort":       "high",
			"session_reused":      true,
			"input_tokens":        1200,
			"cached_input_tokens": 800,
			"output_tokens":       300,
			"billed_usd":          0.25,
			"estimated_usd":       0.2,
		},
	})
	mustOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, finish))
	records := orchestrateTelemetryRecords(t, home)
	if len(records) != 2 {
		t.Fatalf("expected one record per action, got %d", len(records))
	}
	record := records[1]
	if record["action"] != "finish" || record["outcome"] != "complete" || record["verified"] != true {
		t.Fatalf("finish record: %v", record)
	}
	if orchestrateNumber(record, "input_tokens") != 1200 || orchestrateNumber(record, "cached_input_tokens") != 800 || orchestrateNumber(record, "output_tokens") != 300 {
		t.Fatalf("counters: %v", record)
	}
	if orchestrateNumber(record, "billed_usd") != 0.25 || orchestrateNumber(record, "estimated_usd") != 0.2 {
		t.Fatalf("amounts: %v", record)
	}
	if record["session_reused"] != true {
		t.Fatalf("session reuse: %v", record)
	}
	if record["actual_model"] != "gpt-6.2-sol" || record["actual_effort"] != "high" {
		t.Fatalf("actual model: %v", record)
	}
	if _, present := record["scope_count"]; !present {
		t.Fatalf("scope count missing: %v", record)
	}
	data, err := os.ReadFile(filepath.Join(home, "telemetry.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"run-77", "go test ./... passed", project, "metric-task"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("the record leaked %q", secret)
		}
	}
	invalid := mergeOrchestrator(base, map[string]any{
		"task":    "metric-task-2",
		"metrics": map[string]any{"input_tokens": -5},
	})
	invalid["metrics"].(map[string]any)["output_tokens"] = 0
	if _, err := runOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, invalid)); err == nil {
		t.Fatal("a negative counter was accepted")
	}
	records = orchestrateTelemetryRecords(t, home)
	if len(records) != 3 {
		t.Fatalf("an error must still record one line: %d", len(records))
	}
	if records[2]["status"] != "error" || records[2]["outcome"] != "failed" {
		t.Fatalf("error record: %v", records[2])
	}
}

func TestOrchestrateTelemetryOmitsRawIdentifiersOnFailure(t *testing.T) {
	skillRoot, _ := newOrchestratorFixture(t)
	home := useOrchestratorHome(t)
	if _, err := runOrchestrate(t, skillRoot, "route", `{"kind":"routine","worker":"secret-worker"}`); err == nil {
		t.Fatal("an unknown worker was accepted")
	}
	records := orchestrateTelemetryRecords(t, home)
	if len(records) != 1 {
		t.Fatalf("records: %d", len(records))
	}
	record := records[0]
	if record["status"] != "error" || record["outcome"] != "failed" {
		t.Fatalf("record: %v", record)
	}
	for _, key := range []string{"requested_worker", "route_kind", "requested_model", "requested_effort", "requested_adapter", "actual_model"} {
		if _, present := record[key]; present {
			t.Fatalf("%s must be absent on a failed action: %v", key, record)
		}
	}
	data, err := os.ReadFile(filepath.Join(home, "telemetry.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "secret-worker") {
		t.Fatal("the record leaked the input worker")
	}
}

func TestOrchestrateTelemetrySeparatesUnknownAndFalseReuse(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	home := useOrchestratorHome(t)
	finish := func(id string, metrics map[string]any) {
		base := map[string]any{
			"task":       id,
			"owner":      "lead",
			"revision":   "r1",
			"action":     "implement",
			"project":    project,
			"scope":      []string{"cmd/lite-skill/main.go"},
			"kind":       "creative",
			"authorized": true,
		}
		mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
		payload := mergeOrchestrator(base, map[string]any{
			"verified": true,
			"receipt":  "run-" + id,
			"evidence": "verified",
			"changed":  []string{"cmd/lite-skill/main.go"},
		})
		if metrics != nil {
			payload["metrics"] = metrics
		}
		mustOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, payload))
	}
	finish("reuse-unknown", nil)
	finish("reuse-false", map[string]any{"session_reused": false})
	records := orchestrateTelemetryRecords(t, home)
	if len(records) != 4 {
		t.Fatalf("expected two records per task, got %d", len(records))
	}
	unknown := records[1]
	if _, present := unknown["session_reused"]; present {
		t.Fatalf("an unknown reuse must be omitted: %v", unknown)
	}
	explicit := records[3]
	if value, present := explicit["session_reused"]; !present || value != false {
		t.Fatalf("an explicit false reuse must be recorded: %v", explicit)
	}
}

func TestOrchestrateTelemetryJoinsRouteAndLifecycle(t *testing.T) {
	skillRoot, project := newOrchestratorFixture(t)
	home := useOrchestratorHome(t)
	other := filepath.Join(t.TempDir(), "other-project")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	base := map[string]any{
		"task":       "join-task",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"worker":     "luna-worker",
		"authorized": true,
	}
	mustOrchestrate(t, skillRoot, "route", `{"kind":"creative","worker":"luna-worker","task":"join-task","project":`+orchestratorQuote(t, project)+`}`)
	mustOrchestrate(t, skillRoot, "begin", orchestratorJSON(t, base))
	finish := mergeOrchestrator(base, map[string]any{
		"verified": true,
		"receipt":  "run-1",
		"evidence": "verified",
		"changed":  []string{"cmd/lite-skill/main.go"},
	})
	mustOrchestrate(t, skillRoot, "finish", orchestratorJSON(t, finish))
	records := orchestrateTelemetryRecords(t, home)
	if len(records) != 3 {
		t.Fatalf("records: %d", len(records))
	}
	route, begun, finished := records[0], records[1], records[2]
	if route["project_scope"] == nil || route["task_scope"] == nil {
		t.Fatalf("the route must carry the scope digests: %v", route)
	}
	if route["project_scope"] != begun["project_scope"] || route["task_scope"] != begun["task_scope"] {
		t.Fatalf("the route and the task must join: %v vs %v", route, begun)
	}
	if begun["task_scope"] != finished["task_scope"] || begun["project_scope"] != finished["project_scope"] {
		t.Fatalf("the lifecycle must join: %v vs %v", begun, finished)
	}
	if finished["route_kind"] != "creative" || finished["requested_worker"] != "luna-worker" {
		t.Fatalf("the lifecycle must carry the kind and the worker: %v", finished)
	}
	if _, present := route["actual_model"]; present {
		t.Fatalf("a route must not record an actual model: %v", route)
	}
	mustOrchestrate(t, skillRoot, "route", `{"kind":"routine","task":"join-task","project":`+orchestratorQuote(t, other)+`}`)
	latest := orchestrateTelemetryRecords(t, home)
	foreign := latest[len(latest)-1]
	if foreign["task_scope"] == route["task_scope"] {
		t.Fatalf("the task digest must be scoped by project: %v", foreign)
	}
	data, err := os.ReadFile(filepath.Join(home, "telemetry.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "join-task") || strings.Contains(string(data), project) {
		t.Fatal("the record leaked a raw identifier")
	}
}

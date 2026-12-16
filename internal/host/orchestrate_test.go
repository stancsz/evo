package host

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const orchestratorPolicyBody = `{"version":1,"max_workers":2,"leads":{"routine":{"model":"gpt-6.1-terra","effort":"low"},"complex":{"model":"gpt-6.2-sol","effort":"low"},"planning":{"model":"gpt-6.2-sol","effort":"medium"},"creative":{"model":"gpt-6.2-sol","effort":"high"},"frontier":{"model":"gpt-6.3-astra","effort":"high"}},"workers":{"luna-worker":{"model":"gpt-6-luna","effort":"low"},"terra-specialist":{"model":"gpt-6.1-terra","effort":"low"},"sol-fixer":{"model":"gpt-6.2-sol","effort":"medium"},"astra-breaker":{"model":"gpt-6.3-astra","effort":"high"}}}`

// newOrchestratorSkill builds a skill folder whose policy file is hash-locked
// by the manifest, plus a project directory to work in.
func newOrchestratorSkill(t *testing.T, policy string, lockPolicy bool) (string, string) {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "codex-orchestrator")
	project := filepath.Join(base, "project")
	for _, dir := range []string{root, project} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	skill := "# codex-orchestrator\n"
	writeTestFile(t, root, "SKILL.md", skill)
	writeTestFile(t, root, "policy.json", policy)
	skillSum := sha256.Sum256([]byte(skill))
	policySum := sha256.Sum256([]byte(policy))
	preflight := "  required_files: [SKILL.md]\n  sha256:\n    SKILL.md: " + hex.EncodeToString(skillSum[:]) + "\n"
	if lockPolicy {
		preflight = "  required_files: [SKILL.md, policy.json]\n  sha256:\n    SKILL.md: " + hex.EncodeToString(skillSum[:]) + "\n    policy.json: " + hex.EncodeToString(policySum[:]) + "\n"
	}
	completion := "  required_files: [SKILL.md]\n  sha256:\n    SKILL.md: " + hex.EncodeToString(skillSum[:]) + "\n"
	manifest := "version: 1\n" +
		"name: codex-orchestrator\n" +
		"files:\n  - SKILL.md\n  - policy.json\n" +
		"preflight:\n" + preflight +
		"completion:\n" + completion
	writeTestFile(t, root, "lite-skill.yaml", manifest)
	return root, project
}

func orchestratorTaskInput(project string) []byte {
	payload := map[string]any{
		"task":       "kernel-task",
		"owner":      "lead",
		"revision":   "r1",
		"action":     "implement",
		"project":    project,
		"scope":      []string{"cmd/lite-skill/main.go"},
		"kind":       "creative",
		"authorized": true,
	}
	data, _ := json.Marshal(payload)
	return data
}

func TestOrchestratorRequiresHashLockedPolicy(t *testing.T) {
	root, _ := newOrchestratorSkill(t, orchestratorPolicyBody, false)
	_, err := loadOrchestratorPolicy(root)
	if err == nil || !strings.Contains(err.Error(), "not hash-locked") {
		t.Fatalf("expected an unlocked policy error, got %v", err)
	}
}

func TestOrchestratorRejectsPolicyDrift(t *testing.T) {
	drifted := strings.Replace(orchestratorPolicyBody, `"creative":{"model":"gpt-6.2-sol","effort":"high"}`, `"creative":{"model":"gpt-6.2-sol","effort":"medium"}`, 1)
	root, _ := newOrchestratorSkill(t, drifted, true)
	_, err := loadOrchestratorPolicy(root)
	if err == nil || !strings.Contains(err.Error(), "must use model") {
		t.Fatalf("expected a policy drift error, got %v", err)
	}
}

func TestOrchestratorRejectsTamperedPolicy(t *testing.T) {
	root, _ := newOrchestratorSkill(t, orchestratorPolicyBody, true)
	writeTestFile(t, root, "policy.json", strings.Replace(orchestratorPolicyBody, `"max_workers":2`, `"max_workers":4`, 1))
	_, err := loadOrchestratorPolicy(root)
	if err == nil || !strings.Contains(err.Error(), "hash") {
		t.Fatalf("expected a hash error, got %v", err)
	}
}

func TestOrchestratorAmbiguousFailureDoesNotEscalate(t *testing.T) {
	root, project := newOrchestratorSkill(t, orchestratorPolicyBody, true)
	home := t.TempDir()
	env := OrchestratorEnv{Home: home}
	if _, err := Orchestrate(root, "begin", orchestratorTaskInput(project), env); err != nil {
		t.Fatal(err)
	}
	failure := []byte(`{"task":"kernel-task","owner":"lead","project":` + strconvQuote(project) + `,"cause":"worker transport timeout"}`)
	result, err := Orchestrate(root, "fail", failure, env)
	if err != nil {
		t.Fatal(err)
	}
	lifecycle, ok := result.(OrchestratorLifecycleResult)
	if !ok {
		t.Fatalf("unexpected result type %T", result)
	}
	if lifecycle.Status != "active" || lifecycle.ConsecutiveFailures != 0 || lifecycle.TotalFailures != 0 {
		t.Fatalf("ambiguous failure changed state: %+v", lifecycle)
	}
	if !lifecycle.Ambiguous {
		t.Fatalf("ambiguous failure not reported: %+v", lifecycle)
	}
	if lifecycle.Escalation != "none" {
		t.Fatalf("ambiguous failure escalated: %+v", lifecycle)
	}
}

func TestOrchestratorRejectsUnsafeTaskID(t *testing.T) {
	root, project := newOrchestratorSkill(t, orchestratorPolicyBody, true)
	env := OrchestratorEnv{Home: t.TempDir()}
	payload := strings.Replace(string(orchestratorTaskInput(project)), "kernel-task", "../escape", 1)
	if _, err := Orchestrate(root, "begin", []byte(payload), env); err == nil {
		t.Fatal("unsafe task ID accepted")
	}
}

func TestOrchestratorSerializesConcurrentBegin(t *testing.T) {
	root, project := newOrchestratorSkill(t, orchestratorPolicyBody, true)
	env := OrchestratorEnv{Home: t.TempDir()}
	input := orchestratorTaskInput(project)
	var wait sync.WaitGroup
	var mutex sync.Mutex
	successes := 0
	for index := 0; index < 4; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if _, err := Orchestrate(root, "begin", input, env); err == nil {
				mutex.Lock()
				successes++
				mutex.Unlock()
			}
		}()
	}
	wait.Wait()
	if successes != 1 {
		t.Fatalf("expected one begin to win, got %d", successes)
	}
}

func TestOrchestratorKeepsStateInPrivateHome(t *testing.T) {
	root, project := newOrchestratorSkill(t, orchestratorPolicyBody, true)
	home := t.TempDir()
	env := OrchestratorEnv{Home: home}
	if _, err := Orchestrate(root, "begin", orchestratorTaskInput(project), env); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(project)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("project gained files: %v", entries)
	}
	found := false
	filepath.Walk(filepath.Join(home, "orchestrator"), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasSuffix(path, "kernel-task.json") {
			found = true
		}
		return nil
	})
	if !found {
		t.Fatal("task state is not stored under the private home")
	}
}

func strconvQuote(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func TestOrchestratorUsageIsIdempotentPerTask(t *testing.T) {
	root, project := newOrchestratorSkill(t, orchestratorPolicyBody, true)
	home := t.TempDir()
	env := OrchestratorEnv{Home: home}
	if _, err := Orchestrate(root, "begin", orchestratorTaskInput(project), env); err != nil {
		t.Fatal(err)
	}
	finish := []byte(`{"task":"kernel-task","owner":"lead","revision":"r1","action":"implement","project":` + strconvQuote(project) + `,"scope":["cmd/lite-skill/main.go"],"verified":true,"receipt":"run-1","evidence":"ok","changed":["cmd/lite-skill/main.go"],"usage":{"total_tokens":100,"astra_tokens":5}}`)
	result, err := Orchestrate(root, "finish", finish, env)
	if err != nil {
		t.Fatal(err)
	}
	lifecycle, ok := result.(OrchestratorLifecycleResult)
	if !ok || lifecycle.ProjectUsage == nil {
		t.Fatalf("project usage missing: %+v", result)
	}
	if lifecycle.ProjectUsage.TotalTokens != 100 || lifecycle.ProjectUsage.AstraTokens != 5 {
		t.Fatalf("project usage: %+v", lifecycle.ProjectUsage)
	}
	repeated, err := applyOrchestratorUsage(env, project, "kernel-task", OrchestratorUsage{TotalTokens: 100, AstraTokens: 5})
	if err != nil {
		t.Fatal(err)
	}
	if repeated.TotalTokens != 100 || repeated.AstraTokens != 5 {
		t.Fatalf("the same receipt was counted twice: %+v", repeated)
	}
	other, err := applyOrchestratorUsage(env, project, "other-task", OrchestratorUsage{TotalTokens: 40, AstraTokens: 1})
	if err != nil {
		t.Fatal(err)
	}
	if other.TotalTokens != 140 || other.AstraTokens != 6 {
		t.Fatalf("totals across tasks: %+v", other)
	}
}

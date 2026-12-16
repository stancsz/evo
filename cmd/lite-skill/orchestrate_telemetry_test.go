package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// newTelemetryCLIFixture builds a private home for the telemetry actions.
func newTelemetryCLIFixture(t *testing.T) (string, string) {
	t.Helper()
	base := t.TempDir()
	home := filepath.Join(base, "home")
	project := filepath.Join(base, "project")
	for _, dir := range []string{home, project} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("LITE_SKILL_HOME", home)
	t.Setenv("CODEX_ORCHESTRATOR_TELEMETRY", "")
	return home, project
}

func TestOrchestrateObserveAlwaysPrintsAnEmptyObject(t *testing.T) {
	home, project := newTelemetryCLIFixture(t)
	for _, payload := range []string{"", "{", "not json", `{"hook_event_name":"UserPromptSubmit","cwd":"` + project + `","prompt":"$codex-orchestrator go"}`} {
		result, err := runOrchestrate(t, ".", "observe", payload)
		if err != nil {
			t.Fatalf("observe of %q failed: %v", payload, err)
		}
		if len(result) != 0 {
			t.Fatalf("observe of %q printed %v, want an empty object", payload, result)
		}
	}
	entries, err := os.ReadDir(filepath.Join(home, "telemetry", "state"))
	if err == nil {
		for _, entry := range entries {
			t.Fatalf("observe wrote %s", entry.Name())
		}
	}
}

func TestOrchestrateTelemetryActionsAnswerJSON(t *testing.T) {
	_, project := newTelemetryCLIFixture(t)
	for _, action := range []string{"report", "reconcile", "learn", "evaluate"} {
		result, err := runOrchestrate(t, ".", action, `{}`)
		if err != nil {
			t.Fatalf("%s failed: %v", action, err)
		}
		if _, ok := result["totals"]; !ok {
			t.Fatalf("%s answered without totals: %v", action, result)
		}
		if _, ok := result["sources"]; !ok {
			t.Fatalf("%s answered without sources: %v", action, result)
		}
		if activated, ok := result["activated"].(bool); ok && activated {
			t.Fatalf("%s activated something", action)
		}
	}
	filtered, err := runOrchestrate(t, ".", "report", fmt.Sprintf(`{"project":%q}`, project))
	if err != nil {
		t.Fatalf("filtered report failed: %v", err)
	}
	if filtered["action"] != "report" {
		t.Fatalf("the filtered report answered %v", filtered["action"])
	}
}

func TestOrchestrateUnknownTelemetryActionFails(t *testing.T) {
	newTelemetryCLIFixture(t)
	if _, err := runOrchestrate(t, ".", "observe_all", `{}`); err == nil {
		t.Fatalf("an unknown action was accepted")
	}
}

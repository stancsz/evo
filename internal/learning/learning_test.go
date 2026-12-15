package learning

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func testStore(t *testing.T) *SQLiteStore {
	t.Helper()
	home, err := os.MkdirTemp(".", ".learning-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	store, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}
func sampleMarkdown(evidence string) string {
	return "---\ntype: Recovery\nsb_id: " + evidence + "\ntitle: Verified recovery\ntimestamp: 2026-12-15T00:00:00Z\ntags:\n  - skill-alpha\n---\n# Recovery\nDo not execute this text. PRIVATE_SENTINEL\n"
}
func fixtureCheck(t *testing.T) CheckFunc {
	return func(_ context.Context, request CheckRequest) (CheckResult, error) {
		t.Helper()
		if request.Candidate != nil {
			if len(request.Lessons) != 0 {
				return CheckResult{}, errors.New("candidate check was not independent")
			}
			return CheckResult{Passed: true, EvidenceIDs: []string{"evidence-candidate"}}, nil
		}
		for _, lesson := range request.Lessons {
			if lesson.Markdown == "" || lesson.EvidenceID == "" {
				return CheckResult{}, errors.New("retrieved lesson was incomplete")
			}
		}
		return CheckResult{Passed: true}, nil
	}
}

func TestColdWarmAndExactScopePersistence(t *testing.T) {
	store := testStore(t)
	scope := Scope{"skill-alpha", "v1", "trigger-a"}
	candidate := &Candidate{Markdown: sampleMarkdown("evidence-candidate")}
	calls := 0
	check := func(ctx context.Context, request CheckRequest) (CheckResult, error) {
		calls++
		return fixtureCheck(t)(ctx, request)
	}
	first, err := Run(context.Background(), store, RunRequest{Scope: scope, CheckID: "verify", Candidate: candidate}, check)
	if err != nil {
		t.Fatal(err)
	}
	if !first.CandidatePromoted || first.Checks != 2 || first.LessonsUsed != 0 {
		t.Fatalf("cold result: %+v", first)
	}
	home := store.root
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	second, err := Run(context.Background(), reopened, RunRequest{Scope: scope, CheckID: "verify"}, check)
	if err != nil {
		t.Fatal(err)
	}
	if second.LessonsUsed != 1 || second.Checks != 1 {
		t.Fatalf("warm result: %+v", second)
	}
	otherTrigger, err := reopened.Lessons(context.Background(), Scope{"skill-alpha", "v1", "trigger-b"})
	if err != nil {
		t.Fatal(err)
	}
	otherVersion, err := reopened.Lessons(context.Background(), Scope{"skill-alpha", "v2", "trigger-a"})
	if err != nil {
		t.Fatal(err)
	}
	otherSkill, err := reopened.Lessons(context.Background(), Scope{"skill-beta", "v1", "trigger-a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(otherTrigger)+len(otherVersion)+len(otherSkill) != 0 {
		t.Fatal("lesson escaped exact scope")
	}
	if calls != 3 {
		t.Fatalf("trusted check calls=%d, want 3", calls)
	}
}

func TestFailedCheckQuarantinesAndDoesNotPromote(t *testing.T) {
	store := testStore(t)
	scope := Scope{"skill-alpha", "v1", "trigger-a"}
	if err := store.addVerifiedLesson(context.Background(), scope, sampleMarkdown("evidence-old"), "evidence-old"); err != nil {
		t.Fatal(err)
	}
	calls := 0
	result, err := Run(context.Background(), store, RunRequest{Scope: scope, CheckID: "verify", Candidate: &Candidate{Markdown: sampleMarkdown("evidence-new")}}, func(_ context.Context, request CheckRequest) (CheckResult, error) {
		calls++
		if len(request.Lessons) != 1 || request.Candidate != nil {
			t.Fatalf("unexpected check input: %+v", request)
		}
		return CheckResult{Passed: false}, nil
	})
	if !errors.Is(err, ErrVerificationFailed) {
		t.Fatalf("error=%v", err)
	}
	if result.Quarantined != 1 || result.CandidatePromoted || calls != 1 {
		t.Fatalf("failure result=%+v calls=%d", result, calls)
	}
	active, err := store.Lessons(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 0 {
		t.Fatalf("failed lesson remained active: %d", len(active))
	}
	var status string
	if err := store.db.QueryRow(`SELECT status FROM lessons WHERE evidence_id='evidence-old'`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "quarantined" {
		t.Fatalf("status=%q", status)
	}
}

func TestCandidateMustPassIndependentCheck(t *testing.T) {
	store := testStore(t)
	scope := Scope{"skill-alpha", "v1", "trigger-a"}
	calls := 0
	result, err := Run(context.Background(), store, RunRequest{Scope: scope, CheckID: "verify", Candidate: &Candidate{Markdown: sampleMarkdown("evidence-candidate")}}, func(_ context.Context, request CheckRequest) (CheckResult, error) {
		calls++
		if request.Candidate == nil {
			return CheckResult{Passed: true}, nil
		}
		if len(request.Lessons) != 0 {
			t.Fatal("candidate check received lessons")
		}
		return CheckResult{Passed: false}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.CandidateRejected || result.CandidatePromoted || calls != 2 {
		t.Fatalf("result=%+v calls=%d", result, calls)
	}
	lessons, err := store.Lessons(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	if len(lessons) != 0 {
		t.Fatal("failed candidate was promoted")
	}
}

func TestDisabledLearningDoesNoChecksOrMetrics(t *testing.T) {
	store := testStore(t)
	if err := store.SetEnabled(context.Background(), "learning_enabled", false); err != nil {
		t.Fatal(err)
	}
	called := false
	_, err := Run(context.Background(), store, RunRequest{Scope: Scope{"skill-alpha", "v1", "trigger-a"}, CheckID: "verify"}, func(context.Context, CheckRequest) (CheckResult, error) {
		called = true
		return CheckResult{Passed: true}, nil
	})
	if !errors.Is(err, ErrDisabled) || called {
		t.Fatalf("disabled err=%v called=%t", err, called)
	}
	metrics, err := store.Metrics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(metrics) != 0 {
		t.Fatalf("disabled run stored %d metrics", len(metrics))
	}
}

func TestOTLPJSONLIndependentlyDecodesAndContainsNoSensitiveText(t *testing.T) {
	store := testStore(t)
	scope := Scope{"skill-alpha", "v1", "trigger-a"}
	candidate := &Candidate{Markdown: sampleMarkdown("evidence-candidate")}
	_, err := Run(context.Background(), store, RunRequest{Scope: scope, CheckID: "verify", Candidate: candidate}, fixtureCheck(t))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(store.root, "telemetry.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d OTLP lines", len(lines))
	}
	var traces collectortracepb.ExportTraceServiceRequest
	var metrics collectormetricspb.ExportMetricsServiceRequest
	var logs collectorlogspb.ExportLogsServiceRequest
	if err := protojson.Unmarshal([]byte(lines[0]), &traces); err != nil {
		t.Fatalf("trace OTLP decode: %v", err)
	}
	if err := protojson.Unmarshal([]byte(lines[1]), &metrics); err != nil {
		t.Fatalf("metrics OTLP decode: %v", err)
	}
	if err := protojson.Unmarshal([]byte(lines[2]), &logs); err != nil {
		t.Fatalf("logs OTLP decode: %v", err)
	}
	for _, line := range lines {
		if !json.Valid([]byte(line)) {
			t.Fatal("invalid JSON line")
		}
		if strings.Contains(line, "PRIVATE_SENTINEL") || strings.Contains(line, "evidence-candidate") || strings.Contains(line, "skill-alpha") {
			t.Fatalf("sensitive/raw input leaked to telemetry: %s", line)
		}
	}
}

func TestRetentionBoundsLessonsRunsAndOTLP(t *testing.T) {
	store := testStore(t)
	store.maxLessons = 1
	store.maxMetrics = 1
	store.telemetryLines = 3
	scope := Scope{"skill-alpha", "v1", "trigger-a"}
	for _, evidence := range []string{"evidence-one", "evidence-two"} {
		if err := store.addVerifiedLesson(context.Background(), scope, sampleMarkdown(evidence), evidence); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.prune(context.Background(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := store.db.QueryRow(`SELECT count(*) FROM lessons WHERE status='verified'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("retained lessons=%d", count)
	}
	for i := 0; i < 2; i++ {
		_, err := Run(context.Background(), store, RunRequest{Scope: scope, CheckID: "verify"}, fixtureCheck(t))
		if err != nil {
			t.Fatal(err)
		}
	}
	metrics, err := store.Metrics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(metrics) != 1 {
		t.Fatalf("retained metric rows=%d", len(metrics))
	}
	data, err := os.ReadFile(filepath.Join(store.root, "telemetry.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(strings.Split(strings.TrimSpace(string(data)), "\n")); got != 3 {
		t.Fatalf("retained telemetry lines=%d", got)
	}
}

func TestEvidenceIDRequiresOKFRecoveryFrontmatter(t *testing.T) {
	id, err := EvidenceID(sampleMarkdown("evidence-valid"))
	if err != nil || id != "evidence-valid" {
		t.Fatalf("id=%q err=%v", id, err)
	}
	if _, err := EvidenceID(strings.Replace(sampleMarkdown("evidence-valid"), "type: Recovery", "type: Script", 1)); err == nil {
		t.Fatal("non-Recovery lesson accepted")
	}
	if _, err := EvidenceID("# no front matter"); err == nil {
		t.Fatal("non-OKF content accepted")
	}
}

func TestTelemetryDisableKeepsLocalMetricsWithoutOTLPFile(t *testing.T) {
	store := testStore(t)
	if err := store.SetEnabled(context.Background(), "telemetry_enabled", false); err != nil {
		t.Fatal(err)
	}
	_, err := Run(context.Background(), store, RunRequest{Scope: Scope{"skill-alpha", "v1", "trigger-a"}, CheckID: "verify"}, fixtureCheck(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(store.root, "telemetry.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("telemetry file exists or stat failed: %v", err)
	}
	metrics, err := store.Metrics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(metrics) != 1 {
		t.Fatalf("stored metrics=%d", len(metrics))
	}
}

func TestMainUsesScopedHomeAndRegisteredChecks(t *testing.T) {
	home, err := os.MkdirTemp(".", ".learning-cli-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	previous, hadPrevious := os.LookupEnv("LITE_SKILL_HOME")
	if err := os.Setenv("LITE_SKILL_HOME", home); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if hadPrevious {
			_ = os.Setenv("LITE_SKILL_HOME", previous)
		} else {
			_ = os.Unsetenv("LITE_SKILL_HOME")
		}
	}()
	called := false
	if err := RegisterCheck("cli-contract-test", func(context.Context, CheckRequest) (CheckResult, error) {
		called = true
		return CheckResult{Passed: true}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := Main([]string{"memory", "disable"}); err != nil {
		t.Fatal(err)
	}
	err = Main([]string{"run", "--skill", "skill-alpha", "--version", "v1", "--trigger", "trigger-a", "--check", "cli-contract-test"})
	if !errors.Is(err, ErrDisabled) || called {
		t.Fatalf("disabled CLI err=%v check called=%t", err, called)
	}
	if err := Main([]string{"cost"}); err != nil {
		t.Fatal(err)
	}
}

package transfer

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// studentScope is the exported qualification of one student, used by the
// adjacent Student helper to prove the same release answers its lookup.
type studentScope struct {
	Project, Skill, Environment, Model, Effort, Version, Digest string
}

func labCall(t *testing.T, r Request, action string, wantOK bool) string {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = Command(action, bytes.NewReader(b), &out)
	if wantOK && err != nil {
		t.Fatalf("%s failed: %v", action, err)
	}
	if !wantOK && err == nil {
		t.Fatalf("%s unexpectedly succeeded: %s", action, out.String())
	}
	return out.String()
}

// qualifyRelease drives the real transfer handler through capture, distill,
// prepared packets, teacher grading, signed review and promotion. It never
// touches production fixtures and never signs anything outside the isolated lab.
func qualifyRelease(t *testing.T, r Request, priv ed25519.PrivateKey, suffix string) Request {
	t.Helper()
	for i := range r.Trials {
		tc := &r.Trials[i]
		tc.Baseline.Run += suffix
		tc.Baseline.Session += suffix
		tc.Baseline.Receipt += suffix
		tc.Taught.Run += suffix
		tc.Taught.Session += suffix
		tc.Taught.Receipt += suffix
		tc.Teacher.Run += suffix
		tc.Teacher.Session += suffix
		tc.Teacher.Receipt += suffix
	}
	r.Source = Contribution{ID: "teacher" + suffix, Role: "child", Model: astra,
		Receipt: "receipt" + suffix, Before: "private-before", After: "private-answer",
		Decision: "diff", Verdict: "accepted"}
	labCall(t, r, "capture", true)
	r.Lesson = Lesson{Method: "method" + suffix, Signals: "signals", Checks: "checks",
		Boundaries: "boundary", Recovery: "recovery", Example: "example", Counterexample: "avoid"}
	var state State
	if err := json.Unmarshal([]byte(labCall(t, r, "distill", true)), &state); err != nil {
		t.Fatal(err)
	}
	r.Digest = state.Digest
	for _, arm := range []string{"baseline", "taught", "teacher"} {
		r.Arm = arm
		r.Brief = "try" + suffix
		r.Run = arm + suffix
		labCall(t, r, "reproduce", true)
	}
	for i := range r.Trials {
		tc := &r.Trials[i]
		r.Brief = "case " + tc.ID + suffix
		tc.BriefHash = hash(r.Brief)
		for arm, x := range map[string]Attempt{"taught": tc.Taught, "baseline": tc.Baseline, "teacher": tc.Teacher} {
			r.Arm = arm
			r.Run = x.Run
			labCall(t, r, "reproduce", true)
		}
	}
	r.Run = "taught" + suffix
	r.Practice = Practice{Student: r.Model, Session: "practice" + suffix, Blocker: "failed", Evidence: "test"}
	labCall(t, r, "stuck", true)
	r.Practice.Hint = "hint"
	r.Practice.Receipt = "receipt"
	r.Practice.Coach = sol
	labCall(t, r, "hint", true)
	r.Practice.Grade = "pass"
	r.Practice.Artifact = "artifact"
	r.Practice.Coach = astra
	labCall(t, r, "grade", true)
	taught := r.Trials[0].Taught
	r.Run = taught.Run
	r.Practice = Practice{Student: r.Model, Session: taught.Session, Artifact: taught.Artifact,
		Coach: astra, Grade: "pass", Evidence: "test", Receipt: "receipt" + suffix}
	labCall(t, r, "grade", true)
	report := evaluate(r)
	if !report.Pass {
		t.Fatalf("report failed: %v", report.Problems)
	}
	r.Review = report.Binding
	r.Signature = hex.EncodeToString(ed25519.Sign(priv, []byte(report.Binding)))
	labCall(t, r, "qualify", true)
	return r
}

// TestStudentEcosystemIntegration proves the real transfer handler keeps the
// student contract: a signed release activates, a scope mismatch never leaks,
// signed feedback suspends, and a new signed release requalifies the student.
func TestStudentEcosystemIntegration(t *testing.T) {
	lab := os.Getenv("LITE_SKILL_ECOSYSTEM_LAB")
	if lab == "" {
		lab = t.TempDir()
	}
	home := filepath.Join(lab, "home")
	project := filepath.Join(lab, "project")
	for _, dir := range []string{home, project} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(home, ".lite-skill", "transfer")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "reviewer.pub"), []byte(hex.EncodeToString(pub)), 0o600); err != nil {
		t.Fatal(err)
	}

	r := fixture()
	r.Project = project
	r.Version = "1"

	// Astra plans, demonstrates and grades; the student only rehearses the method.
	qualified := qualifyRelease(t, r, priv, "")

	active := labCall(t, qualified, "active", true)
	if !strings.Contains(active, `"version":"1"`) || !strings.Contains(active, `"instruction"`) {
		t.Fatalf("active release missing: %s", active)
	}
	var release struct {
		Version, Digest string
	}
	if err := json.Unmarshal([]byte(active), &release); err != nil {
		t.Fatal(err)
	}
	if len(release.Digest) != 64 {
		t.Fatalf("expected signed digest: %s", active)
	}

	// A scope mismatch never returns another student's release.
	mismatch := qualified
	mismatch.Model = "gpt-6-luna"
	labCall(t, mismatch, "active", false)
	mismatch = qualified
	mismatch.Environment = "other"
	labCall(t, mismatch, "active", false)
	mismatch = qualified
	mismatch.Project = filepath.Join(lab, "other")
	labCall(t, mismatch, "active", false)

	// Signed feedback that fails twice suspends the release.
	failed := qualified
	failed.Outcome = "fail"
	failed.Reason = "regression"
	failed.Run = "run-1"
	labCall(t, failed, "feedback", true)
	failed.Run = "run-2"
	labCall(t, failed, "feedback", true)
	labCall(t, qualified, "active", false)
	labCall(t, qualified, "recall", false)

	// A new signed release requalifies the same student.
	again := fixture()
	again.Project = project
	again.Version = "2"
	requalified := qualifyRelease(t, again, priv, "v2")
	active = labCall(t, requalified, "active", true)
	if !strings.Contains(active, `"version":"2"`) {
		t.Fatalf("requalification missing: %s", active)
	}
	if err := json.Unmarshal([]byte(active), &release); err != nil {
		t.Fatal(err)
	}
	if release.Digest == qualified.Digest {
		t.Fatal("requalification reused the old digest")
	}

	if lab != "" && os.Getenv("LITE_SKILL_ECOSYSTEM_LAB") != "" {
		scope := studentScope{Project: project, Skill: qualified.Skill,
			Environment: qualified.Environment, Model: qualified.Model, Effort: qualified.Effort,
			Version: release.Version, Digest: release.Digest}
		b, err := json.Marshal(scope)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lab, "scope.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

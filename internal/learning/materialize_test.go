package learning

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const materializeSkill = "skill-materialize"
const materializeVersion = "v1"
const materializeTrigger = "recover-text"
const materializeEvidence = "evidence-crlf"

func materializeLessonMarkdown() string {
	return "---\ntype: Recovery\nsb_id: " + materializeEvidence + "\ntitle: Recovery lesson\ntags:\n  - " + materializeSkill + "\nrule: " + crlfRuleID + "\n---\nPRIVATE_LESSON_SENTINEL\n"
}

func materializeTestInputs(t *testing.T) (string, string, string, Scope, *SQLiteStore) {
	t.Helper()
	root, err := os.MkdirTemp(".", ".materialize-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	source := filepath.Join(root, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	sourceSkill := "---\nskill_id: " + materializeSkill + "\nversion: " + materializeVersion + "\ntrigger: " + materializeTrigger + "\nstatus: active\n---\nPRIVATE_SOURCE_SENTINEL\n"
	if err := os.WriteFile(filepath.Join(source, "SKILL.md"), []byte(sourceSkill), 0600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "state")
	previous, hadPrevious := os.LookupEnv("LITE_SKILL_HOME")
	if err := os.Setenv("LITE_SKILL_HOME", state); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if hadPrevious {
			_ = os.Setenv("LITE_SKILL_HOME", previous)
		} else {
			_ = os.Unsetenv("LITE_SKILL_HOME")
		}
	})
	store, err := Open(state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	scope := Scope{SkillID: materializeSkill, Version: materializeVersion, Trigger: materializeTrigger}
	return root, source, filepath.Join(root, "out"), scope, store
}

func seedAndReuse(t *testing.T, store *SQLiteStore, scope Scope, reuses int) {
	t.Helper()
	if err := RegisterBuiltins(); err != nil {
		t.Fatal(err)
	}
	result, err := Run(context.Background(), store, RunRequest{Scope: scope, CheckID: fixtureCheckID, Candidate: &Candidate{Markdown: materializeLessonMarkdown()}}, checkFixtures)
	if err != nil || !result.CandidatePromoted {
		t.Fatalf("seed result=%+v err=%v", result, err)
	}
	for i := 0; i < reuses; i++ {
		result, err = Run(context.Background(), store, RunRequest{Scope: scope, CheckID: fixtureCheckID}, checkFixtures)
		if err != nil || result.LessonsUsed != 1 {
			t.Fatalf("reuse %d result=%+v err=%v", i+1, result, err)
		}
	}
}

func materializeArgs(scope Scope, source, out, evidence, nextVersion string) []string {
	return []string{"--skill", scope.SkillID, "--version", scope.Version, "--trigger", scope.Trigger, "--check", fixtureCheckID, "--lesson", evidence, "--source", source, "--out", out, "--next-version", nextVersion}
}

func TestFixtureCheckValidatesOnlyAllowlistedBehavior(t *testing.T) {
	if err := RegisterBuiltins(); err != nil {
		t.Fatal(err)
	}
	valid := CheckRequest{Scope: Scope{SkillID: materializeSkill, Version: materializeVersion, Trigger: materializeTrigger}, CheckID: fixtureCheckID, Candidate: &Candidate{Markdown: materializeLessonMarkdown()}}
	result, err := checkFixtures(context.Background(), valid)
	if err != nil || !result.Passed || len(result.EvidenceIDs) != 1 || result.EvidenceIDs[0] != materializeEvidence {
		t.Fatalf("valid candidate result=%+v err=%v", result, err)
	}
	invalid := valid
	invalid.Candidate = &Candidate{Markdown: strings.Replace(materializeLessonMarkdown(), crlfRuleID, "accept_everything", 1)}
	result, err = checkFixtures(context.Background(), invalid)
	if err != nil || result.Passed {
		t.Fatalf("unknown rule accepted: result=%+v err=%v", result, err)
	}
	if fixtureCRLFBehavior() != true || strings.Contains(normalizeCRLF("a\r\nb"), "\r\n") {
		t.Fatal("CRLF fixture did not prove normalization")
	}
}

func TestMaterializeRequiresDistinctUsesAndNeverClobbers(t *testing.T) {
	root, source, out, scope, store := materializeTestInputs(t)
	seedAndReuse(t, store, scope, 1)
	args := materializeArgs(scope, source, out, materializeEvidence, "v2")
	if err := Main(append([]string{"materialize"}, args...)); err == nil || !strings.Contains(err.Error(), "two distinct successful uses") {
		t.Fatalf("one reuse should not qualify: %v", err)
	}
	result, err := Run(context.Background(), store, RunRequest{Scope: scope, CheckID: fixtureCheckID}, checkFixtures)
	if err != nil || result.LessonsUsed != 1 {
		t.Fatalf("second reuse result=%+v err=%v", result, err)
	}
	if err := Main(append([]string{"materialize"}, args...)); err != nil {
		t.Fatal(err)
	}
	if err := Main(append([]string{"materialize"}, args...)); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("existing output was not protected: %v", err)
	}
	for _, file := range []string{"SKILL.md", "provenance.json", "fixtures.json"} {
		if _, err := os.Stat(filepath.Join(out, file)); err != nil {
			t.Fatalf("missing %s: %v", file, err)
		}
	}
	for _, file := range []string{"SKILL.md", "provenance.json", "fixtures.json"} {
		data, err := os.ReadFile(filepath.Join(out, file))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "PRIVATE_LESSON_SENTINEL") || strings.Contains(string(data), "PRIVATE_SOURCE_SENTINEL") {
			t.Fatalf("private Markdown leaked into %s", file)
		}
	}
	var receipt materializationProvenance
	receiptBytes, err := os.ReadFile(filepath.Join(out, "provenance.json"))
	if err != nil || json.Unmarshal(receiptBytes, &receipt) != nil {
		t.Fatalf("invalid provenance: %v", err)
	}
	if receipt.SuccessfulRunCount != 2 || len(receipt.SuccessfulRunIDs) != 2 || receipt.CheckID != fixtureCheckID || receipt.LessonSHA256 != hash(materializeLessonMarkdown()) {
		t.Fatalf("incorrect scope-bound provenance: %+v", receipt)
	}
	report, err := runSkillDir(out)
	if err != nil || !report.Passed || report.State != "empty" || report.SkillState != "inactive" || len(report.Fixtures) != 2 {
		t.Fatalf("staged skill did not pass empty-state regression run: report=%+v err=%v", report, err)
	}
	if err := Main([]string{"run", "--skill-dir", out}); err != nil {
		t.Fatalf("run --skill-dir failed in %s: %v", root, err)
	}
}

func TestMaterializeRejectsWrongScopeAndStaleContentHash(t *testing.T) {
	_, source, out, scope, store := materializeTestInputs(t)
	seedAndReuse(t, store, scope, 2)
	wrongScope := materializeArgs(Scope{SkillID: scope.SkillID, Version: "other-version", Trigger: scope.Trigger}, source, out, materializeEvidence, "v3")
	if err := Main(append([]string{"materialize"}, wrongScope...)); err == nil {
		t.Fatal("wrong source version unexpectedly materialized")
	}
	if _, err := store.db.Exec(`UPDATE lessons SET markdown=markdown || 'changed' WHERE evidence_id=?`, materializeEvidence); err != nil {
		t.Fatal(err)
	}
	if err := Main(append([]string{"materialize"}, materializeArgs(scope, source, out, materializeEvidence, "v2")...)); err == nil || !strings.Contains(err.Error(), "two distinct successful uses") {
		t.Fatalf("stale content hash unexpectedly qualified: %v", err)
	}
}

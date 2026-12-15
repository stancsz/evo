package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stancsz/lite-skill/internal/audit"
)

func TestCLIWorkflow(t *testing.T) {
	root := filepath.Join(t.TempDir(), "codex", "skills", "demo")
	write := func(relative, text string) {
		t.Helper()
		name := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("SKILL.md", "# Demo\n\nAsk before writing.\n\n[guide](refs/write.md)\n")
	write("refs/write.md", "# Write safely\n")
	output := filepath.Join(t.TempDir(), "compiled")

	var stdout, stderr bytes.Buffer
	if code := run([]string{"audit", root}, &stdout, &stderr); code != 0 {
		t.Fatalf("audit: %s", stderr.String())
	}
	var report map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report["total_bytes"] == nil {
		t.Fatalf("audit result missing byte count: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"profile", root}, &stdout, &stderr); code != 0 {
		t.Fatalf("profile: %s", stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report["estimate_basis"] == nil {
		t.Fatalf("profile result missing estimate basis: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"compile", root, "--out", output}, &stdout, &stderr); code != 0 {
		t.Fatalf("compile: %s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"benchmark", "--baseline", root, "--candidate", output}, &stdout, &stderr); code != 0 {
		t.Fatalf("benchmark: %s", stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report["fidelity"] != true {
		t.Fatalf("benchmark did not verify fidelity: %s", stdout.String())
	}
}

func TestInitValidateListAndRefuseOverwrite(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "skills", "starter")
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"init", root}, &stdout, &stderr); code != 0 {
		t.Fatalf("init: %s", stderr.String())
	}
	original, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
	if err != nil || !bytes.Contains(original, []byte("## Always-on rules")) {
		t.Fatalf("starter entrypoint missing workflow rules: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "lite-skill.yaml")); err != nil {
		t.Fatalf("starter manifest missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "knowledge", "index.md")); err != nil {
		t.Fatalf("starter knowledge index missing: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"validate", root}, &stdout, &stderr); code != 0 {
		t.Fatalf("validate: %s", stderr.String())
	}
	var validation map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &validation); err != nil || validation["valid"] != true {
		t.Fatalf("unexpected validation result: %s %v", stdout.String(), err)
	}
	items, err := listSkills(filepath.Dir(root))
	if err != nil || len(items) != 1 || items[0].Name != "my-skill" {
		t.Fatalf("list result: %#v %v", items, err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"init", root}, &stdout, &stderr); code == 0 {
		t.Fatal("init overwrote an existing skill")
	}
	unchanged, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
	if err != nil || !bytes.Equal(original, unchanged) {
		t.Fatal("refused init changed existing source")
	}
}

func TestOptimizeExtractsOnlyMarkedOptionalSections(t *testing.T) {
	root := filepath.Join(t.TempDir(), "source")
	out := filepath.Join(t.TempDir(), "candidate")
	original := "---\nname: example\ndescription: A safe example.\n---\n\n# Example\n\n## Always-on rules\n\n- Never remove this mandatory rule.\n\n## Optional: Long examples\n\n" + strings.Repeat("Optional detail that is not needed at startup. ", 12) + "\n"
	writeSkillFixture(t, filepath.Join(root, "SKILL.md"), original)
	writeSkillFixture(t, filepath.Join(root, "lite-skill.yaml"), "version: 1\nname: example\nworkflow:\n  - Verify output\n")
	result, err := optimizeSkill(root, out)
	if err != nil {
		t.Fatal(err)
	}
	if !result.FrontmatterPreserved || !result.AlwaysOnRulesPreserved || result.OptionalSections != 1 || result.CandidateEntrypointBytes >= result.SourceEntrypointBytes {
		t.Fatalf("unexpected optimization result: %#v", result)
	}
	candidate, err := os.ReadFile(filepath.Join(out, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	oldFrontmatter, oldBody, _, err := parseFrontmatter([]byte(original))
	if err != nil {
		t.Fatal(err)
	}
	newFrontmatter, newBody, _, err := parseFrontmatter(candidate)
	if err != nil || oldFrontmatter != newFrontmatter {
		t.Fatalf("frontmatter changed: %v", err)
	}
	oldSections, _ := markdownSections(oldBody)
	newSections, _ := markdownSections(newBody)
	var oldRules, newRules string
	for _, section := range oldSections {
		if section.level == 2 && section.title == "Always-on rules" {
			oldRules = section.content
		}
	}
	for _, section := range newSections {
		if section.level == 2 && section.title == "Always-on rules" {
			newRules = section.content
		}
	}
	if oldRules == "" || !sameSectionText(oldRules, newRules) {
		t.Fatalf("always-on rules changed: old=%q new=%q", oldRules, newRules)
	}
	if string(readSkillFixture(t, filepath.Join(root, "SKILL.md"))) != original {
		t.Fatal("optimizer modified source")
	}
	if _, err := audit.Scan(out, nil); err != nil {
		t.Fatalf("optimized closure is invalid: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "lite-skill.yaml")); err != nil {
		t.Fatalf("optimized candidate omitted its manifest: %v", err)
	}
	if _, err := optimizeSkill(root, out); err == nil {
		t.Fatal("optimizer overwrote existing candidate")
	}
}

func TestOptimizeRejectsUncertainCutsWithoutOutput(t *testing.T) {
	for _, body := range []string{
		"## Always-on rules\n\nKeep all content.\n",
		"## Optional: Maybe\n\nNo mandatory rule is marked.\n",
	} {
		root := filepath.Join(t.TempDir(), "source")
		out := filepath.Join(t.TempDir(), "candidate")
		writeSkillFixture(t, filepath.Join(root, "SKILL.md"), "---\nname: example\ndescription: A safe example.\n---\n\n"+body)
		if _, err := optimizeSkill(root, out); err == nil {
			t.Fatal("optimizer accepted ambiguous content boundaries")
		}
		if _, err := os.Lstat(out); !os.IsNotExist(err) {
			t.Fatalf("failed optimize left output behind: %v", err)
		}
	}
}

func TestCLIHelpListsCoreCommands(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 0 {
		t.Fatalf("help returned %d: %s", code, stderr.String())
	}
	for _, command := range []string{"search", "init", "validate", "inspect", "doctor", "list", "optimize", "memory", "run"} {
		if !bytes.Contains(stdout.Bytes(), []byte(command)) {
			t.Errorf("help omits %q", command)
		}
	}
}

func writeSkillFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readSkillFixture(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

package host

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	skill := "not executable: echo should-not-run\n"
	workflow := "line one\nline two\nline three\n"
	writeTestFile(t, root, "SKILL.md", skill)
	writeTestFile(t, root, "workflow.md", workflow)
	skillHash := sha256.Sum256([]byte(skill))
	workflowHash := sha256.Sum256([]byte(workflow))
	manifest := fmt.Sprintf(`version: 1
name: test-skill
files:
  - SKILL.md
  - workflow.md
preflight:
  required_files: [SKILL.md]
  sha256:
    SKILL.md: %s
completion:
  required_files: [workflow.md]
  sha256:
    workflow.md: %s
evidence:
  - id: sample
    path: workflow.md
    start_line: 1
    end_line: 2
`, hex.EncodeToString(skillHash[:]), hex.EncodeToString(workflowHash[:]))
	writeTestFile(t, root, "lite-skill.yaml", manifest)
	return root
}

func writeTestFile(t *testing.T, root, relative, content string) {
	t.Helper()
	fullPath := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckActionsAndHashEnforcement(t *testing.T) {
	root := newTestProject(t)
	for _, action := range []string{"inspect", "preflight", "complete"} {
		result, err := Check(root, action)
		if err != nil {
			t.Fatalf("Check(%q): %v", action, err)
		}
		if !result.Passed || result.Name != "test-skill" {
			t.Fatalf("unexpected result: %+v", result)
		}
	}
	sum := sha256.Sum256([]byte("not executable: echo should-not-run\n"))
	workflowSum := sha256.Sum256([]byte("line one\nline two\nline three\n"))
	manifest := fmt.Sprintf(`version: 1
name: test-skill
files: [SKILL.md, workflow.md]
preflight:
  required_files: [SKILL.md]
  sha256:
    SKILL.md: %s
completion:
  required_files: [workflow.md]
  sha256:
    workflow.md: %s
`, hex.EncodeToString(sum[:]), hex.EncodeToString(workflowSum[:]))
	writeTestFile(t, root, "lite-skill.yaml", manifest)
	if _, err := Check(root, "preflight"); err != nil {
		t.Fatalf("expected matching hash: %v", err)
	}
	writeTestFile(t, root, "SKILL.md", "changed\n")
	if _, err := Check(root, "preflight"); err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("expected hash mismatch, got %v", err)
	}
}

func TestManifestFailsClosedForMissingRulesAndTraversal(t *testing.T) {
	root := newTestProject(t)
	writeTestFile(t, root, "lite-skill.yaml", `version: 1
name: incomplete
files: [SKILL.md]
preflight:
  required_files: []
  sha256: {}
completion:
  required_files: [SKILL.md]
  sha256:
    SKILL.md: 0000000000000000000000000000000000000000000000000000000000000000
`)
	if _, _, err := LoadManifest(root); err == nil || !strings.Contains(err.Error(), "preflight.required_files") {
		t.Fatalf("expected missing mandatory rules to fail closed, got %v", err)
	}
	writeTestFile(t, root, "lite-skill.yaml", `version: 1
name: unhashed
files: [SKILL.md]
preflight:
  required_files: [SKILL.md]
  sha256: {}
completion:
  required_files: [SKILL.md]
  sha256:
    SKILL.md: 0000000000000000000000000000000000000000000000000000000000000000
`)
	if _, _, err := LoadManifest(root); err == nil || !strings.Contains(err.Error(), "preflight.sha256") {
		t.Fatalf("expected missing mandatory hash to fail closed, got %v", err)
	}
	writeTestFile(t, root, "lite-skill.yaml", `version: 1
name: escape
files: [../outside]
preflight:
  required_files: [../outside]
  sha256:
    ../outside: 0000000000000000000000000000000000000000000000000000000000000000
completion:
  required_files: [../outside]
  sha256:
    ../outside: 0000000000000000000000000000000000000000000000000000000000000000
`)
	if _, _, err := LoadManifest(root); err == nil {
		t.Fatal("expected traversal manifest to fail")
	}
}

func TestCheckRejectsSymlinkAndDoesNotExecuteFiles(t *testing.T) {
	root := newTestProject(t)
	marker := filepath.Join(t.TempDir(), "should-not-exist")
	writeTestFile(t, root, "SKILL.md", "touch "+marker+"\n")
	if _, err := Check(root, "inspect"); err != nil {
		t.Fatalf("check should treat script-like text as data: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("unexpected execution side effect at %s (err=%v)", marker, err)
	}
	external := filepath.Join(t.TempDir(), "external.md")
	if err := os.WriteFile(external, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "workflow.md")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := Check(root, "inspect"); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink rejection, got %v", err)
	}
}

func TestEvidenceAndBoundedRead(t *testing.T) {
	root := newTestProject(t)
	shown, err := ShowEvidence(root, "sample")
	if err != nil {
		t.Fatal(err)
	}
	if shown != "1: line one\n2: line two\n" {
		t.Fatalf("unexpected excerpt %q", shown)
	}
	if _, err := ReadFileLines(root, "workflow.md", 1, 201); err == nil {
		t.Fatal("expected overlong line range rejection")
	}
	if _, err := ReadFileLines(root, "../outside", 1, 1); err == nil {
		t.Fatal("expected traversal rejection")
	}
}

func TestContextCheckpointResumeUsesHashDeltasAndScopedState(t *testing.T) {
	root := newTestProject(t)
	refreshed, err := RefreshContext(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(refreshed.Delta.Added) != 2 || len(refreshed.Delta.Changed) != 0 {
		t.Fatalf("unexpected first delta: %+v", refreshed.Delta)
	}
	unchanged, err := RefreshContext(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(unchanged.Delta.Added)+len(unchanged.Delta.Changed)+len(unchanged.Delta.Removed) != 0 {
		t.Fatalf("refresh should replace latest state with no changes: %+v", unchanged.Delta)
	}
	checkpoint, err := SaveCheckpoint(root, "", "before")
	if err != nil {
		t.Fatal(err)
	}
	if len(checkpoint.Files) != 2 {
		t.Fatalf("checkpoint did not capture hashes: %+v", checkpoint)
	}
	writeTestFile(t, root, "workflow.md", "line one\nupdated\nline three\n")
	delta, err := ResumeCheckpoint(root, "", "before")
	if err != nil {
		t.Fatal(err)
	}
	if len(delta.Changed) != 1 || delta.Changed[0] != "workflow.md" {
		t.Fatalf("unexpected resume delta: %+v", delta)
	}
	if _, err := SaveCheckpoint(root, "", "before"); err == nil {
		t.Fatal("expected duplicate checkpoint ID to be refused")
	}
}

func TestExternalStateRequiresExplicitAbsoluteCache(t *testing.T) {
	root := newTestProject(t)
	if _, err := RefreshContext(root, "relative-cache"); err == nil {
		t.Fatal("expected relative external cache to be rejected")
	}
	cache := filepath.Join(t.TempDir(), "explicit-cache")
	if _, err := RefreshContext(root, cache); err != nil {
		t.Fatalf("explicit absolute cache should be accepted: %v", err)
	}
	other := newTestProject(t)
	if _, err := RefreshContext(other, cache); err != nil {
		t.Fatal(err)
	}
	dirs, e := os.ReadDir(cache)
	if e != nil || len(dirs) != 2 {
		t.Fatal("shared cache must isolate projects")
	}
	scoped, e := resolveStateDir(root, cache)
	if e != nil {
		t.Fatal(e)
	}
	if _, err := os.Stat(filepath.Join(scoped, "latest.json")); err != nil {
		t.Fatalf("expected cache state at explicit location: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, ".lite-skill")); !os.IsNotExist(err) {
		t.Fatalf("explicit external cache wrote inside project (err=%v)", err)
	}
}

func TestMCPStdioOnlyExposesReadToolsAndHasNoSideEffects(t *testing.T) {
	root := newTestProject(t)
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"read_file","arguments":{"path":"workflow.md","start_line":2,"end_line":2}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"write_file","arguments":{}}}`,
	}, "\n")
	var output bytes.Buffer
	if err := ServeMCP(root, strings.NewReader(input), &output); err != nil {
		t.Fatal(err)
	}
	response := output.String()
	if !strings.Contains(response, "show_evidence") || !strings.Contains(response, "2: line two") || !strings.Contains(response, "tool not found") {
		t.Fatalf("missing expected read-only MCP response: %s", response)
	}
	if _, err := os.Stat(filepath.Join(root, ".lite-skill")); !os.IsNotExist(err) {
		t.Fatalf("MCP caused an unexpected project write (err=%v)", err)
	}
}

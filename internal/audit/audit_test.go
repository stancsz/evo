package audit

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAuditCodexAndClaudeFixtureRoots(t *testing.T) {
	var first Report
	for _, host := range []string{"codex", "claude"} {
		t.Run(host, func(t *testing.T) {
			root := fixtureRoot(t, host)
			opened := make([]string, 0)
			snapshot, err := Scan(root, func(name string) { opened = append(opened, name) })
			if err != nil {
				t.Fatal(err)
			}
			if len(snapshot.Report.Files) != 3 {
				t.Fatalf("files = %d, want 3", len(snapshot.Report.Files))
			}
			if len(snapshot.Report.References) != 3 {
				t.Fatalf("references = %d, want 3", len(snapshot.Report.References))
			}
			if len(snapshot.Report.Repeated) != 1 || len(snapshot.Report.Repeated[0].Occurrences) != 3 {
				t.Fatalf("repeated refs = %#v", snapshot.Report.Repeated)
			}
			if snapshot.Report.TotalBytes != int64(len(snapshot.Contents["SKILL.md"])+len(snapshot.Contents["knowledge/index.md"])+len(snapshot.Contents["refs/write.md"])) {
				t.Fatalf("unexpected byte total: %d", snapshot.Report.TotalBytes)
			}
			if reflect.DeepEqual(opened, []string{"SKILL.md", "knowledge/index.md", "refs/write.md"}) == false {
				t.Fatalf("open set = %#v", opened)
			}
			for _, name := range opened {
				if strings.Contains(name, "unindexed-secret") {
					t.Fatalf("opened unindexed canary: %s", name)
				}
			}
			again, err := Scan(root, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(snapshot.Report, again.Report) {
				t.Fatal("audit JSON model is not deterministic")
			}
			if host == "codex" {
				first = snapshot.Report
			} else if !reflect.DeepEqual(first, snapshot.Report) {
				t.Fatal("host fixture layouts changed the report")
			}
		})
	}
}

func TestUnsafeLinksAreRejectedBeforeOpeningTargets(t *testing.T) {
	for _, target := range []string{"../outside.md", "C:/secret.md", "/secret.md"} {
		t.Run(strings.ReplaceAll(target, "/", "_"), func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, filepath.Join(root, "SKILL.md"), "[bad]("+target+")\n")
			opened := make([]string, 0)
			_, err := Scan(root, func(name string) { opened = append(opened, name) })
			if err == nil {
				t.Fatalf("Scan accepted unsafe link %q", target)
			}
			if !reflect.DeepEqual(opened, []string{"SKILL.md"}) {
				t.Fatalf("opened target before rejecting link: %#v", opened)
			}
		})
	}
}

func TestSymlinkTargetIsRejectedBeforeRead(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.md")
	writeFile(t, outside, "CANARY-SYMLINK-SECRET\n")
	if err := os.Mkdir(filepath.Join(root, "refs"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "refs", "secret.md")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	writeFile(t, filepath.Join(root, "SKILL.md"), "[secret](refs/secret.md)\n")
	opened := make([]string, 0)
	_, err := Scan(root, func(name string) { opened = append(opened, name) })
	if err == nil {
		t.Fatal("Scan accepted a symlink target")
	}
	if !reflect.DeepEqual(opened, []string{"SKILL.md"}) {
		t.Fatalf("opened symlink target: %#v", opened)
	}
}

func TestIntermediateSymlinkIsRejectedBeforeRead(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "index.md"), "CANARY-INTERMEDIATE-SYMLINK\n")
	if err := os.Symlink(outside, filepath.Join(root, "knowledge")); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	writeFile(t, filepath.Join(root, "SKILL.md"), "# Root\n")
	opened := make([]string, 0)
	_, err := Scan(root, func(name string) { opened = append(opened, name) })
	if err == nil {
		t.Fatal("Scan accepted an intermediate symlink")
	}
	if len(opened) != 0 {
		t.Fatalf("opened files before rejecting intermediate symlink: %#v", opened)
	}
}

func TestCompilePreservesClosureAndBenchmarkDetectsGateLoss(t *testing.T) {
	root := fixtureRoot(t, "codex")
	before := readFile(t, filepath.Join(root, "SKILL.md"))
	output := filepath.Join(t.TempDir(), "compiled")
	compiled, err := Compile(root, output, nil)
	if err != nil {
		t.Fatal(err)
	}
	if compiled.Files != 3 {
		t.Fatalf("compiled files = %d, want 3", compiled.Files)
	}
	if _, err := os.Stat(filepath.Join(output, "unindexed-secret.md")); !os.IsNotExist(err) {
		t.Fatal("compiler copied an unindexed sibling")
	}
	comparison, err := Compare(root, output, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !comparison.Fidelity || comparison.DeltaBytes != 0 {
		t.Fatalf("intact output comparison = %#v", comparison)
	}
	if !reflect.DeepEqual(before, readFile(t, filepath.Join(root, "SKILL.md"))) {
		t.Fatal("compile changed source bytes")
	}
	compiledSkill := filepath.Join(output, "SKILL.md")
	content := strings.Replace(string(readFile(t, compiledSkill)), "Ask before writing", "Never ask before writing", 1)
	writeFile(t, compiledSkill, content)
	comparison, err = Compare(root, output, nil)
	if err != nil {
		t.Fatal(err)
	}
	if comparison.Fidelity || len(comparison.MismatchedPaths) == 0 {
		t.Fatalf("gate loss passed fidelity: %#v", comparison)
	}
}

func TestCompileRefusesExistingAndOverlappingOutputs(t *testing.T) {
	root := fixtureRoot(t, "claude")
	out := filepath.Join(t.TempDir(), "existing")
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(out, "sentinel.txt")
	writeFile(t, sentinel, "unchanged\n")
	if _, err := Compile(root, out, nil); err == nil {
		t.Fatal("Compile overwrote an existing output")
	}
	if got := string(readFile(t, sentinel)); got != "unchanged\n" {
		t.Fatalf("existing output changed: %q", got)
	}
	if _, err := Compile(root, filepath.Join(root, "nested"), nil); err == nil {
		t.Fatal("Compile accepted output inside source")
	}
}

func fixtureRoot(t *testing.T, host string) string {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "codex", "skills", "demo")
	if host == "claude" {
		root = filepath.Join(base, ".claude", "skills", "demo")
	}
	writeFile(t, filepath.Join(root, "SKILL.md"), "# Demo\n\nAsk before writing.\n\n[write](refs/write.md) [again](refs/write.md)\n\n`[ignored](unindexed-secret.md)`\n\n```md\n[also ignored](unindexed-secret.md)\n```\n")
	writeFile(t, filepath.Join(root, "knowledge", "index.md"), "# Knowledge\n\n[write](../refs/write.md#gate)\n")
	writeFile(t, filepath.Join(root, "refs", "write.md"), "# Write safely\n")
	writeFile(t, filepath.Join(root, "unindexed-secret.md"), "CANARY-DO-NOT-READ\n")
	return root
}

func writeFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

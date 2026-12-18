package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A fresh parent-only install carries exactly one skill entry, no Student file
// and only a relative reference to the on-demand subskill.
func TestParentOnlyInstallHasNoSecondSkill(t *testing.T) {
	if os.Getenv("LITE_TEST_CHILD") == "1" {
		for i, s := range os.Args {
			if s == "--" {
				os.Args = append([]string{os.Args[0]}, os.Args[i+1:]...)
				main()
				return
			}
		}
		t.Fatal("missing CLI args")
	}
	wd, e := os.Getwd()
	if e != nil {
		t.Fatal(e)
	}
	source := filepath.Join(wd, "..", "..", "skills", "lite-skill")
	dir := t.TempDir()
	home := filepath.Join(dir, "private")
	host := filepath.Join(dir, "host")
	if e := os.MkdirAll(host, 0700); e != nil {
		t.Fatal(e)
	}
	run := func(ok bool, args ...string) string {
		t.Helper()
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestParentOnlyInstallHasNoSecondSkill$", "--"}, args...)...)
		cmd.Dir = dir
		cmd.Env = []string{"LITE_TEST_CHILD=1", "LITE_SKILL_HOME=" + home, "SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + dir, "TMP=" + dir, "HOME=" + dir}
		out, e := cmd.CombinedOutput()
		if (e == nil) != ok {
			t.Fatalf("%q: %v %s", args, e, out)
		}
		return strings.TrimSpace(string(out))
	}
	installed := filepath.Join(host, "lite-skill")
	run(true, "install", source, "--out", installed)
	run(true, "validate", installed)

	entries := []string{}
	walkErr := filepath.Walk(host, func(path string, info os.FileInfo, e error) error {
		if e != nil {
			return e
		}
		if !info.IsDir() && info.Name() == "SKILL.md" {
			entries = append(entries, path)
		}
		return nil
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	if len(entries) != 1 || entries[0] != filepath.Join(installed, "SKILL.md") {
		t.Fatalf("expected one installed SKILL.md, got %v", entries)
	}
	for _, name := range []string{"transfer.py", "memory.py"} {
		if _, e := os.Stat(filepath.Join(installed, name)); !os.IsNotExist(e) {
			t.Fatalf("parent-only install must not carry %s", name)
		}
	}
	if _, e := os.Stat(filepath.Join(installed, "knowledge")); !os.IsNotExist(e) {
		t.Fatal("parent-only install must not carry the Student knowledge directory")
	}

	listed := run(true, "list", host)
	var report struct {
		Skills []struct {
			Name string `json:"name"`
		} `json:"skills"`
	}
	if e := json.Unmarshal([]byte(listed), &report); e != nil {
		t.Fatal(e)
	}
	if len(report.Skills) != 1 || report.Skills[0].Name != "lite-skill" {
		t.Fatalf("expected only the parent skill, got %s", listed)
	}

	entry, e := os.ReadFile(filepath.Join(installed, "SKILL.md"))
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(entry), "../student/SKILL.md") {
		t.Fatal("parent entry must reach the Student subskill with a relative path")
	}
	if strings.Contains(string(entry), "C:/") || strings.Contains(string(entry), "C:\\\\") {
		t.Fatal("parent entry must not carry an absolute path")
	}
}

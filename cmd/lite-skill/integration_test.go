package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the public entrypoint with an empty home and no inherited cloud credentials.
func TestAuthorJourney(t *testing.T) {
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
	project := filepath.Clean(filepath.Join(wd, "../.."))
	dir := t.TempDir()
	home := filepath.Join(dir, "private")
	runCLI := func(ok bool, args ...string) string {
		t.Helper()
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestAuthorJourney$", "--"}, args...)...)
		cmd.Dir = dir
		cmd.Env = []string{"LITE_TEST_CHILD=1", "LITE_SKILL_HOME=" + home, "SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + dir, "TMP=" + dir, "HOME=" + dir}
		if args[len(args)-1] == "--stdin" {
			cmd.Stdin = strings.NewReader(" a\t  b \n")
		}
		out, e := cmd.CombinedOutput()
		if (e == nil) != ok {
			t.Fatalf("%q: %v %s", args, e, out)
		}
		return strings.TrimSpace(string(out))
	}
	runCLI(true, "init", "new")
	runCLI(true, "install", "new", "--out", "installed")
	runCLI(true, "run", "installed")
	if result := runCLI(true, "run", "installed", "--query", "relevant"); !strings.Contains(result, "knowledge") && !strings.Contains(result, "index.md") {
		t.Fatal(result)
	}
	result := runCLI(true, "ask", "installed", "relevant unique-query-canary")
	if !strings.Contains(result, "index.md") {
		t.Fatal(result)
	}
	report := runCLI(true, "telemetry", "report")
	if !strings.Contains(report, "lite_skill.ask") || !strings.Contains(report, `"WithHits":1`) {
		t.Fatal(report)
	}
	telemetry, err := os.ReadFile(filepath.Join(home, "telemetry.jsonl"))
	if err != nil || bytes.Contains(telemetry, []byte("unique-query-canary")) || bytes.Contains(telemetry, []byte("Load linked")) {
		t.Fatal("telemetry privacy", err)
	}
	runCLI(false, "install", "new", "--out", "installed")
	if e := os.WriteFile(filepath.Join(dir, "installed", "SKILL.md"), []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	runCLI(false, "run", "installed")
	example := filepath.Join(project, "examples", "learning")
	checks := filepath.Join(example, "checks.json")
	scope := []string{"--skill", "clean-cells", "--version", "v1", "--trigger", "pasted-tabs"}
	base := append(append([]string{}, scope...), "--check", "cases", "--cases", checks)
	verify := append([]string{"run"}, base...)
	out := runCLI(true, append(verify, "--candidate", filepath.Join(example, "lesson.md"))...)
	if !strings.Contains(out, "\"CandidatePromoted\":true") {
		t.Fatal(out)
	}
	upgrade := append(append([]string{"materialize"}, base...), "--source", example, "--lesson", "copied-whitespace", "--next-version", "v2", "--out", "next")
	runCLI(true, verify...)
	runCLI(false, upgrade...)
	if out := runCLI(true, "wiki", "list", "--skill", "clean-cells", "--version", "v1", "--trigger", "unrelated"); out != "" {
		t.Fatal("foreign recall", out)
	}
	runCLI(true, verify...)
	runCLI(true, upgrade...)
	runCLI(false, upgrade...)
	runCLI(true, append(append([]string{"wiki", "export"}, scope...), "--out", "wiki")...)
	if out := runCLI(true, "search", "--root", "wiki", "--scope", "wiki", "--query", "whitespace"); !strings.Contains(out, "Collapse") {
		t.Fatal(out)
	}
	provenance, e := os.ReadFile(filepath.Join(dir, "next", "provenance.json"))
	if e != nil || !bytes.Contains(provenance, []byte("\"successful_run_count\": 2")) {
		t.Fatal("provenance")
	}
	if report := runCLI(true, "telemetry", "report"); !strings.Contains(report, "\"learning.run\"") {
		t.Fatal(report)
	}
	home = filepath.Join(dir, "empty")
	heldout := filepath.Join(example, "held-out.json")
	if s := runCLI(true, "run", "--skill-dir", "next", "--cases", heldout, "--stdin"); s != "a b" {
		t.Fatal(s)
	}
	if _, e := os.Stat(home); !os.IsNotExist(e) {
		t.Fatal("stateless replay touched store")
	}
}

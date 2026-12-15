package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stancsz/lite-skill/internal/host"
	"github.com/stancsz/lite-skill/internal/learning"
	"github.com/stancsz/lite-skill/internal/search"
)

func cliResult(t *testing.T, ok bool, args ...string) string {
	t.Helper()
	var out, err bytes.Buffer
	if code := run(args, &out, &err); (code == 0) != ok || !ok && out.Len() != 0 {
		t.Fatalf("%q: %d %s %s", args, code, out.String(), err.String())
	}
	return out.String()
}

func TestCombinedRetrieval(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("LITE_SKILL_HOME", home)
	root := "../../skills/lite-skill"
	if plain := cliResult(t, true, "run", root); plain != "{\n  \"completion\": \"passed\",\n  \"preflight\": \"passed\",\n  \"skill\": \"lite-skill\"\n}\n" {
		t.Fatal(plain)
	}
	cliResult(t, false, "run", root, "--query", "learn", "--skill", "other", "--version", "1", "--trigger", "a")
	if _, e := os.Stat(home); !os.IsNotExist(e) {
		t.Fatal("unexpected lookup")
	}
	scope := learning.Scope{SkillID: "lite-skill", Version: "1", Trigger: "a"}
	s, err := learning.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	verified := learning.RunResult{Outcome: "verified"}
	seed := func(id string, at time.Time) {
		l := &learning.Lesson{ID: id, EvidenceID: id, Markdown: "---\ntype: Recovery\nsb_id: " + id + "\ntags: [lite-skill]\n---\nLearn " + id + " example"}
		if e := s.CommitRun(ctx, scope, verified, nil, l, 1, at); e != nil {
			t.Fatal(e)
		}
	}
	seed("expired", time.Now().Add(-100*24*time.Hour))
	seed("ignore", time.Now())
	if e := s.CommitRun(ctx, scope, verified, []string{"ignore"}, nil, 1, time.Now()); e != nil {
		t.Fatal(e)
	}
	seed("canary", time.Now())
	query := func(v, trigger string) string {
		return cliResult(t, true, "run", root, "--query", "learn", "--skill", "lite-skill", "--version", v, "--trigger", trigger)
	}
	out := query("1", "a")
	for _, want := range []string{"# Learn", "memory:canary", "Learn canary example", "guide.md"} {
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
	}
	for _, bad := range []string{"# Author", "# Observe", "ignore", "expired"} {
		if strings.Contains(out, bad) {
			t.Fatal(out)
		}
	}
	for _, o := range []string{query("1", "b"), query("2", "a"), cliResult(t, true, "run", root, "--query", "learn")} {
		if strings.Contains(o, "canary") || !strings.Contains(o, "# Learn") {
			t.Fatal(o)
		}
	}
	show := []string{"show", root, "memory:canary", "--skill", "lite-skill", "--version", "1", "--trigger", "a"}
	if detail := cliResult(t, true, show...); !strings.Contains(detail, "Learn canary example") {
		t.Fatal(detail)
	}
	cliResult(t, false, show[:3]...)
	show[len(show)-1] = "b"
	cliResult(t, false, show...)
	show[len(show)-1] = "a"
	if e := s.SetEnabled(ctx, "learning_enabled", false); e != nil {
		t.Fatal(e)
	}
	cliResult(t, false, show...)
	if o := query("1", "a"); strings.Contains(o, "canary") {
		t.Fatal(o)
	}
	if o := cliResult(t, true, "run", root, "--evidence", "learn"); !strings.Contains(o, "4: # Learn\\n5: Use run") {
		t.Fatal(o)
	}
}

func TestCompiledEvidence(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LITE_SKILL_HOME", filepath.Join(base, "home"))
	root := filepath.Join(base, "compiled")
	cliResult(t, true, "compile", "../../skills/lite-skill", "--out", root)
	if s := cliResult(t, true, "show", root, "learn"); !strings.Contains(s, "# Learn") {
		t.Fatal(s)
	}
	if s := cliResult(t, true, "ask", root, "learn"); strings.Contains(s, "Observe") {
		t.Fatal(s)
	}
}

func TestOnDemandIndex(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LITE_SKILL_HOME", filepath.Join(base, "state"))
	t.Setenv("LITE_SKILL_PATH", base)
	root := filepath.Join(base, "example")
	cliResult(t, true, "init", root)
	_, m, err := host.LoadManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	add := func(name, body string) {
		writeSkillFixture(t, filepath.Join(root, name), body)
		m.Files = append(m.Files, name)
	}
	target := "knowledge/topic.md"
	body := "# 调试\n" + strings.Repeat("检查状态。", 400)
	add(target, "---\ntags: [diagnostics]\n---\n"+body+"\n## unrelated\ncanary\n")
	add("knowledge/private.md", "---\nprivate: true\n---\nclassified")
	add("knowledge/personal/local.md", "classified")
	add("knowledge/unrelated.md", "separate")
	if err := refreshHashes(root, &m); err != nil {
		t.Fatal(err)
	}
	cliResult(t, true, "index", "example")
	if o := cliResult(t, true, "ask", "example", "classified"); strings.TrimSpace(o) != "[]" {
		t.Fatal(o)
	}
	// A full scan would now hit the file size guard.
	writeSkillFixture(t, filepath.Join(root, "knowledge/unrelated.md"), strings.Repeat("X", 1<<20+1))
	out := cliResult(t, true, "ask", "example", "调试")
	parse := func(s string) search.Entry {
		var entries []search.Entry
		if err := json.Unmarshal([]byte(s), &entries); err != nil || len(entries) != 1 {
			t.Fatalf("%v %s", err, s)
		}
		return entries[0]
	}
	e := parse(out)
	id := e.ID
	if !strings.HasPrefix(id, "wiki:") || !e.More || strings.Contains(out, "canary") {
		t.Fatal(out)
	}
	if !strings.Contains(cliResult(t, true, "ask", "example", "diagnostics"), id) {
		t.Fatal("tag not indexed")
	}
	var got string
	for i := 0; i < 8; i++ {
		got += e.Snippet
		if !e.More {
			break
		}
		e = parse(cliResult(t, true, "show", "example", id, "--offset", strconv.Itoa(e.Next)))
	}
	if got != body {
		t.Fatalf("wanted %d UTF8 bytes, got %d", len(body), len(got))
	}
	cliResult(t, false, "show", "example", id, "--offset", "3")
	writeSkillFixture(t, filepath.Join(root, target), "# 调试\nreplacement")
	cliResult(t, false, "show", "example", id)
	writeSkillFixture(t, filepath.Join(root, "knowledge/unrelated.md"), "other")
	cliResult(t, true, "index", root)
	if out := cliResult(t, true, "show", "example", id); !strings.Contains(out, "replacement") {
		t.Fatal(out)
	}
	writeSkillFixture(t, filepath.Join(root, "knowledge/index.md"), "completion changed")
	cliResult(t, false, "ask", "example", "调试")
	cliResult(t, false, "show", "example", id)
	writeSkillFixture(t, filepath.Join(root, "SKILL.md"), "preflight changed")
	cliResult(t, false, "ask", "example", "调试")
}

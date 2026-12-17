package episodes

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPipeline(t *testing.T) {
	a, b, d := t.TempDir(), t.TempDir(), t.TempDir()
	t.Chdir(a)
	t.Setenv("LITE_SKILL_HOME", d)
	t.Setenv("OTEL_SDK_DISABLED", "")
	t.Setenv("CODEX_ORCHESTRATOR_TELEMETRY", "")
	call := func(input, cmd string) string {
		var buf bytes.Buffer
		if e := Run(strings.Fields(cmd), strings.NewReader(input), &buf); e != nil {
			t.Fatal(cmd, e)
		}
		return buf.String()
	}
	hookEvent := func(name, source string) {
		call(fmt.Sprintf(`{"session_id":"private-session","turn_id":"one","cwd":%q,"source":%q,"hook_event_name":%q,"prompt":"never-persist-me","tool_input":"never-persist-me","tool_response":{"exit_code":0}}`, a, source, name), "collect observe")
	}
	call("", "collect enable")
	hookEvent("SessionStart", "resume")
	hookEvent("UserPromptSubmit", "")
	if strings.Contains(call("", "collect report"), "UserPromptSubmit") {
		t.Fatal("backfill")
	}
	hookEvent("SessionStart", "startup")
	hookEvent("UserPromptSubmit", "")
	hookEvent("UserPromptSubmit", "")
	hookEvent("PostToolUse", "")
	hookEvent("Stop", "")
	var status struct{ Episode string }
	json.Unmarshal([]byte(call("", "student status")), &status)
	if !strings.Contains(call("", "collect report"), `"UserPromptSubmit":1`) {
		t.Fatal("duplicate")
	}
	for i, k := range []string{"attempt", "failure", "attempt", "failure", "hint", "attempt", "failure", "demo", "teacher-pass", "teach-back", "verified", "transfer-pass"} {
		r := Record{Episode: status.Episode, ID: fmt.Sprint(i), Kind: k, Family: "null-check", Model: "luna", Receipt: digest(fmt.Sprint(i)), Reviewed: true}
		switch k {
		case "attempt":
			r.Task = "Preserve zero"
			r.Method = "test"
		case "failure":
			r.Method = "default"
			r.Cause = "falsy"
			r.Evidence = "zero failed"
		case "hint":
			r.Hint = "Compare zero and null"
		case "demo":
			r.Model = "gpt-6.3-astra"
			r.Explanation = "Zero is valid"
			r.Example = "v ?? 1"
			r.Check = "test"
			r.Boundary = "nullish"
			r.Counterexample = "empty input"
		case "teach-back":
			r.Explanation = "Falsy values also include zero"
			r.Example = "v ?? 2"
		default:
			r.Independent = true
			r.Variation = "different case"
			r.Evidence = "independent"
			r.Check = "test"
		}
		data, _ := json.Marshal(r)
		got := call(string(data), "student record")
		if got != call(string(data), "student record") {
			t.Fatal("replay")
		}
		if k == "verified" && !strings.Contains(call("", "dataset stats"), "pending") {
			t.Fatal("premature transfer")
		}
	}
	out := filepath.Join(d, "out")
	if err := Run([]string{"dataset", "export", out}, strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, split("null-check")+".jsonl"))
	var row sample
	if err != nil || json.Unmarshal(data, &row) != nil || row.Outcome != "transfer-pass" {
		t.Fatal(err, string(data))
	}
	t.Chdir(b)
	if strings.Contains(call("", "collect report"), "SessionStart") {
		t.Fatal("cross-project")
	}
	t.Chdir(a)
	call("", "collect disable")
	hookEvent("Interrupt", "")
	if strings.Contains(call("", "collect report"), "Interrupt") {
		t.Fatal("disabled")
	}
	filepath.Walk(d, func(p string, i os.FileInfo, e error) error {
		if e != nil {
			t.Fatal(e)
		}
		if !i.IsDir() {
			v, _ := os.ReadFile(p)
			for _, s := range []string{"never-persist-me", "private-session"} {
				if bytes.Contains(v, []byte(s)) {
					t.Fatal("leak")
				}
			}
		}
		return nil
	})
	call("", "collect purge --confirm")
	if strings.Contains(call("", "collect report"), "SessionStart") {
		t.Fatal("purge")
	}
}
func TestGuard(t *testing.T) {
	r := Record{Episode: digest("a"), ID: "a", Family: "foo", Model: "luna", Receipt: digest("b"), Kind: "attempt", Task: "example", Method: "test", Reviewed: true}
	if !r.valid() {
		t.Fatal("valid record rejected")
	}
	for _, v := range []string{"Bearer abc", "password=foo", "a@b.com", "sk-proj-123456789012345678901234567890"} {
		r.Task = v
		if r.valid() {
			t.Fatal("unsafe content")
		}
	}
	r.Task = "ok"
	r.Kind = "verified"
	r.Check = "test"
	r.Evidence = "ok"
	if _, e := replay([]Record{r}); e == nil {
		t.Fatal("verification without attempt")
	}
}

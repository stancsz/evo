package transfer

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture() Request {
	r := Request{Scope: Scope{"", "editor", "1", "win", "gpt-6.1-terra", "high"}, Suite: "frozen"}
	for i := 0; i < 24; i++ {
		level := "L3"
		if i < 4 {
			level = []string{"L1", "L2", "L4", "repeat"}[i]
		}
		a := func(m string, score, cost float64) Attempt {
			id := fmt.Sprint(i, "-", score)
			return Attempt{id, m, "high", id, id, "artifact", true, true, true, false, []float64{score, score, score, score, score, score, score, score}, &cost}
		}
		r.Trials = append(r.Trials, Trial{fmt.Sprint(i), fmt.Sprint(i), fmt.Sprint(i), "blind", "qa", "evidence", true, true, true, a("gpt-6.1-terra", 80, 1), a("gpt-6.1-terra", 94, 2), a("gpt-6.3-astra", 96, 4)})
		r.Trials[i].Level = level
	}
	return r
}
func TestReject(t *testing.T) {
	for i, change := range []func(*Trial){
		func(x *Trial) { x.Taught.Assisted = true }, func(x *Trial) { x.Taught.Session = x.Teacher.Session }, func(x *Trial) { x.Taught.USD = nil }, func(x *Trial) { x.Taught.Model = "@preset/auto" }, func(x *Trial) { x.DesktopVerified = false }, func(x *Trial) { x.Taught.HardPass = false }, func(x *Trial) { x.Taught.Isolated = false }, func(x *Trial) { x.Blind = false }, func(x *Trial) { x.Taught.Scores[0] = 84 }, func(x *Trial) { x.BriefHash = "1" },
	} {
		r := fixture()
		change(&r.Trials[0])
		if evaluate(r).Pass {
			t.Fatal(i)
		}
	}
	r := fixture()
	r.Trials = r.Trials[:23]
	if evaluate(r).Pass {
		t.Fatal("short")
	}
}
func TestJourney(t *testing.T) {
	dir := t.TempDir()
	for _, k := range []string{"USERPROFILE", "HOME"} {
		t.Setenv(k, dir)
	}
	t.Setenv("CODEX_ORCHESTRATOR_TELEMETRY", "on")
	r := fixture()
	r.Project = dir
	call := func(a string, ok bool) string {
		t.Helper()
		b, _ := json.Marshal(r)
		var out bytes.Buffer
		e := Command(a, bytes.NewReader(b), &out)
		if (e == nil) != ok {
			t.Fatal(a, e)
		}
		return out.String()
	}
	ev, _ := json.Marshal(map[string]string{"cwd": dir, "hook_event_name": "SubagentStop", "agent_id": "child", "session_id": "session", "actual_model": "gpt-6.3-astra", "prompt": "secret"})
	for range 2 {
		if e := Observe(bytes.NewReader(ev), new(bytes.Buffer)); e != nil {
			t.Fatal(e)
		}
	}
	var pending []Contribution
	if json.Unmarshal([]byte(call("inbox", true)), &pending) != nil || len(pending) != 1 {
		t.Fatal("hook")
	}
	r.Source = Contribution{pending[0].ID, "child", "gpt-6.3-astra", "receipt", "private-before", "hidden-answer", "diff", "accepted", ""}
	call("capture", true)
	call("capture", true)
	if strings.Contains(call("inbox", true), "child") {
		t.Fatal("not drained")
	}
	r.Lesson = Lesson{"teaching", "signals", "checks", "boundary", "recovery", "example", "avoid", nil}
	var state State
	json.Unmarshal([]byte(call("distill", true)), &state)
	r.Digest = state.Digest
	call("recall", false)
	for _, arm := range []string{"baseline", "taught", "teacher"} {
		r.Arm = arm
		r.Brief = "try"
		r.Run = arm
		out := call("reproduce", true)
		if strings.Contains(out, "hidden-answer") || strings.Contains(out, "teaching") != (arm == "taught") {
			t.Fatal(out)
		}
		call("reproduce", false)
	}
	for i, tcase := range r.Trials {
		r.Brief = "case " + tcase.ID
		r.Trials[i].BriefHash = hash(r.Brief)
		for arm, x := range map[string]Attempt{"taught": tcase.Taught, "baseline": tcase.Baseline, "teacher": tcase.Teacher} {
			r.Arm = arm
			r.Run = x.Run
			call("reproduce", true)
		}
	}
	r.Run = "taught"
	r.Practice = Practice{Student: r.Model, Session: "practice", Blocker: "failed", Evidence: "test"}
	call("stuck", true)
	call("stuck", false)
	r.Practice.Hint = "check sentinel"
	r.Practice.Receipt = "receipt"
	r.Practice.Coach = "gpt-6.2-sol"
	call("hint", true)
	r.Practice.Grade = "pass"
	r.Practice.Artifact = "artifact"
	call("grade", false)
	r.Practice.Coach = "gpt-6.3-astra"
	if !strings.Contains(call("grade", true), "\"Assisted\":true") {
		t.Fatal("lost hint")
	}
	r.Run = r.Trials[0].Taught.Run
	r.Practice.Session = r.Trials[0].Taught.Session
	call("grade", true)
	p := evaluate(r)
	if !p.Pass {
		t.Fatal(p)
	}
	r.Review = p.Binding
	call("qualify", false)
	pub, priv, _ := ed25519.GenerateKey(nil)
	h, _ := home()
	if e := os.WriteFile(filepath.Join(h, "reviewer.pub"), []byte(hex.EncodeToString(pub)), 0600); e != nil {
		t.Fatal(e)
	}
	r.Signature = hex.EncodeToString(ed25519.Sign(priv, []byte(p.Binding)))
	call("qualify", true)
	call("active", true)
	// A second signed release can be suspended without removing the first.
	original := r
	r.Version = "2"
	r.Lesson.Method += " v2"
	r.Signature = ""
	r.Review = ""
	json.Unmarshal([]byte(call("distill", true)), &state)
	r.Digest = state.Digest
	r.Trials = append([]Trial(nil), r.Trials...)
	for j := range r.Trials {
		tc := &r.Trials[j]
		r.Brief = "case " + tc.ID
		for arm, x := range map[string]*Attempt{"baseline": &tc.Baseline, "taught": &tc.Taught, "teacher": &tc.Teacher} {
			x.Run += "v2"
			x.Session += "v2"
			x.Receipt += "v2"
			r.Run = x.Run
			r.Arm = arm
			call("reproduce", true)
		}
	}
	r.Run = r.Trials[0].Taught.Run
	r.Practice.Session = r.Trials[0].Taught.Session
	call("grade", true)
	p2 := evaluate(r)
	r.Review = p2.Binding
	r.Signature = hex.EncodeToString(ed25519.Sign(priv, []byte(p2.Binding)))
	call("qualify", true)
	if !strings.Contains(call("active", true), `"version":"2"`) {
		t.Fatal("missing new release")
	}
	r.Reason = "critical"
	call("suspend", true)
	if !strings.Contains(call("active", true), `"version":"1"`) {
		t.Fatal("missing fallback")
	}
	r = original
	call("recall", true)
	r.Model = "luna"
	call("recall", false)
	r.Model = "gpt-6.1-terra"
	r.Project = filepath.Join(dir, "other")
	call("recall", false)
	r.Project = dir
	r.Outcome = "fail"
	r.Reason = "screen"
	r.Run = "1"
	call("feedback", true)
	call("feedback", false)
	r.Run = "2"
	call("feedback", true)
	call("recall", false)
}

package transfer

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// These checks call production decision functions with independently specified
// outcomes. More expensive fault injection and process replay run in go test.
type Check struct {
	Method, Name string
	Pass         bool
}

func decisionChecks() []Check {
	var out []Check
	add := func(method, name string, pass bool) { out = append(out, Check{method, name, pass}) }
	keys := [][]string{{"accept", "accept", "ignore"}, {"retain", "retain", "clear"}, {"emphasize", "emphasize", "equal"}, {"ask", "ask", "allow"}, {"escape", "escape", "copy"}}
	for n, d := range domains() {
		for j, c := range d.Cases {
			got := decide(d.Rule, c.Facts, true)
			absent := decide(d.Rule, c.Facts, false)
			add("transfer", d.Rule.ID+"/"+c.Kind, got == keys[n][j] && (absent != got) == (j != 2))
		}
	}
	c := Curriculum{Dimension: "layout", Cases: []Case{{"A", map[string]string{"actions": "1", "color": "red"}}, {"B", map[string]string{"actions": "5", "color": "red"}}}, Key: &Answer{"A", "actions", "reduce"}}
	for _, v := range []struct {
		name   string
		answer Answer
		want   bool
	}{
		{"correct", Answer{"A", "actions", "reduce"}, true}, {"wrong-choice", Answer{"B", "actions", "reduce"}, false},
		{"distractor", Answer{"A", "color", "reduce"}, false}, {"wrong-fix", Answer{"A", "actions", "enlarge"}, false},
		{"empty", Answer{}, false}, {"no-evidence", Answer{"A", "", "reduce"}, false},
	} {
		add("comparison", v.name, correctAnswer(c, v.answer) == v.want)
	}
	c.Cases[0], c.Cases[1] = c.Cases[1], c.Cases[0]
	add("comparison", "reordered", correctAnswer(c, Answer{"A", "actions", "reduce"}))
	c.Cases[0].Facts["color"] = "green"
	add("comparison", "new-color", correctAnswer(c, Answer{"A", "actions", "reduce"}))
	c.Cases[0].ID = "Z"
	add("comparison", "renamed", correctAnswer(c, Answer{"A", "actions", "reduce"}))
	c.Cases[0].Facts["actions"] = "1"
	add("comparison", "no-difference", !c.valid())
	c.Cases[0].ID = "A"
	c.Cases[0].Facts["actions"] = "5"
	add("comparison", "duplicate-id", !c.valid())
	for _, v := range []struct {
		decision, outcome string
		proof             bool
		want              string
	}{
		{"ready", "pass", false, "accurate"}, {"ready", "fail", false, "overconfident"}, {"help", "pass", false, "uncertain"}, {"help", "fail", false, "gap-recognized"}, {"help", "pass", true, "unnecessary-help"}, {"verify", "fail", false, "gap-recognized"}, {"verify", "pass", false, "uncertain"}, {"ready", "unknown", false, "unknown"},
	} {
		add("calibration", fmt.Sprint(v.decision, "/", v.outcome, "/", v.proof), calibration(&Assessment{Decision: v.decision}, v.outcome, v.proof) == v.want)
	}
	a := Assessment{Verified: []string{"test"}, Confidence: "high", Decision: "ready"}
	add("calibration", "missing-proof", !a.sufficient([]string{"screenshot"}))
	add("calibration", "verified", a.valid() && a.sufficient([]string{"test"}))
	a.Missing = []string{"output"}
	add("calibration", "missing-output", !a.sufficient(nil))
	a.Unverified = []string{"test"}
	add("calibration", "contradiction", !a.valid())
	add("calibration", "legacy", calibration(nil, "pass", false) == "unknown")
	for level := 0; level <= 5; level++ {
		var d Dimension
		x := Observation{Task: "A", Level: level, Verdict: "pass"}
		d.record(x, 1)
		d.record(x, 2)
		add("support", fmt.Sprint("repeat-", level), d.NextLevel == level)
		x.Task = "B"
		d.record(x, 3)
		add("support", fmt.Sprint("fade-", level), d.NextLevel == max(0, level-1))
		x.Verdict = "fail"
		d.record(x, 4)
		d.record(x, 5)
		add("support", fmt.Sprint("escalate-", level), d.NextLevel == min(5, level+1))
	}
	ds := []Dimension{{Name: "critical", Critical: true}, {Name: "repeat", failures: 2}, {Name: "blind", Overconfident: 1}, {Name: "help", RepeatedHelp: 1}, {Name: "review", Attempts: 1}, {Name: "new"}}
	for i := range ds {
		for j := i + 1; j < len(ds); j++ {
			pair := []Dimension{ds[j], ds[i]}
			rank(pair)
			add("drill", ds[i].Name+"/"+ds[j].Name, pair[0].Name == ds[i].Name)
		}
	}
	return out
}
func suite(out io.Writer) error {
	checks := decisionChecks()
	for _, c := range checks {
		if !c.Pass {
			return fmt.Errorf("%s/%s failed", c.Method, c.Name)
		}
	}
	j, err := journeys()
	if err != nil {
		return err
	}
	v, e := simulate()
	if e != nil {
		return e
	}
	d, e := os.MkdirTemp("", "lite-diagnose-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(d)
	path := filepath.Join(d, "private.db")
	if inspect(path).Status != "degraded" {
		return invalid
	}
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		return invalid
	}
	if e = os.WriteFile(path, []byte("invalid fixture"), 0600); e != nil {
		return e
	}
	if inspect(path).Status != "degraded" {
		return invalid
	}
	return json.NewEncoder(out).Encode(map[string]any{"checks": checks, "journeys": j, "workflow": v, "diagnostics": "missing and corrupt store detected", "live_providers": false})
}

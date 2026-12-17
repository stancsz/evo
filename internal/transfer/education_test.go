package transfer

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func lessonCases() *Curriculum {
	return &Curriculum{Dimension: "visibility", Required: []string{"render"}, Cases: []Case{{"A", map[string]string{"primary": "1", "color": "green"}}, {"B", map[string]string{"primary": "4", "color": "green"}}}, Key: &Answer{"A", "primary", "demote secondary actions"}}
}
func TestComparison(t *testing.T) {
	d := t.TempDir()
	db, err := openAt(filepath.Join(d, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	i := demo(d)
	i.Curriculum = lessonCases()
	run := func(a string, ok bool) any {
		t.Helper()
		v, e := step(db, a, i)
		if (e == nil) != ok {
			t.Fatal(a, e)
		}
		return v
	}
	i.Digest = run("teach", true).(Flow).Digest
	b, _ := json.Marshal(run("next", true))
	if strings.Contains(string(b), "demote") {
		t.Fatal("key exposed")
	}
	i.Event = Event{ID: "1", Session: "student-A", Actor: i.Model, Answer: i.Curriculum.Key, Evidence: "comparison"}
	run("compare", true)
	run("compare", true)
	i.Event = Event{ID: "2", Session: "student-A", Actor: i.Model, Assessment: &Assessment{Verified: []string{"render"}, Decision: "ready", Confidence: "high"}, Evidence: "screenshot"}
	run("assess", true)
	i.Event = Event{ID: "3", Session: "student-A", Actor: i.Model, Artifact: "patch", Evidence: "screenshot"}
	run("submit", true)
	i.Event = Event{ID: "4", Session: "student-A", Actor: astra, Receipt: "review", Outcome: "pass", Evidence: "checked"}
	run("review", true)
	p := run("profile", true).([]Dimension)
	if len(p) != 1 || p[0].Independent != 1 {
		t.Fatal(p)
	}
	i.Project = filepath.Join(d, "other")
	run("profile", false)
}

func TestMethods(t *testing.T) {
	for _, c := range decisionChecks() {
		t.Run(c.Method+"/"+c.Name, func(t *testing.T) {
			if !c.Pass {
				t.Fatal(c)
			}
		})
	}
}

func TestV2Journeys(t *testing.T) {
	for n, k := range []string{"near", "far", "contrast", "far", "near", "coached"} {
		t.Run(domains()[n%5].Rule.ID+"/"+k, func(t *testing.T) {
			if _, e := runLesson(n%5, k); e != nil {
				t.Fatal(e)
			}
		})
	}
}

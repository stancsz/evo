package transfer

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeneralization(t *testing.T) {
	d := t.TempDir()
	db, err := openAt(filepath.Join(d, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	i := demo(d)
	do := func(op string, ok bool) any {
		t.Helper()
		v, e := step(db, op, i)
		if (e == nil) != ok {
			t.Fatal(op, e)
		}
		return v
	}
	i.Digest = do("teach", true).(Flow).Digest
	var runs []string
	for _, kind := range []string{"near", "far", "contrast", "leak", "wrong"} {
		i.Run = kind
		i.Brief = "task " + kind
		i.Event = Event{Session: kind}
		rule := "match"
		if kind == "contrast" {
			rule = "reject"
		}
		i.Challenge = &Challenge{kind, "private-canary-123456", rule, "observed"}
		if kind == "wrong" || kind == "leak" {
			i.Challenge.Kind = "near"
		}
		do("practice", true)
		a := do("next", true).(Action)
		b, _ := json.Marshal(a)
		if a.Operation != "choose" || strings.Contains(string(b), i.Challenge.Marker) {
			t.Fatal(string(b))
		}
		i.Event = Event{ID: "a", Session: kind, Actor: i.Model, Rule: rule, Evidence: "criterion", Artifact: "file"}
		do("submit", false)
		if kind == "leak" {
			i.Event.Evidence = i.Challenge.Marker
			if do("choose", true).(Flow).Grade != "leak" {
				t.Fatal("leak")
			}
			continue
		}
		if kind == "wrong" {
			i.Event.Rule = "incorrect"
		}
		do("choose", true)
		i.Event.ID = "b"
		i.Event.Effect = "observed"
		do("submit", true)
		i.Event = Event{ID: "c", Session: kind, Actor: astra, Receipt: "review" + kind, Evidence: "verified", Outcome: "pass"}
		do("review", kind != "wrong")
		if kind != "wrong" {
			runs = append(runs, kind)
		}
	}
	i.Comparisons = runs
	do("generalize", true)
	i.Comparisons = []string{"near", "far", "far"}
	do("generalize", false)
	if _, e := contrast(i.Lesson, i.Lesson); e == nil {
		t.Fatal("missing correction passed")
	}
}

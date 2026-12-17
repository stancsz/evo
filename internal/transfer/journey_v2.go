package transfer

import (
	"fmt"
	"os"
	"path/filepath"
)

// runLesson drives the same event and storage boundaries as a trusted host.
// The expected effect is defined by the fixture, independent of decide.
func runLesson(n int, kind string) (string, error) {
	dir, e := os.MkdirTemp("", "lite-v2-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "test.db")
	db, e := openAt(path)
	if e != nil {
		return "", e
	}
	defer db.Close()
	d := domains()[n]
	i := demo(dir)
	i.Skill = d.Rule.ID
	i.Lesson.Principle = &d.Rule
	c := d.Cases[0]
	if kind == "far" {
		c = d.Cases[1]
	} else if kind == "contrast" {
		c = d.Cases[2]
	}
	i.Curriculum = &Curriculum{Dimension: d.Rule.ID, Required: []string{"artifact-check"}, Principle: &d.Rule, Facts: c.Facts,
		Cases: []Case{{"a", map[string]string{"valid": "yes", "style": "same"}}, {"b", map[string]string{"valid": "no", "style": "same"}}}, Key: &Answer{"a", "valid", "restore invariant"}}
	v, e := step(db, "teach", i)
	if e != nil {
		return "", e
	}
	i.Digest = v.(Flow).Digest
	id := 0
	send := func(action string, event Event) error {
		id++
		event.ID = fmt.Sprint(id)
		event.Session = "student-A"
		if event.Actor == "" {
			event.Actor = i.Model
		}
		event.Evidence = "fixture"
		i.Event = event
		_, err := step(db, action, i)
		return err
	}
	if kind == "coached" {
		if e = send("compare", Event{Answer: &Answer{"a", "style", "change color"}}); e != nil {
			return "", e
		}
		v, e = step(db, "next", i)
		if e != nil || v.(Action).Model != astra {
			return "", invalid
		}
		if e = send("respond", Event{Actor: astra, Support: "diagnosis", Hint: "Check the invariant", Receipt: "teacher"}); e != nil {
			return "", e
		}
		if e = send("resume", Event{}); e != nil {
			return "", e
		}
	}
	for _, x := range []Event{
		{Action: "compare", Answer: &Answer{"a", "valid", "restore invariant"}},
		{Action: "choose", Rule: d.Rule.ID},
		{Action: "assess", Assessment: &Assessment{Verified: []string{"artifact-check"}, Confidence: "high", Decision: "ready"}},
		{Action: "submit", Effect: c.Want, Artifact: "work"},
		{Action: "review", Actor: astra, Receipt: "verified", Outcome: "pass"},
	} {
		if e = send(x.Action, x); e != nil {
			return "", fmt.Errorf("%s: %w", x.Action, e)
		}
	}
	if kind == "coached" {
		for _, x := range scenario()[10:] {
			if e = send(x.Action, x); e != nil {
				return "", e
			}
		}
	}
	v, e = step(db, "profile", i)
	if e != nil {
		return "", e
	}
	p := v.([]Dimension)
	if len(p) != 1 || p[0].Attempts != 1 {
		return "", invalid
	}
	if kind == "coached" {
		if p[0].Independent != 0 || p[0].TeacherUses != 1 {
			return "", invalid
		}
	} else if p[0].Independent != 1 {
		return "", invalid
	}
	if _, e = step(db, "drill", i); e != nil {
		return "", e
	}
	if inspect(path).Status != "healthy" {
		return "", invalid
	}
	return d.Rule.ID + "/" + kind, nil
}
func journeys() ([]string, error) {
	var names []string
	for n, kind := range []string{"near", "far", "contrast", "far", "near", "coached"} {
		name, e := runLesson(n%5, kind)
		if e != nil {
			return nil, e
		}
		names = append(names, name)
	}
	return names, nil
}

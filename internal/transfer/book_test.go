package transfer

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestBook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trial.db")
	n := 0
	step := func(op, user string, e BookEvent, ok bool) any {
		t.Helper()
		n++
		db, err := openAt(path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		e.Action = op
		e.Session = user
		e.Project = "p"
		e.Lab = "l"
		if e.ID != "read" {
			e.ID = fmt.Sprint(n)
			e.Evidence = "receipt"
		} else {
			e.ID = ""
		}
		v, err := bookStep(db, e)
		if (err == nil) != ok {
			t.Fatalf("%d %s %v", n, op, err)
		}
		return v
	}
	step("materials", "teacher", BookEvent{Book: "src"}, true)
	step("notes", "student", BookEvent{Notes: "wiki", Decision: "keep"}, true)
	step("exam", "x", BookEvent{Book: "src", Arm: "A"}, false)
	step("rehearse", "student", BookEvent{}, true)
	step("mastery", "qa", BookEvent{Pass: true}, false)
	step("rehearse", "student", BookEvent{Blank: true, Pass: true}, true)
	step("mastery", "qa", BookEvent{Pass: true}, true)
	step("notes", "student", BookEvent{Notes: "changed", Decision: "discard"}, false)
	step("exam", "x", BookEvent{Book: "src", Arm: "A", Notes: "wiki"}, false)
	step("exam", "x", BookEvent{Book: "src", Arm: "A"}, true)
	step("exam", "x", BookEvent{Book: "src", Arm: "B", Notes: "wiki"}, false)
	step("exam", "y", BookEvent{Book: "src", Arm: "B", Notes: "wiki"}, true)
	step("notes", "x", BookEvent{ID: "read"}, false)
	if step("notes", "y", BookEvent{ID: "read"}, true) != "wiki" {
		t.Fatal()
	}
	for i := 0; i < 4; i++ {
		step("consult", "x", BookEvent{Arm: "A", Question: "q", Answer: "a", Applied: "fix", Decision: "keep", Level: 2}, i < 3)
	}
	step("impact", "lead", BookEvent{ID: "read"}, false)
	a := BookEvent{Arm: "A", Book: "src", Scores: []int{25, 25, 15, 15, 10, 0}, Seconds: 1201}
	step("exam", "x", a, false)
	a.Seconds = 1200
	step("exam", "x", a, true)
	a.Arm = "B"
	step("exam", "y", a, false)
	a.Notes = "wiki"
	a.Scores[5] = 10
	step("exam", "y", a, true)
	if step("impact", "lead", BookEvent{ID: "read"}, true).(map[string]any)["delta"] != 10 {
		t.Fatal()
	}
}

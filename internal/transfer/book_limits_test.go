package transfer

import "testing"

func TestBookLimits(t *testing.T) {
	for _, tc := range []struct {
		name  string
		event BookEvent
	}{
		{"teacher notes", BookEvent{Session: "teacher", Action: "notes", Decision: "keep", Notes: "x"}},
		{"fourth round", BookEvent{Session: "student", Action: "rehearse"}},
		{"self grade", BookEvent{Session: "student", Action: "mastery", Pass: true}},
		{"critical blank", BookEvent{Session: "reviewer", Action: "mastery", Pass: true}},
		{"wrong student", BookEvent{Session: "other", Action: "rehearse"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := BookState{Teacher: "teacher", Student: "student", Rounds: 3, Events: []BookEvent{{Action: "rehearse", Blank: true, Pass: true, Critical: true}}}
			if s.record(tc.event) == nil {
				t.Fatal("unexpected acceptance")
			}
		})
	}
	for _, level := range []int{0, 1, 2, 3, 4} {
		a := &BookAttempt{Session: "candidate"}
		s := BookState{Book: "book", Mastered: true, Arms: map[string]*BookAttempt{"A": a}}
		if level > 0 {
			e := BookEvent{Session: "candidate", Arm: "A", Action: "consult", Level: level, Question: "q", Answer: "a", Applied: "fix", Decision: "keep"}
			if s.record(e) != nil {
				t.Fatal(level)
			}
			if level == 4 && s.record(e) == nil {
				t.Fatal("late consultation")
			}
		}
		e := BookEvent{Session: "candidate", Action: "exam", Arm: "A", Book: "book", Seconds: 60, Scores: []int{26, 25, 15, 15, 10, 10}}
		if s.record(e) == nil {
			t.Fatal("overflow")
		}
		e.Scores[0] = 25
		if s.record(e) != nil || a.Passed != (level < 4) || s.record(e) == nil {
			t.Fatal(level)
		}
	}
}

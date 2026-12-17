package transfer

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

// All external execution is a hand-off. The driver has no network or process adapter.
func Workflow(action string, in io.Reader, out io.Writer) error {
	switch action {
	case "materials", "notes", "rehearse", "mastery", "exam", "consult", "impact":
		return bookCommand(action, in, out)
	}
	if action == "simulate-all" {
		return suite(out)
	}
	if action == "simulate" {
		result, e := simulate()
		if e != nil {
			return e
		}
		return json.NewEncoder(out).Encode(result)
	}
	if action == "recover" {
		return fmt.Errorf("use doctor and recovery plan for a held run")
	}
	var i Input
	buf, err := io.ReadAll(io.LimitReader(in, 1<<20))
	if err != nil || len(buf) >= 1<<20 {
		return invalid
	}
	dec := json.NewDecoder(bytes.NewReader(buf))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&i); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return invalid
	}
	db, e := open()
	if e != nil {
		return e
	}
	defer db.Close()
	v, e := step(db, action, i)
	if e != nil {
		return e
	}
	return json.NewEncoder(out).Encode(v)
}
func step(db *sql.DB, a string, i Input) (any, error) {
	tx, e := db.Begin()
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	v, e := transact(tx, a, i)
	if e != nil {
		return nil, e
	}
	return v, tx.Commit()
}
func demo(project string) Input {
	return Input{Scope: Scope{project, "save-as", "1", "local", "gpt-6-luna", "high"},
		Task: "demo", Run: "first", Brief: "Resolve a pending save.", Event: Event{Session: "student-A"},
		Source: Contribution{"mock-source", "teacher", astra, "mock-teacher", "before", "after", "match identity", "accepted", ""},
		Lesson: Lesson{"Match the request", "Pending ID", "Check stale callbacks", "Single pending operation", "Retry", "Matching completion", "Stale callback", nil}}
}
func scenario() []Event {
	return []Event{
		{Action: "help", Kind: "direction", Expected: "commit", Observed: "ignored", Attempted: "checked ID", Evidence: "zero", CanVerify: true},
		{Action: "respond", Actor: "advisor", Hint: "Check the absence sentinel.", Receipt: "hint1"},
		{Action: "resume"},
		{Action: "submit", Artifact: "patch", Evidence: "cases"},
		{Action: "review", Actor: astra, Receipt: "grade1", Outcome: "pass", Evidence: "8/8"},
		{Action: "teach-back", Back: &TeachBack{"ID absent", "use explicit check", "zero", "boundary test", "Reject all falsy IDs", "pending IDs", nil}},
		{Action: "review-back", Actor: astra, Receipt: "review1", Evidence: "zero valid", Outcome: "fail", Hint: "Contrast zero with null."},
		{Action: "resume"},
		{Action: "submit", Artifact: "patch2", Evidence: "cases2"},
		{Action: "review", Actor: astra, Receipt: "grade2", Outcome: "pass", Evidence: "8/8"},
		{Action: "teach-back", Back: &TeachBack{"Falsy means absent", "Compare against null", "Zero is valid", "Test zero and null", "Reject only null", "Null sentinel only", &domains()[0].Rule}},
		{Action: "review-back", Actor: astra, Receipt: "review2", Evidence: "correct", Outcome: "pass"},
		{Action: "revise", Actor: "host", NextVersion: "2"},
	}
}
func simulate() (any, error) {
	// A random, disposable home, no user DB, signing authority or provider configuration.
	d, e := os.MkdirTemp("", "lite-mock-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(d)
	return replay(d, true)
}
func replay(d string, reopen bool) (any, error) {
	path := filepath.Join(d, "mock.db")
	db, e := openAt(path)
	if e != nil {
		return nil, e
	}
	defer func() {
		if db != nil {
			db.Close()
		}
	}()
	i := demo(d)
	v, e := step(db, "teach", i)
	if e != nil {
		return nil, e
	}
	f := v.(Flow)
	i.Digest = f.Digest
	trace := []string{f.Phase}
	calls := map[string]int{}
	for n, event := range scenario() {
		if reopen && n == 2 {
			db.Close()
			db, e = openAt(path)
			if e != nil {
				return nil, e
			}
		}
		request, e := step(db, "next", i)
		if e != nil {
			return nil, e
		}
		a := request.(Action)
		switch a.Adapter {
		case "spot-advisor", "host", "native", "offload", "local-wiki", "second-brain":
			calls[a.Adapter]++
		default:
			return nil, invalid
		}
		event.ID = strconv.Itoa(n)
		event.Session = f.Session
		if event.Actor == "" {
			event.Actor = f.Model
		}
		i.Event = event
		v, e = step(db, event.Action, i)
		if e != nil {
			return nil, fmt.Errorf("event %d: %w", n, e)
		}
		f = v.(Flow)
		trace = append(trace, f.Phase)
	}
	if f.Revision != "2" || !f.Assisted || f.Session != "student-A" {
		return nil, invalid
	}
	i.Version = "2"
	i.Run = "fresh"
	i.Event = Event{Session: "student-B"}
	var s State
	tx, e := db.Begin()
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = get(tx, hash(d)+"/state/"+hash(i.Scope), &s); e != nil {
		return nil, e
	}
	if s.Status != "candidate" || s.Digest == f.Digest {
		return nil, invalid
	}
	tx.Rollback()
	comparisons, e := contrast(i.Lesson, s.Lesson)
	if e != nil {
		return nil, e
	}
	i.Digest = s.Digest
	if _, e = step(db, "practice", i); e != nil {
		return nil, e
	}
	for _, ev := range []Event{
		{ID: "new", Action: "submit", Actor: i.Model, Session: "student-B", Artifact: "fresh-patch", Evidence: "cases"},
		{ID: "check", Action: "review", Actor: astra, Session: "student-B", Outcome: "pass", Evidence: "pass", Receipt: "mock-review"},
	} {
		i.Event = ev
		v, e = step(db, ev.Action, i)
		if e != nil {
			return nil, e
		}
	}
	second := v.(Flow)
	if second.Assisted || second.Grade != "pass" {
		return nil, invalid
	}
	// Only the disposable simulator has this namespace.
	tx, e = db.Begin()
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if second.Session == f.Session || second.Digest != s.Digest || second.Phase != "completed" {
		return nil, invalid
	}
	if e = put(tx, "simulation/active", second.Digest, false); e != nil {
		return nil, e
	}
	var chosen string
	if e = get(tx, "simulation/active", &chosen); e != nil {
		return nil, e
	}
	if _, e = active(tx, i.Scope); e != sql.ErrNoRows {
		return nil, invalid
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	return map[string]any{"mode": "mock", "timeline": trace, "revision": f.Revision, "assisted": f.Assisted, "fresh_grade": second.Grade, "lesson": s.Lesson, "mock_active": chosen == s.Digest, "comparisons": comparisons, "mock_requests": calls, "production_qualified": false, "provider_calls": 0}, nil
}

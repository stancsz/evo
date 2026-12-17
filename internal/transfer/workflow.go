package transfer

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Event is a host-delivered observation. The engine never starts a provider.
type Event struct {
	Answer                                                           *Answer     `json:",omitempty"`
	Assessment                                                       *Assessment `json:",omitempty"`
	Counterfactual                                                   string      `json:",omitempty"`
	Critical                                                         bool        `json:",omitempty"`
	Rule, Effect, Support                                            string
	ID, Action, Session, Actor, Receipt, Evidence, Artifact, Outcome string
	Kind, Expected, Observed, Attempted, Hint                        string
	CanVerify                                                        bool
	Back                                                             *TeachBack
	NextVersion                                                      string
}
type TeachBack struct {
	Assumption, Correction, Recognition, Verification, Instruction, Applies string
	Principle                                                               *Principle `json:",omitempty"`
}
type Input struct {
	Curriculum  *Curriculum `json:",omitempty"`
	Challenge   *Challenge
	Comparisons []string
	Scope
	Task, Run, Brief, Digest string
	Source                   Contribution
	Lesson                   Lesson
	Event                    Event
	Level                    int
}
type Flow struct {
	Dimension                    string
	Assessment                   *Assessment
	Compared                     bool
	Probe, Rule, Effect, Support string
	Scope
	Task, Run, Brief, Digest, Phase, Channel, Session, Coach string
	Assisted                                                 bool
	Hints                                                    int
	Block                                                    Event
	LastHint, Artifact, Evidence, Grade, Revision, Pending   string
	Back                                                     *TeachBack
	Events                                                   []Event
}
type Action struct {
	ID, Phase, Adapter, Operation, Model, Session string
	Payload                                       any
}

const astra = "gpt-6.3-astra"
const sol = "gpt-6.2-sol"

var invalid = errors.New("invalid learning event, role or state")

func workflowKey(i Input) string { return hash(filepath.Clean(i.Project)) + "/flow/" + hash(i.Run) }
func studentChannel(m string) string {
	switch m {
	case "gpt-6-luna", "gpt-6.1-terra", sol:
		return "native"
	case "offload-auto":
		return "offload"
	}
	return ""
}
func (f Flow) next(l Lesson) Action {
	a := Action{ID: hash([]any{f.Run, f.Digest, len(f.Events)}), Phase: f.Phase, Session: f.Session, Adapter: "host"}
	switch f.Phase {
	case "practicing", "resuming", "teach-back":
		a.Adapter = f.Channel
		a.Operation = f.Phase
		if f.Phase == "practicing" && f.Probe != "" && f.Rule == "" {
			a.Operation = "choose"
		}
		a.Model = f.Model
		if f.Phase == "practicing" && len(f.Events) == 0 {
			a.Payload = map[string]any{"run": f.Run, "brief": f.Brief, "lesson": l}
		} else {
			a.Payload = f.LastHint
		}
	case "awaiting-help":
		a.Adapter = "native"
		a.Model = f.Coach
		a.Operation = "diagnose"
		switch f.Coach {
		case "advisor":
			a.Adapter = "spot-advisor"
			a.Operation = "one-hint"
		case "wiki":
			a.Adapter = "local-wiki"
			a.Operation = "lookup"
		case "brain":
			a.Adapter = "second-brain"
			a.Operation = "project-recall"
		case "host":
			a.Adapter = "host"
			a.Operation = "clarify-or-repair"
		case "lead":
			a.Adapter = "host"
			a.Operation = "reassess-or-takeover"
		}
		a.Payload = map[string]string{"goal": f.Brief, "expected": f.Block.Expected, "observed": f.Block.Observed, "attempted": f.Block.Attempted, "evidence": f.Block.Evidence}
	case "review", "review-back":
		a.Adapter = "native"
		a.Model = astra
		a.Operation = f.Phase
		a.Payload = map[string]any{"rule": f.Rule, "effect": f.Effect, "artifact": f.Artifact, "checks": l.Checks, "evidence": f.Evidence, "teach_back": f.Back}
	case "held":
		a.Operation = "reconcile"
	case "revise":
		a.Operation = "revise"
		a.Payload = map[string]any{"NextVersion": f.Version + "-" + hash(f.Back)[:8], "Patch": f.Back}
	default:
		a.Operation = "stop"
	}
	return a
}
func route(e Event, hints int, student string) string {
	if hints >= 2 {
		return "lead"
	}
	switch e.Kind {
	case "judgment", "perception", "capability":
		return astra
	case "tool", "requirement":
		return "host"
	case "knowledge", "retrieval":
		if hints == 0 {
			return "wiki"
		}
	case "project":
		if hints == 0 {
			return "brain"
		}
	case "direction", "execution":
	default:
		return ""
	}
	if e.CanVerify && hints == 0 {
		return "advisor"
	}
	if e.Kind == "execution" && student != sol && hints == 0 {
		return sol
	}
	return astra
}
func (f *Flow) transition(e Event) error {
	if !complete(e.ID, e.Action, e.Session, e.Actor) || e.Session != f.Session || f.Phase == "completed" || f.Phase == "cancelled" || f.Phase == "taken-over" {
		return invalid
	}
	student := e.Actor == f.Model
	teacher := e.Actor == astra && complete(e.Receipt, e.Evidence) && e.Receipt != f.Session
	switch e.Action {
	case "cancel", "takeover":
		if e.Actor != "host" || e.Evidence == "" {
			return invalid
		}
		f.Phase = "cancelled"
		if e.Action == "takeover" {
			f.Assisted = true
			f.Phase = "taken-over"
		}
	case "hold":
		if e.Actor != "host" || f.Phase == "held" || e.Evidence == "" {
			return invalid
		}
		f.Pending = f.Phase
		f.Phase = "held"
	case "recover":
		if e.Actor != "host" || f.Phase != "held" || e.Receipt == "" {
			return invalid
		}
		f.Phase = f.Pending
		f.Pending = ""
	case "help":
		if !student || f.Phase != "practicing" || !complete(e.Expected, e.Observed, e.Attempted, e.Evidence) {
			return invalid
		}
		f.Coach = route(e, f.Hints, f.Model)
		if f.Coach == "" {
			return invalid
		}
		f.Block = e
		f.Phase = "awaiting-help"
	case "choose":
		if !student || f.Probe == "" || f.Rule != "" || f.Phase != "practicing" || !complete(e.Rule, e.Evidence) {
			return invalid
		}
		f.Rule = e.Rule
	case "respond":
		if f.Phase != "awaiting-help" || e.Actor != f.Coach || !complete(e.Hint, e.Receipt) || len(e.Hint) > 1024 || f.Coach == "lead" {
			return invalid
		}
		f.Support = e.Support
		f.LastHint = e.Hint
		f.Hints++
		f.Assisted = true
		f.Phase = "resuming"
	case "resume":
		if !student || f.Phase != "resuming" {
			return invalid
		}
		f.Phase = "practicing"
	case "submit":
		if !student || f.Phase != "practicing" || !complete(e.Artifact, e.Evidence) {
			return invalid
		}
		if f.Probe != "" && (f.Rule == "" || e.Effect == "") {
			return invalid
		}
		f.Effect = e.Effect
		f.Artifact = e.Artifact
		f.Evidence = e.Evidence
		f.Phase = "review"
	case "review":
		if !teacher || f.Phase != "review" {
			return invalid
		}
		if e.Outcome == "pass" {
			f.Grade = "pass"
			if f.Assisted {
				f.Phase = "teach-back"
			} else {
				f.Phase = "completed"
			}
		} else if e.Outcome == "fail" && e.Hint != "" {
			f.correct(e)
		} else {
			return invalid
		}
	case "teach-back":
		b := e.Back
		if !student || f.Phase != "teach-back" || b == nil || !complete(b.Assumption, b.Correction, b.Recognition, b.Verification, b.Instruction, b.Applies) {
			return invalid
		}
		f.Back = b
		f.Phase = "review-back"
	case "review-back":
		if !teacher || f.Phase != "review-back" {
			return invalid
		}
		if e.Outcome == "pass" {
			f.Phase = "revise"
		} else if e.Outcome == "fail" && e.Hint != "" {
			f.correct(e)
		} else {
			return invalid
		}
	case "revise":
		if f.Phase != "revise" || e.Actor != "host" || e.NextVersion == "" || e.NextVersion == f.Version {
			return invalid
		}
		f.Revision = e.NextVersion
		f.Phase = "completed"
	default:
		return invalid
	}
	return nil
}
func (f *Flow) correct(e Event) {
	f.Assisted = true
	f.Support = e.Support
	f.LastHint = e.Hint
	f.Grade = ""
	f.Rule = ""
	f.Effect = ""
	f.Back = nil
	f.Hints++
	f.Phase = "resuming"
	if f.Hints > 2 {
		f.Coach = "lead"
		f.Block = e
		f.Phase = "awaiting-help"
	}
}
func transact(tx *sql.Tx, a string, i Input) (any, error) {
	if !filepath.IsAbs(i.Project) || !complete(i.Run) {
		return nil, invalid
	}
	i.Project = filepath.Clean(i.Project)
	k := workflowKey(i)
	prefix := hash(i.Project) + "/"
	var f Flow
	err := get(tx, k, &f)
	if a == "teach" || a == "practice" {
		if !complete(i.Task, i.Brief, i.Event.Session) || studentChannel(i.Model) == "" {
			return nil, invalid
		}
		if err == nil {
			var id string
			if get(tx, k+"/start", &id) == nil && id == hash(i) {
				return f, nil
			}
			return nil, invalid
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
		r := Request{Scope: i.Scope, Run: i.Run, Brief: i.Brief, Arm: "taught", Digest: i.Digest, Lesson: i.Lesson, Source: i.Source}
		if a == "teach" {
			if _, e := apply(tx, "capture", r); e != nil {
				return nil, e
			}
			v, e := apply(tx, "distill", r)
			if e != nil {
				return nil, e
			}
			r.Digest = v.(State).Digest
		}
		if _, e := apply(tx, "reproduce", r); e != nil {
			return nil, e
		}
		f = Flow{Scope: i.Scope, Run: i.Run, Task: i.Task, Brief: i.Brief, Session: i.Event.Session, Digest: r.Digest, Channel: studentChannel(i.Model), Phase: "practicing"}
		if c := i.Curriculum; c != nil {
			if !c.valid() {
				return nil, invalid
			}
			f.Dimension = c.Dimension
			if i.Challenge != nil && c.Principle != nil && (i.Challenge.ExpectedRule != c.Principle.ID || i.Challenge.ExpectedEffect != decide(*c.Principle, c.Facts, true)) {
				return nil, invalid
			}
			if i.Challenge != nil && (i.Challenge.leaks(c.Cases) || i.Challenge.leaks(c.Facts) || i.Challenge.leaks(c.Required)) {
				return nil, invalid
			}
			if err := put(tx, k+"/curriculum", c, false); err != nil {
				return nil, err
			}
		}
		if i.Curriculum != nil && i.Curriculum.Principle != nil {
			f.Probe = "principle"
		}
		if c := i.Challenge; c != nil {
			f.Probe = c.Kind
			var state State
			if !c.valid() || get(tx, prefix+"state/"+hash(f.Scope), &state) != nil || c.leaks(f.next(state.Lesson)) {
				return nil, invalid
			}
			if err := put(tx, k+"/challenge", c, false); err != nil {
				return nil, err
			}
		}
		if e := put(tx, prefix+"practice/"+hash(f.Run), Practice{Student: f.Model, Session: f.Session}, false); e != nil {
			return nil, e
		}
		if e := put(tx, k+"/start", hash(i), false); e != nil {
			return nil, e
		}
		if e := put(tx, prefix+"student/"+hash(f.Session), f.Run, false); e != nil {
			return nil, e
		}
		return f, put(tx, k, f, false)
	}
	if err != nil {
		return nil, err
	}
	if i.Digest != f.Digest || (i.Model != "" && i.Model != f.Model) || (i.Version != "" && i.Version != f.Version) || (i.Task != "" && i.Task != f.Task) || (i.Skill != "" && i.Skill != f.Skill) || (i.Effort != "" && i.Effort != f.Effort) || (i.Environment != "" && i.Environment != f.Environment) {
		return nil, invalid
	}
	key := prefix + "state/" + hash(f.Scope)
	var s State
	if e := get(tx, key, &s); e != nil || s.Digest != f.Digest {
		return nil, invalid
	}
	switch a {
	case "status":
		f.Events = nil
		return f, nil
	case "generalize":
		return f.generalization(tx, i.Comparisons)
	case "profile", "support", "drill":
		return profile(tx, f, a)
	case "history":
		return f.Events, nil
	case "report":
		return map[string]any{"phase": f.Phase, "hints": f.Hints, "support": f.Support, "probe": f.Probe, "assisted": f.Assisted, "student": f.Model, "route": f.Channel, "revision": f.Revision, "grade": f.Grade, "events": len(f.Events)}, nil
	case "next":
		if f.Dimension != "" {
			var c Curriculum
			if get(tx, k+"/curriculum", &c) != nil {
				return nil, invalid
			}
			return educationalAction(f, s.Lesson, c), nil
		}
		return f.next(s.Lesson), nil
	case "wiki":
		return markdown(f.Skill, s.Lesson, i.Level), nil
	case "patch":
		if f.Revision == "" {
			return nil, invalid
		}
		revised := f.Scope
		revised.Version = f.Revision
		var next State
		if e := get(tx, prefix+"state/"+hash(revised), &next); e != nil {
			return nil, e
		}
		return map[string]any{"from": f.Digest, "to": next.Digest, "version": f.Revision, "patch": f.Back, "status": next.Status}, nil
	}
	if a == "recover" {
		return nil, invalid
	}
	e := i.Event
	e.Action = a
	if a == "respond" || ((a == "review" || a == "review-back") && e.Outcome == "fail") {
		if e.Support == "" {
			e.Support = "unspecified"
		}
		switch e.Support {
		case "direction", "diagnosis", "demonstration", "solution", "unspecified":
		default:
			return nil, invalid
		}
		if f.Coach == "advisor" && a == "respond" && e.Support != "direction" && e.Support != "unspecified" {
			return nil, invalid
		}
	}
	if f.Probe != "" && f.Probe != "principle" {
		var c Challenge
		if get(tx, k+"/challenge", &c) != nil {
			return nil, invalid
		}
		if c.leaks(e) {
			f.Phase = "cancelled"
			f.Assisted = true
			f.Grade = "leak"
			if err := put(tx, prefix+"practice/"+hash(f.Run), Practice{Student: f.Model, Session: f.Session, Assisted: true, Grade: "leak"}, true); err != nil {
				return nil, err
			}
			return f, put(tx, k, f, true)
		}
		if a == "review" && e.Outcome == "pass" && (f.Rule != c.ExpectedRule || f.Effect != c.ExpectedEffect) {
			return nil, invalid
		}
	}
	if a == "revise" && e.NextVersion == "" && f.Back != nil {
		e.NextVersion = f.Version + "-" + hash(f.Back)[:8]
	}
	for _, prior := range f.Events {
		if prior.ID == e.ID {
			if a == "compare" {
				prior.Outcome = ""
			}
			if hash(prior) == hash(e) {
				return f, nil
			}
			return nil, invalid
		}
		if e.Receipt != "" && prior.Receipt == e.Receipt {
			return nil, invalid
		}
	}
	if a == "compare" {
		e.Outcome = ""
	}
	if f.Dimension != "" {
		err = education(tx, k, &f, &e)
	} else {
		err = f.transition(e)
	}
	if err != nil {
		return nil, err
	}
	f.Events = append(f.Events, e)
	if a == "revise" {
		var source string
		if err := get(tx, key+"/source", &source); err != nil {
			return nil, err
		}
		l := s.Lesson
		b := f.Back
		add := func(dst *string, v string) {
			if !strings.Contains(*dst, v) {
				*dst += "\n" + v
			}
		}
		add(&l.Method, b.Instruction)
		add(&l.Signals, b.Recognition)
		add(&l.Checks, b.Verification)
		add(&l.Boundaries, b.Applies)
		add(&l.Counterexample, b.Assumption)
		add(&l.Recovery, b.Correction)
		scope := f.Scope
		scope.Version = f.Revision
		if b.Principle != nil {
			l.Principle = b.Principle
		}
		if hash(l) == hash(s.Lesson) {
			f.Revision = f.Version
		} else {
			if _, err := apply(tx, "distill", Request{Scope: scope, Source: Contribution{ID: source}, Lesson: l}); err != nil {
				return nil, err
			}
			if err := put(tx, prefix+"state/"+hash(scope)+"/parent/"+hash(f.Run), []string{f.Digest, f.Run}, false); err != nil {
				return nil, err
			}
		}
	}
	p := Practice{Session: f.Session, Student: f.Model, Artifact: f.Artifact, Evidence: f.Evidence, Assisted: f.Assisted, Hints: f.Hints, Grade: f.Grade, Coach: astra}
	if e := put(tx, prefix+"practice/"+hash(f.Run), p, true); e != nil {
		return nil, e
	}
	return f, put(tx, k, f, true)
}
func markdown(skill string, l Lesson, level int) string {
	parts := []string{"# " + skill, "## Method\n" + l.Method + "\n## Checks\n" + l.Checks, "## Signals\n" + l.Signals + "\n## Limits\n" + l.Boundaries, "## Example\n" + l.Example + "\n## Avoid\n" + l.Counterexample, "## Recovery\n" + l.Recovery}
	return fmt.Sprintln(strings.Join(parts[:min(5, max(1, level+1))], "\n\n"))
}

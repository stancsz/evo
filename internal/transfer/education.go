package transfer

import (
	"database/sql"
	"encoding/json"
	"sort"
)

// Curriculum is optional. Keys stay on the host, outside the student payload.
type Curriculum struct {
	Principle *Principle
	Facts     map[string]string
	Dimension string
	Cases     []Case
	Key       *Answer
	Required  []string
}
type Case struct {
	ID    string
	Facts map[string]string
}
type Answer struct{ Best, Difference, Fix string }
type Assessment struct {
	Verified, Unverified, Missing []string
	Confidence, Decision          string
}
type Observation struct {
	Cause                                      string
	Dimension, Task, Run, Verdict, Calibration string
	Level                                      int
	Critical                                   bool
}

func (c Curriculum) valid() bool {
	if c.Principle != nil && (!c.Principle.valid() || c.Facts[c.Principle.Variable] == "") {
		return false
	}
	if !complete(c.Dimension) {
		return false
	}
	if c.Key == nil {
		return len(c.Cases) == 0
	}
	if len(c.Cases) < 2 || !complete(c.Key.Best, c.Key.Difference, c.Key.Fix) {
		return false
	}
	ids := map[string]bool{}
	values := map[string]bool{}
	for _, v := range c.Cases {
		if !complete(v.ID, v.Facts[c.Key.Difference]) || ids[v.ID] {
			return false
		}
		ids[v.ID] = true
		values[v.Facts[c.Key.Difference]] = true
	}
	return ids[c.Key.Best] && len(values) > 1
}
func (a Assessment) valid() bool {
	if a.Decision != "ready" && a.Decision != "help" && a.Decision != "verify" {
		return false
	}
	if a.Confidence != "low" && a.Confidence != "medium" && a.Confidence != "high" {
		return false
	}
	seen := map[string]bool{}
	for _, group := range [][]string{a.Verified, a.Unverified} {
		for _, id := range group {
			if !complete(id) || seen[id] {
				return false
			}
			seen[id] = true
		}
	}
	return len(seen) > 0 || len(a.Missing) > 0
}
func (a Assessment) sufficient(required []string) bool {
	if len(a.Missing) > 0 || len(a.Unverified) > 0 || a.Decision != "ready" {
		return false
	}
	for _, id := range required {
		ok := false
		for _, v := range a.Verified {
			if v == id {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	return true
}
func calibration(a *Assessment, outcome string, counterfactual bool) string {
	if a == nil || outcome != "pass" && outcome != "fail" {
		return "unknown"
	}
	if a.Decision == "ready" {
		if outcome == "fail" {
			return "overconfident"
		}
		return "accurate"
	}
	if a.Decision == "help" && counterfactual {
		return "unnecessary-help"
	}
	if outcome == "fail" {
		return "gap-recognized"
	}
	return "uncertain"
}
func depth(e Event) int {
	if e.Action == "takeover" {
		return 5
	}
	if e.Action != "respond" && !(e.Action == "review" && e.Outcome == "fail" || e.Action == "review-back" && e.Outcome == "fail") {
		return 0
	}
	switch e.Support {
	case "solution":
		return 5
	case "demonstration":
		return 4
	case "diagnosis":
		return 3
	}
	if e.Actor == "wiki" || e.Actor == "brain" {
		return 1
	}
	if e.Actor == "advisor" || e.Support == "direction" {
		return 2
	}
	return 3
}
func observeFlow(f Flow, dimension string) Observation {
	o := Observation{Dimension: dimension, Run: f.Run, Task: f.Task, Verdict: f.Grade, Calibration: "unknown"}
	var first *Assessment
	for _, e := range f.Events {
		o.Level = max(o.Level, depth(e))
		if first == nil && e.Action == "assess" {
			first = e.Assessment
		}
		if (e.Action == "review" || e.Action == "calibrate") && o.Calibration == "unknown" {
			o.Calibration = calibration(first, e.Outcome, e.Action == "calibrate" && e.Counterfactual != "")
		}
		if e.Action == "review" && e.Outcome == "fail" || e.Action == "takeover" || e.Action == "compare" && e.Outcome == "fail" {
			o.Verdict = "fail"
			o.Cause = e.Kind
			if o.Cause == "" {
				o.Cause = e.Action
			}
		}
		o.Critical = o.Critical || e.Actor == astra && e.Critical
	}
	if f.Phase == "cancelled" || f.Grade == "leak" {
		o.Verdict = "excluded"
	}
	return o
}

type Dimension struct {
	lastCause                                                                                                                         string
	IndependentRate, HintRate, TeacherRate, TakeoverRate, RepeatedHelpRate                                                            float64
	Name                                                                                                                              string
	Independent, Assisted, Failures, Overconfident, Unnecessary, Attempts, HintUses, TeacherUses, Takeovers, RepeatedHelp, TotalLevel int
	NextLevel, Last                                                                                                                   int
	Critical                                                                                                                          bool
	AverageHelp                                                                                                                       float64
	lastTask                                                                                                                          string
	streak, failures, lastLevel                                                                                                       int
}

func (d *Dimension) record(o Observation, index int) {
	if o.Verdict != "pass" && o.Verdict != "fail" {
		return
	}
	d.Last = index
	d.Attempts++
	d.TotalLevel += o.Level
	d.AverageHelp = float64(d.TotalLevel) / float64(d.Attempts)
	if o.Level == 2 {
		d.HintUses++
	}
	if o.Level >= 3 {
		d.TeacherUses++
	}
	if o.Level == 5 {
		d.Takeovers++
	}
	if o.Level > 0 && d.lastLevel > 0 {
		d.RepeatedHelp++
	}
	if o.Calibration == "overconfident" {
		d.Overconfident++
	}
	if o.Calibration == "unnecessary-help" {
		d.Unnecessary++
	}
	if o.Verdict == "pass" {
		if o.Level == 0 {
			d.Independent++
		} else {
			d.Assisted++
		}
		d.failures = 0
		if d.lastLevel != o.Level {
			d.streak = 0
		}
		if d.streak == 0 || d.lastTask != o.Task {
			d.streak++
		}
		if d.streak >= 2 {
			d.NextLevel = max(0, o.Level-1)
		} else {
			d.NextLevel = o.Level
		}
	} else {
		d.Failures++
		d.streak = 0
		if d.lastLevel != o.Level || d.lastCause != o.Cause {
			d.failures = 0
		}
		d.failures++
		d.NextLevel = o.Level
		if d.failures >= 2 {
			d.NextLevel = min(5, o.Level+1)
		}
	}
	if o.Verdict == "pass" && o.Level == 0 {
		d.Critical = false
	}
	if o.Critical {
		d.Critical = true
		d.NextLevel = max(3, d.NextLevel)
	}
	n := float64(d.Attempts)
	d.IndependentRate = float64(d.Independent) / n
	d.HintRate = float64(d.HintUses) / n
	d.TeacherRate = float64(d.TeacherUses) / n
	d.TakeoverRate = float64(d.Takeovers) / n
	d.RepeatedHelpRate = float64(d.RepeatedHelp) / n
	d.lastCause = o.Cause
	d.lastTask = o.Task
	d.lastLevel = o.Level
}
func (d Dimension) priority() int {
	switch {
	case d.Critical:
		return 0
	case d.failures >= 2:
		return 1
	case d.Overconfident > 0:
		return 2
	case d.RepeatedHelp > 0:
		return 3
	case d.Attempts > 0:
		return 4
	}
	return 5
}
func rank(ds []Dimension) {
	sort.Slice(ds, func(i, j int) bool {
		a, b := ds[i], ds[j]
		if a.priority() != b.priority() {
			return a.priority() < b.priority()
		}
		if a.Last != b.Last {
			return a.Last < b.Last
		}
		return a.Name < b.Name
	})
}
func profile(tx *sql.Tx, f Flow, a string) (any, error) {
	rows, err := tx.Query("SELECT v FROM records WHERE k LIKE ? ORDER BY rowid", hash(f.Project)+"/flow/%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	dims := map[string]*Dimension{}
	index := 0
	for rows.Next() {
		var b []byte
		var item Flow
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		if len(b) == 0 || b[0] != '{' {
			continue
		}
		if err := json.Unmarshal(b, &item); err != nil {
			return nil, err
		}
		if item.Scope != f.Scope || item.Digest != f.Digest || item.Dimension == "" {
			continue
		}
		if dims[item.Dimension] == nil {
			dims[item.Dimension] = &Dimension{Name: item.Dimension}
		}
		if item.Phase == "completed" || item.Phase == "taken-over" {
			index++
			dims[item.Dimension].record(observeFlow(item, item.Dimension), index)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []Dimension{}
	for _, v := range dims {
		out = append(out, *v)
	}
	rank(out)
	if a == "profile" || len(out) == 0 {
		return out, nil
	}
	if a == "support" {
		if d := dims[f.Dimension]; d != nil {
			return d.NextLevel, nil
		}
		return 0, nil
	}
	return map[string]any{"dimension": out[0].Name, "priority": out[0].priority(), "help": out[0].NextLevel, "exercise": "Change only " + out[0].Name + ". Preserve other constraints. Follow with a variation and a counterexample.", "dispatch": false}, nil
}
func education(tx *sql.Tx, k string, f *Flow, e *Event) error {
	var c Curriculum
	if get(tx, k+"/curriculum", &c) != nil || !c.valid() || c.Dimension != f.Dimension {
		return invalid
	}
	if c.Principle != nil && e.Action == "review" && e.Outcome == "pass" && (f.Rule != c.Principle.ID || f.Effect != decide(*c.Principle, c.Facts, true)) {
		return invalid
	}
	if e.Action == "calibrate" {
		if e.Actor != astra || e.Session != f.Session || e.ID == "" || !complete(e.Evidence, e.Receipt) || e.Receipt == f.Session || f.Phase != "practicing" || f.Assessment == nil || e.Outcome != "pass" && e.Outcome != "fail" {
			return invalid
		}
		if e.Counterfactual != "" {
			var independent Flow
			if get(tx, hash(f.Project)+"/flow/"+hash(e.Counterfactual), &independent) != nil || independent.Session == f.Session || independent.Digest != f.Digest || independent.Brief != f.Brief || independent.Assisted || independent.Phase != "completed" || independent.Grade != "pass" {
				return invalid
			}
		}
		for _, prior := range f.Events {
			if prior.Action == "calibrate" {
				return invalid
			}
		}
		return nil
	}
	if e.Action == "compare" || e.Action == "assess" {
		if e.ID == "" || e.Actor != f.Model || e.Session != f.Session || f.Phase != "practicing" || !complete(e.Evidence) {
			return invalid
		}
		if e.Action == "compare" {
			if c.Key == nil || e.Answer == nil || f.Compared {
				return invalid
			}
			if !correctAnswer(c, *e.Answer) {
				e.Outcome = "fail"
				f.Coach = astra
				f.Block = *e
				f.Phase = "awaiting-help"
				f.Assisted = true
				if f.Hints >= 2 {
					f.Coach = "lead"
				}
			} else {
				e.Outcome = "pass"
				f.Compared = true
			}
		} else {
			if c.Principle != nil && f.Rule == "" || e.Assessment == nil || !e.Assessment.valid() || c.Key != nil && !f.Compared {
				return invalid
			}
			f.Assessment = e.Assessment
		}
		return nil
	}
	if e.Action == "choose" && c.Key != nil && !f.Compared {
		return invalid
	}
	if e.Action == "submit" && c.Principle != nil && f.Rule == "" {
		return invalid
	}
	if e.Action == "submit" && (f.Assessment == nil || !f.Assessment.sufficient(c.Required) || c.Key != nil && !f.Compared) {
		return invalid
	}
	if e.Action == "resume" {
		f.Assessment = nil
	}
	return f.transition(*e)
}
func educationalAction(f Flow, l Lesson, c Curriculum) Action {
	a := f.next(l)
	if f.Phase != "practicing" {
		return a
	}
	if c.Key != nil && !f.Compared {
		a.Operation = "compare"
		a.Payload = map[string]any{"brief": f.Brief, "cases": c.Cases, "instruction": markdown(f.Skill, l, 1)}
	} else if c.Principle != nil && f.Rule == "" {
		a.Operation = "choose"
		a.Payload = map[string]any{"brief": f.Brief, "facts": c.Facts, "instruction": markdown(f.Skill, l, 1)}
	} else if f.Assessment == nil {
		a.Operation = "assess"
		a.Payload = map[string]any{"brief": f.Brief, "required": c.Required, "instruction": markdown(f.Skill, l, 1)}
	} else if !f.Assessment.sufficient(c.Required) {
		a.Operation = "verify"
		if f.Assessment.Decision == "help" {
			a.Operation = "help"
		}
	}
	return a
}

func correctAnswer(c Curriculum, a Answer) bool { return c.valid() && c.Key != nil && *c.Key == a }

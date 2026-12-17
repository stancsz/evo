package episodes

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
)

// Record is a bounded, reviewed contribution from the lead, never hook content.
type Record struct {
	Independent                                                                         bool
	Variation                                                                           string
	Language, Version, Difficulty, Acceptance, FailureClass, Retrieval, Role            string
	Episode, ID, Kind, Family, Model, Effort, Receipt                                   string
	Task, Constraints, Environment, Skill, Method, Cause, Correction                    string
	Hint, Example, Diff, Explanation, Boundary, Counterexample, Check, Evidence         string
	InputTokens, CachedTokens, OutputTokens, ReasoningTokens, DurationMS, CostMicrosUSD *int64
	Reviewed                                                                            bool
}

var unsafe = regexp.MustCompile("(?i)(password|passwd|secret|token|api.?key|authorization|bearer|cookie|credential|private.key|https?://|[a-z]:[\\\\/]|/(home|users|etc)/|@|[a-z0-9_+/=-]{32,}|[[:cntrl:]])")
var identifier = regexp.MustCompile("^[a-z0-9][a-z0-9_.-]{0,30}$")
var hexID = regexp.MustCompile("^[0-9a-f]{64}$")
var bad = errors.New("invalid or unreviewed contribution")

func (r Record) valid() bool {
	if !r.Reviewed || !hexID.MatchString(r.Episode) || !identifier.MatchString(r.ID) || !identifier.MatchString(r.Family) || !hexID.MatchString(r.Receipt) {
		return false
	}
	for _, s := range []string{r.Language, r.Version, r.Difficulty, r.Acceptance, r.FailureClass, r.Retrieval, r.Role, r.Variation, r.Model, r.Effort, r.Task, r.Constraints, r.Environment, r.Skill, r.Method, r.Cause, r.Correction, r.Hint, r.Example, r.Diff, r.Explanation, r.Boundary, r.Counterexample, r.Check, r.Evidence} {
		if len(s) > 2048 || unsafe.MatchString(strings.ReplaceAll(s, "\n", " ")) {
			return false
		}
	}
	for _, v := range []*int64{r.InputTokens, r.CachedTokens, r.OutputTokens, r.ReasoningTokens, r.DurationMS, r.CostMicrosUSD} {
		if v != nil && *v < 0 {
			return false
		}
	}
	if unsafe.MatchString(r.Family+" "+r.ID+" "+r.Cause) || r.Model == "" || r.Model == "unknown" {
		return false
	}
	switch r.Kind {
	case "attempt":
		return r.Task != "" && r.Method != ""
	case "failure":
		return identifier.MatchString(r.Cause) && r.Evidence != "" && r.Method != ""
	case "correction":
		return r.Correction != ""
	case "hint":
		return r.Hint != ""
	case "demo":
		return r.Model == "gpt-6.3-astra" && r.Explanation != "" && r.Example != "" && r.Boundary != "" && r.Counterexample != "" && r.Check != ""
	case "teach-back":
		return r.Explanation != "" && r.Example != ""
	case "verified", "teacher-pass", "teacher-fail", "transfer-pass", "transfer-fail", "regression":
		return r.Independent && r.Check != "" && r.Evidence != "" && (!strings.HasPrefix(r.Kind, "transfer-") || r.Variation != "")
	case "retrieval", "feedback":
		return r.Skill != "" && r.Evidence != ""
	}
	return false
}

type State struct {
	Next, Outcome, Student, Family string
	Assisted, Hinted, Demonstrated bool
	Failures                       map[string]int
}

func replay(rs []Record) (State, error) {
	s := State{Next: "attempt", Failures: map[string]int{}}
	receipts := map[string]bool{}
	for _, r := range rs {
		if receipts[r.Receipt] {
			return s, bad
		}
		receipts[r.Receipt] = true
		if !r.valid() {
			return s, bad
		}
		if s.Family == "" {
			s.Family = r.Family
		}
		if s.Family != r.Family {
			return s, bad
		}
		switch r.Kind {
		case "attempt":
			if s.Next != "attempt" && s.Next != "retry" {
				return s, bad
			}
			if s.Student != "" && s.Student != r.Model {
				return s, bad
			}
			s.Student = r.Model
			s.Next = "check"
		case "failure", "correction":
			if r.Kind == "correction" && s.Next == "done" {
				s.Next = "request-hint"
				s.Outcome = ""
				s.Assisted = false
				s.Hinted = false
				s.Demonstrated = false
				continue
			}
			if s.Next != "check" && !(r.Kind == "correction" && s.Next == "retry") {
				return s, bad
			}
			s.Failures[r.Cause]++
			s.Next = "retry"
			if r.Kind == "correction" || s.Failures[r.Cause] >= 2 || s.Hinted {
				if s.Demonstrated {
					s.Next = "review"
					s.Outcome = "failed-recovery"
				} else if s.Hinted {
					s.Next = "request-astra"
				} else {
					s.Next = "request-hint"
				}
			}
		case "hint":
			if s.Next != "request-hint" {
				return s, bad
			}
			s.Assisted = true
			s.Hinted = true
			s.Next = "retry"
		case "demo":
			if s.Next != "request-astra" {
				return s, bad
			}
			s.Demonstrated = true
			s.Next = "verify-teacher"
		case "teacher-fail", "teacher-pass":
			if s.Next != "verify-teacher" {
				return s, bad
			}
			if r.Kind == "teacher-fail" {
				s.Outcome = "failed-teacher"
				s.Next = "review"
			} else {
				s.Next = "teach-back"
			}
		case "teach-back":
			if s.Next != "teach-back" || s.Student != r.Model {
				return s, bad
			}
			s.Next = "check"
		case "verified":
			if s.Next != "check" {
				return s, bad
			}
			s.Outcome = "independent"
			s.Next = "done"
			if s.Assisted {
				s.Outcome = "assisted"
				s.Next = "fresh-variation"
			}
		case "transfer-pass", "transfer-fail":
			if s.Next != "fresh-variation" || r.Model != s.Student || strings.EqualFold(strings.TrimSpace(r.Variation), strings.TrimSpace(rs[0].Task)) {
				return s, bad
			}
			s.Outcome = r.Kind
			s.Next = "done"
		case "regression":
			s.Outcome = "regression"
			s.Next = "review"
		}
	}
	return s, nil
}

type querier interface {
	Query(string, ...any) (*sql.Rows, error)
}

func records(q querier, ep string) ([]Record, error) {
	rows, e := q.Query("SELECT body FROM events WHERE episode=? AND kind='lead' ORDER BY n", ep)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var rs []Record
	for rows.Next() {
		var b string
		var r Record
		if rows.Scan(&b) != nil || json.Unmarshal([]byte(b), &r) != nil {
			return nil, bad
		}
		rs = append(rs, r)
	}
	return rs, rows.Err()
}
func record(db *sql.DB, in io.Reader) (State, error) {
	var r Record
	var zero State
	dec := json.NewDecoder(io.LimitReader(in, 64<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&r) != nil || dec.Decode(new(any)) != io.EOF || !r.valid() {
		return zero, bad
	}
	tx, e := db.Begin()
	if e != nil {
		return zero, e
	}
	defer tx.Rollback()
	var sid string
	if tx.QueryRow("SELECT sid FROM events WHERE episode=? AND kind='UserPromptSubmit'", r.Episode).Scan(&sid) != nil {
		return zero, bad
	}
	rs, e := records(tx, r.Episode)
	if e != nil {
		return zero, e
	}
	b, _ := json.Marshal(r)
	for _, old := range rs {
		if old.ID == r.ID {
			prev, _ := json.Marshal(old)
			if string(prev) == string(b) {
				return replay(rs)
			}
			return zero, bad
		}
	}
	s, e := replay(append(rs, r))
	if e != nil {
		return zero, e
	}
	_, e = tx.Exec("INSERT INTO events(sid,episode,kind,at,body) VALUES(?,?,'lead',?,?)", sid, r.Episode, time.Now().UnixMilli(), string(b))
	if e != nil {
		return zero, e
	}
	return s, tx.Commit()
}

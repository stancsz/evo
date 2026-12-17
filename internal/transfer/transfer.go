// Package transfer stores private lessons and evaluates reviewed trials. It never dispatches workers.
package transfer

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Scope struct{ Project, Skill, Version, Environment, Model, Effort string }
type Lesson struct {
	Method, Signals, Checks, Boundaries, Recovery, Example, Counterexample string
	Principle                                                              *Principle `json:",omitempty"`
}
type Contribution struct {
	ID, Role, Model, Receipt, Before, After, Decision, Verdict, DuplicateOf string
}
type Request struct {
	Practice Practice
	Scope
	Source                                                             Contribution
	Lesson                                                             Lesson
	Digest, Brief, Arm, Reason, Run, Outcome, Review, Signature, Suite string
	Trials                                                             []Trial
}
type State struct {
	Digest, Status, Reason, Approval string
	Lesson                           Lesson
	Streak, Uses                     int
	Updated                          time.Time
}

func hash(v any) string { b, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(b)) }
func complete(v ...string) bool {
	for _, s := range v {
		if strings.TrimSpace(s) == "" {
			return false
		}
	}
	return true
}
func home() (string, error) {
	h, e := os.UserHomeDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(h, ".lite-skill", "transfer"), nil
}
func open() (*sql.DB, error) {
	h, e := home()
	if e != nil {
		return nil, e
	}
	if e = os.MkdirAll(h, 0700); e != nil {
		return nil, e
	}
	return openAt(filepath.Join(h, "private.db"))
}
func openAt(path string) (*sql.DB, error) {
	db, e := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_txlock=immediate")
	if e != nil {
		return nil, e
	}
	_, e = db.Exec("CREATE TABLE IF NOT EXISTS records (k TEXT PRIMARY KEY, v BLOB NOT NULL)")
	if e != nil {
		db.Close()
		return nil, e
	}
	return db, nil
}
func put(tx *sql.Tx, k string, v any, replace bool) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	q := "INSERT INTO records VALUES(?,?)"
	if replace {
		q += " ON CONFLICT(k) DO UPDATE SET v=excluded.v"
	}
	_, e = tx.Exec(q, k, b)
	return e
}
func get(tx *sql.Tx, k string, v any) error {
	var b []byte
	if e := tx.QueryRow("SELECT v FROM records WHERE k=?", k).Scan(&b); e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}
func Command(action string, in io.Reader, out io.Writer) error {
	b, e := io.ReadAll(io.LimitReader(in, 4<<20))
	if e != nil {
		return e
	}
	if len(b) >= 4<<20 {
		return errors.New("transfer input too large")
	}
	var r Request
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&r); e != nil {
		return e
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("expected one request")
	}
	db, e := open()
	if e != nil {
		return e
	}
	defer db.Close()
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	result, e := apply(tx, action, r)
	if e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	return json.NewEncoder(out).Encode(result)
}
func apply(tx *sql.Tx, a string, r Request) (any, error) {
	bad := errors.New("missing or stale transfer evidence")
	if !filepath.IsAbs(r.Project) {
		return nil, bad
	}
	r.Project = filepath.Clean(r.Project)
	prefix := hash(r.Project) + "/"
	if a == "share" || a == "shared" {
		if !complete(r.Skill, r.Version) {
			return nil, bad
		}
		k := "shared/" + hash([]string{r.Skill, r.Version})
		if a == "shared" {
			var l Lesson
			e := get(tx, k, &l)
			return l, e
		}
		l := r.Lesson
		if !complete(l.Method, l.Signals, l.Checks, l.Boundaries, l.Recovery, l.Example, l.Counterexample) {
			return nil, bad
		}
		binding := hash([]any{"sanitized-v1", r.Skill, r.Version, l})
		if r.Signature == "" {
			return map[string]string{"preview": binding}, nil
		}
		if !signed(binding, r.Signature) {
			return nil, bad
		}
		return binding, put(tx, k, l, false)
	}
	if a == "inbox" {
		rows, e := tx.Query("SELECT v FROM records WHERE k LIKE ? LIMIT 100", prefix+"pending/%")
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		pending := []Contribution{}
		for rows.Next() {
			var b []byte
			var c Contribution
			if e = rows.Scan(&b); e != nil {
				return nil, e
			}
			if e = json.Unmarshal(b, &c); e != nil {
				return nil, e
			}
			pending = append(pending, c)
		}
		return pending, rows.Err()
	}
	c := r.Source
	src := prefix + "source/" + hash(c.ID)
	if a == "dismiss" {
		var item Contribution
		k := prefix + "pending/" + hash(c.ID)
		if !complete(c.ID, r.Reason) || get(tx, k, &item) != nil || item.Model != "unknown" {
			return nil, bad
		}
		if e := put(tx, prefix+"dismissed/"+hash(c.ID), r.Reason, true); e != nil {
			return nil, e
		}
		_, e := tx.Exec("DELETE FROM records WHERE k=?", k)
		return "dismissed", e
	}
	if a == "capture" {
		if c.Model != "gpt-6.3-astra" || !complete(c.ID, c.Role, c.Receipt, c.Decision, c.Verdict) {
			return nil, bad
		}
		if c.DuplicateOf != "" {
			var prior Contribution
			if get(tx, prefix+"source/"+hash(c.DuplicateOf), &prior) != nil {
				return nil, bad
			}
		} else if !complete(c.Before, c.After) {
			return nil, bad
		}
		var old Contribution
		if get(tx, src, &old) == nil && old != c {
			return nil, errors.New("conflicting contribution")
		}
		if e := put(tx, src, c, true); e != nil {
			return nil, e
		}
		_, e := tx.Exec("DELETE FROM records WHERE k=?", prefix+"pending/"+hash(c.ID))
		return hash(c), e
	}
	if a == "active" {
		return active(tx, r.Scope)
	}
	if !complete(r.Skill, r.Version, r.Environment, r.Model, r.Effort) || strings.ContainsAny(r.Model, "@/") || r.Model == "unknown" {
		return nil, bad
	}
	key := prefix + "state/" + hash(r.Scope)
	var s State
	err := get(tx, key, &s)
	save := func() (any, error) { s.Updated = time.Now().UTC(); return s, put(tx, key, s, true) }
	if a == "distill" {
		if r.Lesson.Principle != nil && !r.Lesson.Principle.valid() {
			return nil, bad
		}
		var teacher Contribution
		l := r.Lesson
		if get(tx, src, &teacher) != nil || teacher.Verdict != "accepted" || teacher.DuplicateOf != "" || !complete(l.Method, l.Signals, l.Checks, l.Boundaries, l.Recovery, l.Example, l.Counterexample) {
			return nil, bad
		}
		d := hash([]any{r.Scope, teacher, l})
		if err == nil {
			if s.Digest == d {
				return s, nil
			}
			return nil, errors.New("use a new lesson version")
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
		s = State{Status: "candidate", Lesson: l, Digest: d}
		if e := put(tx, key+"/source", teacher.ID, false); e != nil {
			return nil, e
		}
		return save()
	}
	if err != nil {
		return nil, err
	}
	if s.Status == "qualified" && !approved(tx, key, s) {
		s.Status = "unverified"
	}
	if a == "capabilities" {
		return map[string]any{"status": s.Status, "digest": s.Digest, "uses": s.Uses, "reason": s.Reason, "review_due": s.Uses < 5 || (s.Uses+1)%10 == 0}, nil
	}
	if a == "recall" {
		if s.Status != "qualified" {
			return nil, bad
		}
		return s.Lesson, nil
	}
	if r.Digest != s.Digest {
		return nil, bad
	}
	switch a {
	case "stuck", "hint", "grade":
		var f Flow
		if err := get(tx, prefix+"flow/"+hash(r.Run), &f); err != sql.ErrNoRows {
			return nil, bad
		}
		return practice(tx, prefix, r, a)
	case "reproduce":
		if !complete(r.Brief, r.Run) {
			return nil, bad
		}
		packet := map[string]any{"brief": r.Brief, "run": r.Run, "brief_hash": hash(r.Brief)}
		switch r.Arm {
		case "taught":
			packet["lesson"] = s.Lesson
		case "baseline", "teacher":
		default:
			return nil, bad
		}
		return packet, put(tx, prefix+"packet/"+hash(r.Run), []string{s.Digest, r.Arm, hash(r.Brief)}, false)
	case "evaluate", "qualify", "regress":
		report := evaluate(r)
		var sourceID string
		if get(tx, key+"/source", &sourceID) != nil || simulated(sourceID) || simulated(r.Suite) || studentChannel(r.Model) == "" {
			report.Pass = false
			report.Problems = append(report.Problems, "untrusted source or model")
		}
		for _, t := range r.Trials {
			var pr Practice
			pe := get(tx, prefix+"practice/"+hash(t.Taught.Run), &pr)
			if (pe != nil && pe != sql.ErrNoRows) || (pe == nil && (pr.Assisted || pr.Grade != "pass" || pr.Session != t.Taught.Session || pr.Artifact != t.Taught.Artifact)) || (t.Level == "L1" && pe != nil) {
				report.Problems = append(report.Problems, "assisted or missing teacher assessment")
				report.Pass = false
			}
			if r.Model == "offload-auto" {
				report.Problems = append(report.Problems, "tier only")
				report.Pass = false
			}
			for arm, x := range map[string]Attempt{"baseline": t.Baseline, "taught": t.Taught, "teacher": t.Teacher} {
				var packet [3]string
				if get(tx, prefix+"packet/"+hash(x.Run), &packet) != nil || packet != [3]string{s.Digest, arm, t.BriefHash} {
					report.Problems = append(report.Problems, "no matching prepared packet")
					report.Pass = false
				}
			}
		}
		if a == "evaluate" {
			return report, nil
		}
		if !complete(r.Review, r.Suite) || r.Review != report.Binding || !signed(report.Binding, r.Signature) {
			return nil, bad
		}
		if a == "qualify" && (!report.Pass || s.Status != "candidate") {
			return nil, bad
		}
		if a == "regress" && s.Status != "qualified" {
			return nil, bad
		}
		if e := put(tx, key+"/review/"+r.Review, r, false); e != nil {
			return nil, e
		}
		if !report.Pass {
			s.Status = "suspended"
			s.Reason = "regression"
		} else {
			s.Status = "qualified"
			s.Approval = r.Review
			if a == "qualify" {
				if err := register(tx, r.Scope); err != nil {
					return nil, err
				}
			}
		}
		return save()
	case "suspend":
		if !complete(r.Reason) {
			return nil, bad
		}
		s.Status = "suspended"
		s.Reason = r.Reason
		return save()
	case "feedback":
		if s.Status != "qualified" || !complete(r.Run, r.Reason) {
			return nil, bad
		}
		if e := put(tx, key+"/use/"+hash(r.Run), []string{r.Outcome, r.Reason}, false); e != nil {
			return nil, e
		}
		switch r.Outcome {
		case "pass":
			s.Streak = 0
		case "fail":
			s.Streak++
		case "critical":
			s.Streak = 2
		default:
			return nil, bad
		}
		s.Uses++
		if s.Streak >= 2 {
			s.Status = "suspended"
			s.Reason = r.Reason
		}
		return save()
	}
	return nil, errors.New("unknown transfer action")
}

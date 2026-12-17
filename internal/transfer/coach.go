package transfer

import (
	"database/sql"
	"errors"
)

type Practice struct {
	Student, Session, Artifact, Coach, Hint, Blocker, Receipt, Grade, Evidence string
	Assisted                                                                   bool
	Hints                                                                      int
}

func practice(tx *sql.Tx, prefix string, r Request, a string) (any, error) {
	bad := errors.New("invalid student, coach or practice transition")
	var packet [3]string
	if !complete(r.Run, r.Practice.Session) || get(tx, prefix+"packet/"+hash(r.Run), &packet) != nil || packet[0] != r.Digest || packet[1] != "taught" {
		return nil, bad
	}
	k := prefix + "practice/" + hash(r.Run)
	var p Practice
	x := r.Practice
	err := get(tx, k, &p)
	if err == sql.ErrNoRows {
		if x.Student != r.Model || !(x.Student == "gpt-6-luna" || x.Student == "gpt-6.1-terra" || x.Student == "offload-auto" || x.Student == "gpt-6.2-sol") {
			return nil, bad
		}
		p.Student = x.Student
		p.Session = x.Session
		if e := put(tx, prefix+"student/"+hash(x.Session), r.Run, false); e != nil {
			return nil, e
		}
	} else if err != nil || p.Session != x.Session || p.Student != x.Student || p.Grade != "" {
		return nil, bad
	}
	switch a {
	case "stuck":
		if p.Blocker != "" || !complete(x.Blocker, x.Evidence) || p.Hints >= 2 {
			return nil, bad
		}
		p.Assisted = true
		p.Blocker = x.Blocker
		p.Evidence = x.Evidence
		p.Coach = "gpt-6.2-sol"
		if p.Hints == 1 {
			p.Coach = "gpt-6.3-astra"
		}
		if x.Coach == "gpt-6.3-astra" {
			p.Coach = x.Coach
		}
		if p.Coach == p.Student {
			p.Coach = "gpt-6.3-astra"
		}
	case "hint":
		if p.Blocker == "" || x.Coach != p.Coach || !complete(x.Hint, x.Receipt) || len(x.Hint) > 1024 {
			return nil, bad
		}
		p.Hints++
		p.Hint = x.Hint
		p.Receipt = x.Receipt
		if e := put(tx, k+"/hint/"+hash(p.Hints), p, false); e != nil {
			return nil, e
		}
		p.Blocker = ""
	case "grade":
		if p.Blocker != "" || x.Coach != "gpt-6.3-astra" || !complete(x.Artifact, x.Evidence, x.Receipt) || x.Receipt == x.Session || x.Grade != "pass" && x.Grade != "fail" {
			return nil, bad
		}
		p.Artifact = x.Artifact
		p.Grade = x.Grade
		p.Evidence = x.Evidence
		p.Receipt = x.Receipt
		p.Coach = x.Coach
	default:
		return nil, bad
	}
	return p, put(tx, k, p, true)
}

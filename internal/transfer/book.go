package transfer

import (
	"database/sql"
	"encoding/json"
	"io"
)

// BookEvent is a lead-recorded observation, never a production qualification.
type BookEvent struct {
	Project, Lab, ID, Session, Evidence, Arm, Action string
	Book, Notes, Decision, Question, Answer, Applied string
	Level, Seconds                                   int
	Blank, Pass, Critical                            bool
	Scores                                           []int
}
type BookState struct {
	Book, Notes, Student, Teacher string
	Rounds                        int
	Mastered                      bool
	Events                        []BookEvent
	Arms                          map[string]*BookAttempt
}
type BookAttempt struct {
	Session, Access, Result            string
	Questions, Highest, Seconds, Score int
	Passed                             bool
}

func bookCommand(action string, in io.Reader, out io.Writer) error {
	b, e := io.ReadAll(io.LimitReader(in, 1<<20))
	if e != nil || len(b) >= 1<<20 {
		return invalid
	}
	var i BookEvent
	if json.Unmarshal(b, &i) != nil || !complete(i.Project, i.Lab) {
		return invalid
	}
	i.Action = action
	db, e := open()
	if e != nil {
		return e
	}
	defer db.Close()
	v, e := bookStep(db, i)
	if e != nil {
		return e
	}
	return json.NewEncoder(out).Encode(v)
}
func bookStep(db *sql.DB, i BookEvent) (any, error) {
	tx, e := db.Begin()
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	key := "book/" + hash([]string{i.Project, i.Lab})
	s := BookState{Arms: map[string]*BookAttempt{}}
	if e = get(tx, key, &s); e != nil && (e != sql.ErrNoRows || i.Action != "materials") {
		return nil, e
	}
	if i.ID == "" {
		switch i.Action {
		case "materials":
			return s.Book, nil
		case "notes":
			if i.Session == s.Student && s.Student != "" || s.Arms["B"] != nil && i.Session == s.Arms["B"].Session {
				return s.Notes, nil
			}
		case "impact":
			a, b := s.Arms["A"], s.Arms["B"]
			if a != nil && b != nil && complete(a.Result, b.Result) {
				return map[string]any{"arms": s.Arms, "delta": b.Score - a.Score, "qualified": false}, nil
			}
		case "mastery":
			if i.Session != "" {
				return nil, invalid
			}
			return s, nil
		}
		return nil, invalid
	}
	if !complete(i.Session, i.Evidence) {
		return nil, invalid
	}
	for _, v := range s.Events {
		if v.ID == i.ID {
			if hash(v) != hash(i) {
				return nil, invalid
			}
			return "already recorded", nil
		}
	}
	if e = s.record(i); e != nil {
		return nil, e
	}
	s.Events = append(s.Events, i)
	if e = put(tx, key, s, true); e != nil {
		return nil, e
	}
	return map[string]any{"rounds": s.Rounds, "mastered": s.Mastered, "arms": s.Arms}, tx.Commit()
}
func (s *BookState) record(i BookEvent) error {
	a := s.Arms[i.Arm]
	switch i.Action {
	case "materials":
		if s.Book != "" || !complete(i.Book) {
			return invalid
		}
		s.Book = i.Book
		s.Teacher = i.Session
	case "notes":
		if s.Mastered || i.Session == s.Teacher || !complete(i.Notes, i.Decision) || s.Student != "" && s.Student != i.Session {
			return invalid
		}
		s.Student = i.Session
		s.Notes = i.Notes
	case "rehearse":
		if s.Mastered || s.Student != i.Session || s.Rounds >= 3 || s.Rounds == 0 && i.Blank {
			return invalid
		}
		s.Rounds++
	case "mastery":
		if s.Mastered || s.Rounds < 2 || i.Session == s.Teacher || len(s.Events) == 0 || i.Session == s.Student {
			return invalid
		}
		var last BookEvent
		for _, v := range s.Events {
			if v.Action == "rehearse" {
				last = v
			}
		}
		if last.Critical || !last.Blank || !last.Pass || !i.Pass || i.Critical {
			return invalid
		}
		s.Mastered = true
	case "exam":
		if !s.Mastered || i.Session == s.Student || i.Book != s.Book || i.Arm != "A" && i.Arm != "B" {
			return invalid
		}
		if i.Arm == "A" && i.Notes != "" || i.Arm == "B" && i.Notes != s.Notes {
			return invalid
		}
		if a == nil {
			if len(i.Scores) > 0 || i.Seconds != 0 {
				return invalid
			}
			for _, v := range s.Events {
				if v.Session == i.Session {
					return invalid
				}
			}
			s.Arms[i.Arm] = &BookAttempt{Session: i.Session, Access: i.Arm}
			return nil
		}
		if a.Session != i.Session || a.Result != "" || i.Seconds < 1 || i.Seconds > 1200 || len(i.Scores) != 6 {
			return invalid
		}
		for j, n := range []int{25, 25, 15, 15, 10, 10} {
			if i.Scores[j] < 0 || i.Scores[j] > n {
				return invalid
			}
			a.Score += i.Scores[j]
		}
		a.Seconds = i.Seconds
		a.Passed = a.Score >= 90 && !i.Critical
		a.Result = "unassisted-open-book"
		if a.Questions > 0 {
			a.Result = "consulted-open-book"
		}
		if a.Highest == 4 {
			a.Passed = false
			a.Result = "takeover"
			a.Score = 0
		}
	case "consult":
		if i.Level < 1 || i.Level > 4 || !complete(i.Question, i.Answer, i.Applied, i.Decision) {
			return invalid
		}
		if i.Arm == "" && s.Student == i.Session && !s.Mastered && i.Level < 4 {
			return nil
		}
		if a == nil || a.Session != i.Session || a.Result != "" || a.Questions >= 3 || a.Highest == 4 {
			return invalid
		}
		a.Questions++
		a.Highest = max(a.Highest, i.Level)
	default:
		return invalid
	}
	return nil
}

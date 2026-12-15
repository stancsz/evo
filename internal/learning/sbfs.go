package learning

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var legacyLabel = regexp.MustCompile("^[a-z][a-z0-9_-]{0,63}$")
var legacyID = regexp.MustCompile("^[0-9a-f]{32}$")

func legacyDB(dir string, create bool) (*sql.DB, error) {
	p, err := filepath.Abs(filepath.Join(dir, "telemetry.sqlite3"))
	if err != nil {
		return nil, err
	}
	if !create {
		for _, path := range []string{dir, filepath.Join(dir, "lessons"), p} {
			info, e := os.Lstat(path)
			if e != nil || info.Mode()&os.ModeSymlink != 0 {
				return nil, errors.New("invalid SBFS path")
			}
		}
	}
	path := filepath.ToSlash(p)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path}
	if !create {
		u.RawQuery = "mode=ro"
	}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if create {
		_, err = db.Exec(`CREATE TABLE runs(run_id TEXT PRIMARY KEY,started_ns INTEGER,ended_ns INTEGER,duration_ms INTEGER,skill_version TEXT,outcome TEXT,error_code TEXT,error_message TEXT,recovery TEXT,lesson_id TEXT,dispatches INTEGER,unknown_attempts INTEGER,tokens TEXT);
 CREATE TABLE lessons(lesson_id TEXT PRIMARY KEY,error_code TEXT,handler_id TEXT,revision TEXT,learned_from TEXT,state TEXT,disabled_by TEXT);
 PRAGMA user_version=1;`)
	} else {
		var version int
		err = db.QueryRow("PRAGMA user_version").Scan(&version)
		if err == nil && version != 1 {
			err = errors.New("unsupported SBFS schema")
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Snapshots never update a live SBFS store or register executable handlers.
func sbfs(args []string) error {
	if len(args) < 1 {
		return errors.New("sbfs recall|export")
	}
	fs := flag.NewFlagSet("sbfs", flag.ContinueOnError)
	root := fs.String("root", "", "SBFS workspace")
	var s Scope
	fs.StringVar(&s.SkillID, "skill", "", "skill")
	fs.StringVar(&s.Trigger, "trigger", "", "error code")
	fs.StringVar(&s.Version, "version", "", "skill version")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || *root == "" || !legacyLabel.MatchString(s.SkillID) || !legacyLabel.MatchString(s.Trigger) || validScope(s) != nil {
		return errors.New("require --root, --skill, --version and --trigger")
	}
	dir := filepath.Join(*root, s.SkillID)
	switch args[0] {
	case "recall":
		db, e := legacyDB(dir, false)
		if e != nil {
			return e
		}
		defer db.Close()
		rows, e := db.Query(`SELECT l.lesson_id,l.handler_id,l.revision FROM lessons l JOIN runs r ON l.learned_from=r.run_id AND r.lesson_id=l.lesson_id WHERE l.state='active' AND l.disabled_by IS NULL AND l.error_code=? AND r.skill_version=? AND r.outcome IN ('ok','verified','success') ORDER BY r.ended_ns DESC LIMIT 5`, s.Trigger, s.Version)
		if e != nil {
			return e
		}
		defer rows.Close()
		out := []map[string]string{}
		for rows.Next() {
			var id, handler, rev string
			if e := rows.Scan(&id, &handler, &rev); e != nil {
				return e
			}
			if !legacyID.MatchString(id) {
				continue
			}
			note, e := readRegularFile(filepath.Join(dir, "lessons", id+".md"), maxLessonBytes)
			if e != nil {
				continue
			}
			actual, e := EvidenceID(string(note))
			if e != nil || actual != id || !hasScopeTag(string(note), s.SkillID) {
				continue
			}
			out = append(out, map[string]string{"lesson_id": id, "handler": handler, "revision": rev, "markdown": "lessons/" + id + ".md"})
		}
		if e = rows.Err(); e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(out)
	case "export":
		store, e := openDefault()
		if e != nil {
			return e
		}
		defer store.Close()
		items, e := store.Lessons(context.Background(), s)
		if e != nil {
			return e
		}
		if e = os.Mkdir(*root, 0700); e != nil {
			return e
		}
		if e = os.MkdirAll(filepath.Join(dir, "lessons"), 0700); e != nil {
			return e
		}
		db, e := legacyDB(dir, true)
		if e != nil {
			return e
		}
		defer db.Close()
		tx, e := db.Begin()
		if e != nil {
			return e
		}
		defer tx.Rollback()
		n := 0
		for _, l := range items {
			var runID string
			var ms int64
			e = store.db.QueryRow(`SELECT id,elapsed_ms FROM runs WHERE scope_hash=? AND created_at=? AND outcome='verified' AND promoted=1`, scopeHash(s), l.CreatedAt.Format(time.RFC3339Nano)).Scan(&runID, &ms)
			if errors.Is(e, sql.ErrNoRows) {
				continue
			}
			if e != nil {
				return e
			}
			_, rule, e := validatedLessonRule(l.Markdown, s.SkillID)
			if e != nil || transforms[rule].apply == nil {
				continue
			}
			id := l.ID
			end := l.CreatedAt.UnixNano()
			note := fmt.Sprintf("---\ntype: Recovery\nsb_id: %s\ntitle: %s\ntags: [%s, %s]\nrule: %s\n---\n%s\n", id, rule, s.SkillID, s.Trigger, rule, transforms[rule].description)
			if e := newFile(filepath.Join(dir, "lessons", id+".md"), []byte(note)); e != nil {
				return e
			}
			_, e = tx.Exec(`INSERT INTO runs VALUES(?,?,?,?,?,'ok',?,NULL,'verified',?,0,0,'{}')`, runID, end-ms*1e6, end, ms, s.Version, s.Trigger, id)
			if e != nil {
				return e
			}
			_, e = tx.Exec(`INSERT INTO lessons VALUES(?,?,?,?,?,'active',NULL)`, id, s.Trigger, "lite-"+rule, s.Version, runID)
			if e != nil {
				return e
			}
			n++
		}
		if e := tx.Commit(); e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]int{"exported": n})
	default:
		return errors.New("sbfs recall|export")
	}
}

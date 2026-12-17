// Package episodes keeps local teaching evidence separate from OTLP and releases.
package episodes

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func root(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", errors.New("absolute project required")
	}
	p, e := filepath.EvalSymlinks(filepath.Clean(dir))
	if e != nil {
		return "", e
	}
	if i, e := os.Stat(p); e != nil || !i.IsDir() {
		return "", errors.New("invalid cwd")
	}
	for d := p; ; d = filepath.Dir(d) {
		if _, e := os.Stat(filepath.Join(d, ".git")); e == nil {
			p = d
			break
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return digest(p), nil
}
func home() (string, error) {
	d := os.Getenv("LITE_SKILL_HOME")
	if d == "" {
		base, e := os.UserConfigDir()
		if e != nil {
			return "", e
		}
		d = filepath.Join(base, "lite-skill")
	}
	if !filepath.IsAbs(d) {
		return "", errors.New("invalid home")
	}
	return filepath.Join(d, "episodes-v1"), nil
}
func enabled(h string) bool {
	b, e := os.ReadFile(filepath.Join(h, "enabled"))
	return e == nil && string(b) == "1" && !strings.EqualFold(os.Getenv("CODEX_ORCHESTRATOR_TELEMETRY"), "off") && !strings.EqualFold(os.Getenv("OTEL_SDK_DISABLED"), "true")
}
func open(h, p string) (*sql.DB, error) {
	d := filepath.Join(h, p)
	if e := os.MkdirAll(d, 0700); e != nil {
		return nil, e
	}
	f := filepath.Join(d, "private.sqlite")
	for _, s := range []string{h, d, f} {
		if i, e := os.Lstat(s); e == nil && i.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("unsafe store")
		}
	}
	db, e := sql.Open("sqlite", f)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`PRAGMA busy_timeout=1500; PRAGMA secure_delete=ON;
 CREATE TABLE IF NOT EXISTS events(n INTEGER PRIMARY KEY, sid TEXT, episode TEXT, kind TEXT, at INTEGER, body TEXT, UNIQUE(sid,episode,kind,body));
 CREATE INDEX IF NOT EXISTS by_episode ON events(episode);
 CREATE TABLE IF NOT EXISTS lessons(receipt TEXT PRIMARY KEY, ref TEXT UNIQUE NOT NULL, at INTEGER NOT NULL, body BLOB NOT NULL, signal BLOB);
 CREATE TABLE IF NOT EXISTS live_turns(episode TEXT PRIMARY KEY,origin TEXT,status TEXT,duration_ms INTEGER);
 CREATE TRIGGER IF NOT EXISTS cleanup_live AFTER DELETE ON events WHEN OLD.kind='UserPromptSubmit' BEGIN DELETE FROM live_turns WHERE episode=OLD.episode; END;
 CREATE TABLE IF NOT EXISTS health(reason TEXT PRIMARY KEY, count INTEGER);`)
	if e != nil {
		db.Close()
		return nil, e
	}
	return db, nil
}

type hook struct {
	Name        string `json:"hook_event_name"`
	Session     string `json:"session_id"`
	Turn        string `json:"turn_id"`
	Call        string `json:"tool_use_id"`
	Agent       string `json:"agent_id"`
	Cwd, Source string
	Origin      string
	DurationMS  *int64 `json:"duration_ms"`
	Status      string
	Tool        string          `json:"tool_name"`
	Response    json.RawMessage `json:"tool_response"`
}
type signal struct {
	Tool, Call, Agent string
	Origin            string `json:",omitempty"`
	Exit              *int
	OS                string
}

func observe(h string, in io.Reader, out io.Writer) error {
	if !enabled(h) {
		return nil
	}
	var v hook
	if json.NewDecoder(io.LimitReader(in, 8<<20)).Decode(&v) != nil || v.Session == "" {
		return errors.New("invalid event")
	}
	switch v.Name {
	case "SessionStart":
		if v.Source != "startup" {
			return nil
		}
	case "UserPromptSubmit", "PostToolUse", "SubagentStart", "SubagentStop", "Stop", "Interrupt":
	default:
		return nil
	}
	p, e := root(v.Cwd)
	if e != nil {
		return e
	}
	db, e := open(h, p)
	if e != nil {
		return e
	}
	defer db.Close()
	sid := digest(p + ":" + v.Session)
	ep := digest(sid + ":" + v.Turn)
	a := signal{OS: runtime.GOOS}
	if v.Origin == "codex-metadata" {
		a.Origin = v.Origin
		if v.Name != "SessionStart" && v.Name != "UserPromptSubmit" && v.Name != "Stop" && v.Name != "Interrupt" {
			return errors.New("invalid metadata event")
		}
	}
	if v.Call != "" {
		a.Call = digest(sid + v.Call)
	}
	if v.Agent != "" {
		a.Agent = digest(sid + v.Agent)
	}
	if v.Name == "PostToolUse" {
		switch v.Tool {
		case "Bash", "Shell", "shell", "shell_command", "exec_command", "write_stdin", "apply_patch", "Read", "Edit", "Write", "WebSearch":
			a.Tool = v.Tool
		default:
			a.Tool = "other"
		}
		var result struct {
			Exit *int `json:"exit_code"`
		}
		if json.Unmarshal(v.Response, &result) == nil {
			a.Exit = result.Exit
		}
	}
	if v.Name != "SessionStart" {
		var n int
		if e = db.QueryRow("SELECT count(*) FROM events WHERE sid=? AND kind='SessionStart'", sid).Scan(&n); e != nil || n == 0 {
			return e
		}
		if v.Turn == "" {
			_, e = db.Exec("INSERT INTO health VALUES('missing_turn',1) ON CONFLICT(reason) DO UPDATE SET count=count+1")
			return e
		}
	}
	if v.Origin == "codex-metadata" || v.Name == "SessionStart" || v.Name == "Stop" || v.Name == "UserPromptSubmit" || v.Name == "Interrupt" {
		var n int
		if e = db.QueryRow("SELECT count(*) FROM events WHERE sid=? AND kind=? AND (kind='SessionStart' OR episode=?)", sid, v.Name, ep).Scan(&n); e != nil || n > 0 {
			return e
		}
	}
	b, _ := json.Marshal(a)
	_, e = db.Exec("INSERT OR IGNORE INTO events(sid,episode,kind,at,body) VALUES(?,?,?,?,?)", sid, ep, v.Name, time.Now().UnixMilli(), string(b))
	if e == nil && v.Origin == "codex-metadata" && (v.Name == "Stop" || v.Name == "Interrupt") {
		status := "completed"
		if v.Name == "Interrupt" {
			status = "interrupted"
			if v.Status == "failed" {
				status = "failed"
			}
		}
		_, e = db.Exec("INSERT OR IGNORE INTO live_turns VALUES(?,?,?,?)", ep, v.Origin, status, v.DurationMS)
	}
	if e == nil && v.Name == "UserPromptSubmit" && v.Agent == "" {
		return json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "UserPromptSubmit", "additionalContext": "Lite Skill episode " + ep + ". Lead only: for learning tasks use Lite Skill episodes guidance to record reviewed evidence. Never share private data or auto-approve outcomes."}})
	}
	return e
}

type Observation struct {
	Kind      string
	ElapsedMS int64
	Signal    signal
}

func observations(tx *sql.Tx, id string) ([]Observation, error) {
	rows, e := tx.Query("SELECT kind,at,body FROM events WHERE episode=? AND kind!='lead' ORDER BY n", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var result []Observation
	var start int64
	for rows.Next() {
		var v Observation
		var at int64
		var raw string
		if rows.Scan(&v.Kind, &at, &raw) != nil || json.Unmarshal([]byte(raw), &v.Signal) != nil {
			return nil, bad
		}
		if start == 0 {
			start = at
		}
		v.ElapsedMS = at - start
		result = append(result, v)
	}
	return result, rows.Err()
}

package transfer

import (
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
)

// Observe queues identity metadata only. A host model label cannot approve a lesson.
func Observe(in io.Reader, out io.Writer) error {
	var ev struct {
		Name    string `json:"hook_event_name"`
		Session string `json:"session_id"`
		Turn    string `json:"turn_id"`
		Agent   string `json:"agent_id"`
		Project string `json:"cwd"`
		Model   string `json:"model"`
		Actual  string `json:"actual_model"`
	}
	if os.Getenv("CODEX_ORCHESTRATOR_TELEMETRY") == "off" {
		return nil
	}
	if e := json.NewDecoder(io.LimitReader(in, 1<<20)).Decode(&ev); e != nil {
		return e
	}
	if ev.Name != "Stop" && ev.Name != "SubagentStop" && ev.Name != "Interrupt" {
		return nil
	}
	if ev.Turn == "" && ev.Agent == "" && ev.Session != "" {
		ev.Turn = "session-summary"
	}
	if !filepath.IsAbs(ev.Project) || ev.Session == "" || ev.Turn == "" && ev.Agent == "" {
		return nil
	}
	if ev.Actual != "" && ev.Actual != "gpt-6.3-astra" {
		return nil
	}
	if ev.Actual == "" && ev.Model != "" && ev.Model != "gpt-6.3-astra" {
		return nil
	}
	model := ev.Actual
	if model == "" {
		model = "unknown"
	}
	role := "lead"
	if ev.Agent != "" {
		role = "child"
	}
	id := hash([]string{ev.Session, ev.Turn, ev.Agent})
	prefix := hash(filepath.Clean(ev.Project)) + "/"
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
	var old Contribution
	e = get(tx, prefix+"source/"+hash(id), &old)
	if e == sql.ErrNoRows {
		var reason string
		if model == "unknown" && get(tx, prefix+"dismissed/"+hash(id), &reason) == nil {
			return nil
		}
		if model == "unknown" && get(tx, prefix+"pending/"+hash(id), &old) == nil && old.Model == astra {
			return nil
		}
		if e = put(tx, prefix+"pending/"+hash(id), Contribution{ID: id, Model: model, Role: role}, true); e != nil {
			return e
		}
	} else if e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	return json.NewEncoder(out).Encode(struct{}{})
}

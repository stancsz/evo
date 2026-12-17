package transfer

import (
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Issue struct {
	ID, Code, Impact, Guidance, Snapshot string
	Recoverable                          bool
	Key                                  string `json:"-"`
}
type Diagnosis struct {
	Binary           string
	Schema           int
	Status           string
	Issues           []Issue
	Records, Pending int
}

func (d *Diagnosis) add(code, key, snapshot, impact, guidance string) {
	d.Status = "degraded"
	d.Issues = append(d.Issues, Issue{hash([]string{code, key, snapshot})[:24], code, impact, guidance, snapshot, code == "held", key})
}
func inspect(path string) Diagnosis {
	d := Diagnosis{Status: "healthy", Issues: []Issue{}}
	if file, e := os.Lstat(path); e != nil || !file.Mode().IsRegular() {
		d.add("missing", path, "", "No readable regular learning store", "Verify profile and installation. Restore only a verified backup if one is expected.")
		return d
	}
	// Do not open a live WAL on a read-only diagnostic path: SQLite may create a sidecar.
	if _, e := os.Stat(path + "-wal"); e == nil {
		d.add("wal", path, "", "Concurrent journal present", "Ask the owner to close the writer and checkpoint. Keep all sidecars.")
		return d
	}
	db, e := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=query_only(1)")
	if e != nil {
		d.failure(path, e)
		return d
	}
	defer db.Close()
	tx, e := db.Begin()
	if e != nil {
		d.failure(path, e)
		return d
	}
	defer tx.Rollback()
	var result string
	if e = tx.QueryRow("PRAGMA quick_check").Scan(&result); e != nil || result != "ok" {
		d.failure(path, e)
		return d
	}
	rows, e := tx.Query("SELECT k,v FROM records ORDER BY k")
	if e != nil {
		d.failure(path, e)
		return d
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var b []byte
		if e = rows.Scan(&k, &b); e != nil {
			d.failure(path, e)
			return d
		}
		d.Records++
		parts := strings.Split(k, "/")
		if len(parts) != 3 {
			continue
		}
		if !json.Valid(b) {
			d.add("record", k, hash(b), "Malformed record", "Keep an untouched copy. Restore only reviewed evidence.")
			continue
		}
		switch parts[1] {
		case "pending":
			d.Pending++
		case "flow":
			var f Flow
			if json.Unmarshal(b, &f) != nil || k != workflowKey(Input{Scope: f.Scope, Run: f.Run}) {
				d.add("identity", k, hash(b), "Run binding changed", "Reconcile the original run and session.")
				continue
			}
			if e := checkFlow(tx, f); e != nil {
				d.add("binding", k, hash(b), "Missing or inconsistent lesson, session or event record", "Compare the immutable sources and restore a consistent snapshot.")
				continue
			}
			if f.Phase == "held" {
				d.add("held", k, hash(f), "Paused "+f.Run+" awaiting reconciliation", "Confirm the original action did not complete. Obtain an authenticated lead receipt before resuming the original session.")
			}
			if f.Coach == "lead" && f.Phase == "awaiting-help" {
				d.add("loop", k, hash(f), "Repeated help failed", "Stop retries. Reassess the root cause or record takeover.")
			}
		case "state":
			var s State
			if json.Unmarshal(b, &s) != nil || !complete(s.Digest, s.Status) {
				d.add("lesson", k, hash(b), "Lesson state unreadable", "Inspect source and lesson revision.")
			}
			if s.Status == "qualified" && !approved(tx, k, s) {
				d.add("signature", k, hash(b), "Unverifiable approval", "Inspect reviewer key and revision. Never generate replacement approval automatically.")
			}
		case "releases":
			var versions []string
			if json.Unmarshal(b, &versions) != nil || len(versions) == 0 {
				d.add("index", k, hash(b), "Broken release index", "Compare signed review records and restore an intact snapshot.")
			}
		}
	}
	if e := rows.Err(); e != nil {
		d.failure(path, e)
	}
	return d
}
func (d *Diagnosis) failure(path string, e error) {
	code := "store"
	guide := "Preserve original database and journals. Validate a backup in isolation before replacing anything."
	if e != nil && (strings.Contains(strings.ToLower(e.Error()), "locked") || strings.Contains(strings.ToLower(e.Error()), "busy")) {
		code = "busy"
		guide = "Check active owner. Retry after release. Do not remove locks."
	}
	d.add(code, path, "", "Store cannot be checked", guide)
}
func checkFlow(tx *sql.Tx, f Flow) error {
	prefix := hash(f.Project) + "/"
	k := prefix + "state/" + hash(f.Scope)
	var s State
	var teacher Contribution
	var id, run string
	if get(tx, k, &s) != nil || s.Digest != f.Digest || get(tx, k+"/source", &id) != nil || get(tx, prefix+"source/"+hash(id), &teacher) != nil || hash([]any{f.Scope, teacher, s.Lesson}) != f.Digest || get(tx, prefix+"student/"+hash(f.Session), &run) != nil || run != f.Run {
		return invalid
	}
	var p Practice
	if get(tx, prefix+"practice/"+hash(f.Run), &p) != nil || p.Session != f.Session || p.Student != f.Model {
		return invalid
	}
	if f.Dimension != "" {
		var c Curriculum
		if get(tx, prefix+"flow/"+hash(f.Run)+"/curriculum", &c) != nil || !c.valid() || c.Dimension != f.Dimension {
			return invalid
		}
	}
	if f.Phase == "held" {
		switch f.Pending {
		case "practicing", "resuming", "awaiting-help", "review", "review-back", "teach-back", "revise":
		default:
			return invalid
		}
	}
	if f.Phase == "held" && (len(f.Events) == 0 || f.Events[len(f.Events)-1].Action != "hold" || f.Pending == "") {
		return invalid
	}
	seen := map[string]bool{}
	for _, e := range f.Events {
		if e.ID == "" || seen[e.ID] || e.Session != f.Session {
			return invalid
		}
		seen[e.ID] = true
	}
	return nil
}

func authorize(path, id string, a Authorization) bool {
	b, e := os.ReadFile(filepath.Join(filepath.Dir(path), "recovery.pub"))
	if e != nil {
		return false
	}
	k, e := hex.DecodeString(strings.TrimSpace(string(b)))
	if e != nil || len(k) != ed25519.PublicKeySize {
		return false
	}
	sig, e := hex.DecodeString(a.Signature)
	return e == nil && ed25519.Verify(k, approvalBytes(id, a), sig)
}
func approvalBytes(id string, a Authorization) []byte {
	b, _ := json.Marshal([]string{"lite-recover-v1", id, a.Snapshot, a.Run, a.Session, a.Receipt, a.Outcome})
	return b
}

type Authorization struct{ Actor, Session, Run, Receipt, Outcome, Snapshot, Signature string }

func restoreHeld(tx *sql.Tx, issue Issue, auth Authorization) error {
	if !issue.Recoverable || auth.Actor != "host" || auth.Outcome != "confirmed-not-completed" || !complete(auth.Receipt, auth.Session, auth.Run) || auth.Snapshot != issue.Snapshot {
		return invalid
	}
	var f Flow
	if get(tx, issue.Key, &f) != nil || f.Phase != "held" || hash(f) != auth.Snapshot || f.Session != auth.Session || f.Run != auth.Run || checkFlow(tx, f) != nil {
		return invalid
	}
	for _, ev := range f.Events {
		if ev.Receipt == auth.Receipt {
			return invalid
		}
	}
	if err := put(tx, "recovery/"+hash(auth.Receipt), issue.ID, false); err != nil {
		return err
	}
	if err := put(tx, "checkpoints/"+issue.ID, f, false); err != nil {
		return err
	}
	e := Event{Action: "recover", Actor: "host", Session: f.Session, ID: issue.ID, Receipt: auth.Receipt, Evidence: auth.Snapshot}
	if err := f.transition(e); err != nil {
		return err
	}
	f.Events = append(f.Events, e)
	return put(tx, issue.Key, f, true)
}
func recoverIssue(path, op, id string, in io.Reader) (any, error) {
	d := inspect(path)
	if op == "verify" {
		for _, x := range d.Issues {
			if x.ID == id || x.Code == "store" || x.Code == "missing" || x.Code == "wal" {
				return nil, errors.New("unresolved diagnostics")
			}
		}
		db, e := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
		if e != nil {
			return nil, e
		}
		defer db.Close()
		tx, e := db.Begin()
		if e != nil {
			return nil, e
		}
		defer tx.Rollback()
		var old, current Flow
		if get(tx, "checkpoints/"+id, &old) != nil || get(tx, workflowKey(Input{Scope: old.Scope, Run: old.Run}), &current) != nil || checkFlow(tx, current) != nil || current.Phase != old.Pending || current.Session != old.Session || len(current.Events) != len(old.Events)+1 || current.Events[len(old.Events)].ID != id {
			return nil, invalid
		}
		return "verified", nil
	}
	for _, issue := range d.Issues {
		if issue.ID != id {
			continue
		}
		if op == "plan" || op == "preview" {
			return map[string]any{"issue": issue, "backup": "transactional checkpoint of selected flow", "effect": "resume held phase only if reconciled; otherwise manual guidance", "rollback": "hold the original session again and inspect the checkpoint", "verify": "lite-skill recovery verify " + id}, nil
		}
		if op != "apply" || !issue.Recoverable {
			return nil, invalid
		}
		var a Authorization
		dec := json.NewDecoder(io.LimitReader(in, 8192))
		dec.DisallowUnknownFields()
		if dec.Decode(&a) != nil || dec.Decode(new(any)) != io.EOF || !authorize(path, id, a) {
			return nil, invalid
		}
		db, e := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=rw&_txlock=immediate")
		if e != nil {
			return nil, e
		}
		defer db.Close()
		tx, e := db.Begin()
		if e != nil {
			return nil, e
		}
		defer tx.Rollback()
		if e = restoreHeld(tx, issue, a); e != nil {
			return nil, e
		}
		return "resumed", tx.Commit()
	}
	return nil, fmt.Errorf("unknown or stale diagnostic %q", id)
}
func Health(args []string, in io.Reader, out io.Writer, check ManifestCheck) error {
	h, e := home()
	if e != nil {
		return e
	}
	path := filepath.Join(h, "private.db")
	if args[0] == "doctor" && (len(args) == 1 || len(args) == 2 && args[1] == "--json") {
		d := inspect(path)
		installation(&d, check)
		return json.NewEncoder(out).Encode(d)
	}
	if args[0] != "recovery" || len(args) != 3 {
		return invalid
	}
	v, e := recoverIssue(path, args[1], args[2], in)
	if e != nil {
		return e
	}
	return json.NewEncoder(out).Encode(v)
}

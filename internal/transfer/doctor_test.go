package transfer

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRecoveryPolicy(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "private.db")
	check := func(name string, ok bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			if !ok {
				t.Fatal(name)
			}
		})
	}
	check("no-store", inspect(path).Status == "degraded")
	_, e := os.Stat(path)
	check("no-create", os.IsNotExist(e))
	if e = os.WriteFile(path, []byte("bad fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	check("corruption", inspect(path).Status == "degraded")
	b, _ := os.ReadFile(path)
	check("preserve-original", string(b) == "bad fixture")
	path = filepath.Join(d, "practice.db")
	db, e := openAt(path)
	if e != nil {
		t.Fatal(e)
	}
	i := demo(d)
	v, e := step(db, "teach", i)
	if e != nil {
		t.Fatal(e)
	}
	i.Digest = v.(Flow).Digest
	other := i
	other.Run = "other"
	other.Event.Session = "other"
	control, e := step(db, "practice", other)
	if e != nil {
		t.Fatal(e)
	}
	i.Event = Event{Action: "hold", Actor: "host", Session: i.Event.Session, ID: "pause", Evidence: "unknown"}
	paused, e := step(db, "hold", i)
	if e != nil {
		t.Fatal(e)
	}
	_, e = step(db, "recover", i)
	check("no-legacy-bypass", e != nil)
	db.Close()
	before, _ := os.ReadFile(path)
	diagnosis := inspect(path)
	if len(diagnosis.Issues) != 1 {
		t.Fatal(diagnosis)
	}
	issue := diagnosis.Issues[0]
	check("held", issue.Code == "held")
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	auth := Authorization{Actor: "host", Session: i.Event.Session, Run: i.Run, Receipt: "r1", Snapshot: hash(paused), Outcome: "confirmed-not-completed"}
	call := func(op, id string, a Authorization, sign bool) error {
		if sign {
			a.Signature = hex.EncodeToString(ed25519.Sign(key, approvalBytes(id, a)))
		}
		b, _ := json.Marshal(a)
		_, e := recoverIssue(path, op, id, bytes.NewReader(b))
		return e
	}
	check("no-key", call("apply", issue.ID, auth, true) != nil)
	if e = os.WriteFile(filepath.Join(d, "recovery.pub"), []byte(hex.EncodeToString(key.Public().(ed25519.PublicKey))), 0600); e != nil {
		t.Fatal(e)
	}
	check("plan", call("plan", issue.ID, auth, false) == nil)
	check("preview", call("preview", issue.ID, auth, false) == nil)
	check("stale-id", call("apply", "stale", auth, true) != nil)
	check("no-approval", call("apply", issue.ID, auth, false) != nil)
	check("no-premature-verification", call("verify", issue.ID, auth, false) != nil)
	for _, v := range []struct {
		name   string
		change func(*Authorization)
	}{
		{"student", func(a *Authorization) { a.Actor = "student" }}, {"wrong-session", func(a *Authorization) { a.Session = "another" }},
		{"other-run", func(a *Authorization) { a.Run = "other" }}, {"stale-snapshot", func(a *Authorization) { a.Snapshot = "old" }},
		{"no-receipt", func(a *Authorization) { a.Receipt = "" }}, {"unknown", func(a *Authorization) { a.Outcome = "unknown" }},
	} {
		bad := auth
		v.change(&bad)
		check(v.name, call("apply", issue.ID, bad, true) != nil)
	}
	after, _ := os.ReadFile(path)
	check("denials-read-only", bytes.Equal(before, after))
	check("lead-approved", call("apply", issue.ID, auth, true) == nil)
	check("verify", call("verify", issue.ID, auth, false) == nil)
	check("no-double-apply", call("apply", issue.ID, auth, true) != nil)
	check("healthy", inspect(path).Status == "healthy")
	db, e = openAt(path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	got, e := step(db, "status", other)
	check("scope", e == nil && reflect.DeepEqual(got, control))
	got, e = step(db, "status", i)
	check("original-phase", e == nil && got.(Flow).Phase == "practicing")
}

// Only re-enter this test executable. No shell, provider or inherited credentials.
func TestProcessReplay(t *testing.T) {
	if os.Getenv("LITE_REPLAY_CHILD") == "1" {
		var i Input
		if e := json.NewDecoder(os.Stdin).Decode(&i); e != nil {
			t.Fatal(e)
		}
		if e := Workflow("next", bytes.NewReader(mustJSON(i)), os.Stdout); e != nil {
			t.Fatal(e)
		}
		return
	}
	dir := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(k, dir)
	}
	i := demo(dir)
	i.Curriculum = lessonCases()
	db, e := open()
	if e != nil {
		t.Fatal(e)
	}
	v, e := step(db, "teach", i)
	if e != nil {
		t.Fatal(e)
	}
	i.Digest = v.(Flow).Digest
	i.Event = Event{ID: "one", Actor: i.Model, Session: i.Event.Session, Answer: i.Curriculum.Key, Evidence: "one"}
	if _, e = step(db, "compare", i); e != nil {
		t.Fatal(e)
	}
	want, e := step(db, "next", i)
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	for _, name := range []string{"original", "fresh-reader"} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestProcessReplay$")
			cmd.Env = []string{"LITE_REPLAY_CHILD=1", "USERPROFILE=" + dir, "HOME=" + dir, "SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "TMP=" + dir, "TEMP=" + dir}
			cmd.Stdin = bytes.NewReader(mustJSON(i))
			data, e := cmd.CombinedOutput()
			if e != nil || !bytes.HasPrefix(data, mustJSON(want)) {
				t.Fatalf("restart: %s %v", data, e)
			}
		})
	}
}
func mustJSON(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}

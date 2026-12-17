package transfer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDurability(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "practice.db")
	db, e := openAt(path)
	if e != nil {
		t.Fatal(e)
	}
	i := demo(d)
	i.Curriculum = lessonCases()
	v, e := step(db, "teach", i)
	if e != nil {
		t.Fatal(e)
	}
	i.Digest = v.(Flow).Digest
	i.Event = Event{ID: "compare", Session: i.Event.Session, Actor: i.Model, Answer: &Answer{"B", "color", "paint"}, Evidence: "bad"}
	v, e = step(db, "compare", i)
	if e != nil {
		t.Fatal(e)
	}
	expected, e := step(db, "next", i)
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	db, e = openAt(path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	check := func(name string, ok bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			if !ok {
				t.Fatal(name)
			}
		})
	}
	got, e := step(db, "next", i)
	check("same-action", e == nil && reflect.DeepEqual(expected, got))
	dup, e := step(db, "compare", i)
	check("replayed-wrong-answer", e == nil && reflect.DeepEqual(dup, v))
	events, e := step(db, "history", i)
	check("one-event", e == nil && len(events.([]Event)) == 1)
	stale := i
	stale.Event.Answer = i.Curriculum.Key
	_, e = step(db, "compare", stale)
	check("no-event-overwrite", e != nil)
	stale = i
	stale.Digest = "bad"
	_, e = step(db, "status", stale)
	check("digest", e != nil)
	stale = i
	stale.Environment = "other"
	_, e = step(db, "profile", stale)
	check("environment", e != nil)
	stale = i
	stale.Model = sol
	_, e = step(db, "drill", stale)
	check("model", e != nil)
	stale = i
	stale.Version = "999"
	_, e = step(db, "next", stale)
	check("version", e != nil)
	stale = i
	stale.Project = filepath.Join(d, "test")
	_, e = step(db, "next", stale)
	check("project", e != nil)
	stale = i
	stale.Effort = "low"
	_, e = step(db, "next", stale)
	check("effort", e != nil)
	d1 := inspect(path)
	check("binding-healthy", d1.Status == "healthy")
	if _, e = db.Exec("DELETE FROM records WHERE k=?", workflowKey(i)+"/curriculum"); e != nil {
		t.Fatal(e)
	}
	check("binding-corrupt", inspect(path).Status == "degraded")
}
func TestOfflineSimulationNoUserState(t *testing.T) {
	dir := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(k, dir)
	}
	r, e := simulate()
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(r)
	if len(b) == 0 {
		t.Fatal("no evidence")
	}
	names, e := os.ReadDir(dir)
	if e != nil || len(names) > 0 {
		t.Fatal("changed user home")
	}
}

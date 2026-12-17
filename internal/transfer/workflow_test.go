package transfer

import (
	"encoding/json"
	"go/parser"
	"go/token"

	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Only these standard library capabilities and the existing embedded SQLite
// driver are allowed in the workflow. No SDK, network or subprocess fallback.
func TestOfflineBoundary(t *testing.T) {
	allowed := " bytes crypto/sha256 crypto/ed25519 database/sql encoding/hex encoding/json errors fmt io math os sort path/filepath strconv strings time modernc.org/sqlite "
	files, _ := filepath.Glob("*.go")
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, e := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if e != nil {
			t.Fatal(e)
		}
		for _, imp := range f.Imports {
			if !strings.Contains(allowed, " "+strings.Trim(imp.Path.Value, "\"")+" ") {
				t.Fatalf("unexpected dependency %s", imp.Path.Value)
			}
		}
	}
}
func TestReplayAfterRestart(t *testing.T) {
	a, e := replay(t.TempDir(), true)
	if e != nil {
		t.Fatal(e)
	}
	b, e := replay(t.TempDir(), false)
	if e != nil || !reflect.DeepEqual(a, b) {
		t.Fatal(a, b, e)
	}
}
func TestRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		verify     bool
		n          int
		want       string
	}{
		{"T04 no teacher", "", true, 0, ""}, {"T05 knowledge", "knowledge", true, 0, "wiki"}, {"T06 direction", "direction", true, 0, "advisor"},
		{"T08 deeper", "direction", true, 1, astra}, {"T09 taste", "judgment", true, 0, astra}, {"T10 demo", "capability", false, 0, astra},
		{"T14 repeated", "execution", false, 2, "lead"}, {"T15 lookup", "retrieval", true, 0, "wiki"},
		{"project facts", "project", true, 0, "brain"}, {"sol", "execution", false, 0, sol}, {"perception", "perception", false, 0, astra},
		{"tool", "tool", true, 0, "host"}, {"unclear", "requirement", true, 0, "host"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := route(Event{Kind: tc.kind, CanVerify: tc.verify}, tc.n, "gpt-6-luna"); got != tc.want {
				t.Fatal(got)
			}
		})
	}
}
func TestLedger(t *testing.T) {
	for _, name := range []string{"T01 capture", "T02 duplicate", "T03 candidate", "T04 independent", "T07 original", "T10 demonstrate", "T11 takeover", "T12 patch", "T13 incorrect", "T16 inactive", "T17 self approval", "T18 self grade", "T19 assisted", "T20 packet", "T21 project", "T22 stale", "T23 model", "T24 bounded", "T25 version conflict", "T26 restart", "T27 replay", "T28 held", "T29 fake", "T30 offline", "cancel", "late", "level", "misbound"} {
		t.Run(name, func(t *testing.T) {
			d := t.TempDir()
			path := filepath.Join(d, "store.db")
			db, e := openAt(path)
			if e != nil {
				t.Fatal(e)
			}
			defer func() { db.Close() }()
			i := demo(d)
			call := func(a string, ok bool) any {
				t.Helper()
				v, e := step(db, a, i)
				if (e == nil) != ok {
					t.Fatal(a, e)
				}
				return v
			}
			f := call("teach", true).(Flow)
			if name == "T02 duplicate" {
				if !reflect.DeepEqual(call("teach", true), f) {
					t.Fatal("duplicate")
				}
				return
			}
			i.Digest = f.Digest
			event := func(n int, ok bool) Flow {
				ev := scenario()[n]
				ev.ID = string(rune('A' + n))
				ev.Session = f.Session
				if ev.Actor == "" {
					ev.Actor = f.Model
				}
				i.Event = ev
				v := call(ev.Action, ok)
				if ok {
					return v.(Flow)
				}
				return Flow{}
			}
			check := func(ok bool) {
				t.Helper()
				if !ok {
					t.Fatal(name)
				}
			}
			switch name {
			case "T01 capture", "T03 candidate", "T16 inactive", "T23 model", "T29 fake":
				tx, _ := db.Begin()
				defer tx.Rollback()
				var c Contribution
				check(get(tx, hash(d)+"/source/"+hash(i.Source.ID), &c) == nil && c == i.Source)
				var s State
				check(get(tx, hash(d)+"/state/"+hash(i.Scope), &s) == nil && s.Status == "candidate")
				if name == "T23 model" {
					i.Model = sol
				}
				_, e := active(tx, i.Scope)
				check(e != nil)
				if name == "T29 fake" {
					check(simulated(c.ID))
					_, e = apply(tx, "qualify", Request{Scope: i.Scope, Digest: f.Digest, Suite: "mock"})
					check(e != nil)
				}
			case "T04 independent":
				event(3, true)
				r := event(4, true)
				check(!r.Assisted && r.Phase == "completed")
			case "T07 original":
				event(0, true)
				event(1, true)
				check(event(2, true).Session == f.Session)
			case "T10 demonstrate":
				event(0, true)
				event(1, true)
				event(2, true)
				event(3, true)
				event(4, true)
				event(5, true)
				check(event(6, true).LastHint != "")
			case "T11 takeover", "cancel":
				i.Event = Event{ID: "stop", Actor: "host", Session: f.Session, Evidence: "deadline"}
				a := "takeover"
				if name == "cancel" {
					a = "cancel"
				}
				r := call(a, true).(Flow)
				check(r.Assisted == (a == "takeover"))
				event(0, false)
			case "T12 patch", "T13 incorrect", "T19 assisted", "T25 version conflict":
				for n := 0; n < 12; n++ {
					r := event(n, true)
					if n == 6 {
						check(r.Back == nil && r.Phase == "resuming")
					}
				}
				if name == "T25 version conflict" {
					old := i
					i.Version = "2"
					i.Run = "conflict"
					i.Event.Session = "other"
					call("teach", true)
					i = old
					event(12, false)
					return
				}
				r := event(12, true)
				check(r.Assisted && r.Revision == "2")
				check(call("history", true) != nil)
			case "T17 self approval":
				call("qualify", false)
			case "T18 self grade":
				event(3, true)
				i.Event = Event{ID: "bad", Actor: i.Model, Session: f.Session, Receipt: "r", Evidence: "cases", Outcome: "pass"}
				call("review", false)
			case "T20 packet":
				b, _ := json.Marshal(call("next", true))
				check(strings.Contains(string(b), "Match the request") && !strings.Contains(string(b), "mock-teacher"))
			case "T21 project":
				i.Project = filepath.Join(d, "other")
				call("next", false)
			case "T22 stale":
				i.Digest = "old"
				call("next", false)
			case "T24 bounded":
				check(route(Event{Kind: "direction"}, 2, f.Model) == "lead")
			case "T26 restart":
				event(0, true)
				db.Close()
				db, e = openAt(path)
				check(e == nil)
				check(call("next", true).(Action).Adapter == "spot-advisor")
			case "T27 replay":
				event(0, true)
				event(0, true)
				check(len(call("history", true).([]Event)) == 1)
				i.Event.Observed = "collision"
				call("help", false)
			case "T28 held":
				i.Event = Event{ID: "hold", Actor: "host", Session: f.Session, Evidence: "timeout"}
				call("hold", true)
				event(0, false)
				check(call("next", true).(Action).Operation == "reconcile")
			case "T30 offline":
				check(studentChannel("real-provider") == "" && studentChannel("offload-auto") == "offload")
			case "late":
				event(1, false)
			case "misbound":
				i.Event = Event{Session: "other", Actor: f.Model, ID: "wrong", Artifact: "x", Evidence: "e"}
				call("submit", false)
			case "level":
				i.Level = 1
				check(!strings.Contains(call("wiki", true).(string), "Stale callback"))
			}
		})
	}
}

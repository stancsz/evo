package episodes

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoRAExport(t *testing.T) {
	db, e := open(t.TempDir(), digest("project"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	train, hold := "", ""
	for _, name := range []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"} {
		if split(name) == "train" {
			train = name
		} else {
			hold = name
		}
	}
	if train == "" || hold == "" {
		t.Fatal("bad fixture")
	}
	label := mapping{digest("A"), "guide.md", true}
	add := func(ep, family string) {
		r := Record{Episode: ep, ID: "first", Family: family, Model: "luna", Receipt: digest("one"), Reviewed: true, Kind: "attempt", Task: "Empty collector", Method: "private"}
		for _, v := range []Record{r, {Episode: ep, ID: "check", Family: family, Model: "qa", Receipt: digest("two"), Reviewed: true, Kind: "verified", Independent: true, Check: "test", Evidence: "private"}} {
			b, _ := json.Marshal(v)
			if _, e = db.Exec("INSERT INTO events VALUES(NULL,?,?,?,?,?)", "s", ep, "lead", 1, b); e != nil {
				t.Fatal(e)
			}
		}
	}
	add(label.Episode, train)
	path := filepath.Join(t.TempDir(), "train.jsonl")
	export := func() error {
		b, _ := json.Marshal([]mapping{label})
		return exportCoRA(db, path, bytes.NewReader(b), &bytes.Buffer{})
	}
	if e = export(); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(path)
	if e != nil || strings.TrimSpace(string(b)) != `{"input":{"query":"Empty collector"},"source":"guide.md"}` {
		t.Fatal(e, string(b))
	}
	if export() == nil {
		t.Fatal("overwrote prior dataset")
	}
	path += ".new"
	add(digest("B"), hold)
	if export() == nil {
		t.Fatal("held-out symptom leaked")
	}
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("partial export")
	}
}

func TestCoRAArguments(t *testing.T) {
	for _, input := range []string{`{"query":"a","command":"x"}`, `{"query":"x","failures":-1}`, `{}{}`, `{"query":"x","retries":4294967296}`} {
		var r coraInput
		if decodeOne(strings.NewReader(input), 32768, &r) == nil {
			t.Fatal(input)
		}
	}
}

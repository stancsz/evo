package episodes

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var usage = errors.New("expected collect enable|disable|status|doctor|report|purge --confirm|retain DAYS, student status [EPISODE]|record [--lesson]|recall FAMILY|lesson REF|otel REF, dataset stats|validate|export NEW_DIRECTORY")

func Run(args []string, in io.Reader, out io.Writer) error {
	if len(args) < 2 {
		return usage
	}
	if args[0] == "cora" && args[1] != "export" {
		return coraRuntime(args, in, out)
	}
	h, e := home()
	if e != nil {
		return e
	}
	op := strings.Join(args[:2], " ")
	if op == "collect observe" {
		if e := observe(h, in, out); e != nil {
			return errors.New("episode observation rejected")
		}
		return nil
	}
	if op == "collect enable" || op == "collect disable" {
		if e = os.MkdirAll(h, 0700); e != nil {
			return e
		}
		v := "0"
		if op == "collect enable" {
			v = "1"
		}
		return os.WriteFile(filepath.Join(h, "enabled"), []byte(v), 0600)
	}
	cwd, e := os.Getwd()
	if e != nil {
		return e
	}
	p, e := root(cwd)
	if e != nil {
		return e
	}
	db, e := open(h, p)
	if e != nil {
		return e
	}
	defer db.Close()
	enc := json.NewEncoder(out)
	switch op {
	case "cora export":
		if len(args) != 3 {
			return coraUsage
		}
		return exportCoRA(db, args[2], in, out)
	case "collect status", "collect report", "collect doctor":
		counts := map[string]int{}
		rows, e := db.Query("SELECT kind,count(*) FROM events GROUP BY kind UNION ALL SELECT reason,count FROM health")
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var k string
			var n int
			if e = rows.Scan(&k, &n); e != nil {
				return e
			}
			counts[k] = n
		}
		if e = rows.Err(); e != nil {
			return e
		}
		var recovered int
		if e = db.QueryRow("SELECT count(*) FROM live_turns").Scan(&recovered); e != nil {
			return e
		}
		var incomplete int
		if e = db.QueryRow("SELECT count(*) FROM events a WHERE kind='UserPromptSubmit' AND NOT EXISTS(SELECT 1 FROM events b WHERE b.episode=a.episode AND b.kind IN ('Stop','Interrupt'))").Scan(&incomplete); e != nil {
			return e
		}
		var issues []string
		if op == "collect doctor" {
			issues = diagnostics(counts)
		}
		return enc.Encode(map[string]any{"issues": issues, "enabled": enabled(h), "project": p, "events": counts, "metadata_turns": recovered, "incomplete": incomplete, "startup_observed": counts["SessionStart"] > 0, "version": 1})
	case "collect purge", "collect retain":
		if len(args) != 3 {
			return usage
		}
		if op == "collect purge" {
			if args[2] != "--confirm" {
				return usage
			}
			_, e = db.Exec("DELETE FROM events; DELETE FROM health; DELETE FROM lessons")
		} else {
			days, err := strconv.Atoi(args[2])
			if err != nil || days < 1 || days > 36500 {
				return usage
			}
			_, e = db.Exec("DELETE FROM events WHERE sid IN (SELECT sid FROM events GROUP BY sid HAVING max(at) < ?)", time.Now().AddDate(0, 0, -days).UnixMilli())
			if e == nil {
				_, e = db.Exec("DELETE FROM lessons WHERE at < ?", time.Now().AddDate(0, 0, -days).UnixNano())
			}
		}
		return e
	case "student recall", "student lesson", "student otel":
		return readLesson(db, args, out)
	case "student record":
		if len(args) == 3 && args[2] == "--lesson" {
			return saveLesson(db, h, in, out)
		}
		if len(args) != 2 {
			return usage
		}
		if !enabled(h) {
			return errors.New("collection disabled")
		}
		s, err := record(db, in)
		if err != nil {
			return err
		}
		return enc.Encode(s)
	case "student status":
		var ep string
		if len(args) == 3 {
			ep = args[2]
		} else if e = db.QueryRow("SELECT episode FROM events WHERE kind='UserPromptSubmit' ORDER BY n DESC LIMIT 1").Scan(&ep); e != nil {
			return e
		}
		var n int
		if e = db.QueryRow("SELECT count(*) FROM events WHERE episode=? AND kind='UserPromptSubmit'", ep).Scan(&n); e != nil || n != 1 {
			return bad
		}
		rs, err := records(db, ep)
		if err != nil {
			return err
		}
		s, err := replay(rs)
		if err != nil {
			return err
		}
		return enc.Encode(map[string]any{"episode": ep, "state": s})
	case "dataset stats", "dataset validate", "dataset export":
		dest := ""
		if op == "dataset export" {
			if len(args) != 3 || !filepath.IsAbs(args[2]) {
				return usage
			}
			dest = args[2]
		}
		return dataset(db, p, dest, enc)
	}
	return usage
}

type sample struct {
	Timeline                 []Observation
	Version                  int
	Episode, Family, Outcome string
	Events                   []Record
}

func split(family string) string {
	switch digest(family)[0] {
	case '0', '1':
		return "heldout"
	case '2', '3':
		return "validation"
	}
	return "train"
}
func dataset(db *sql.DB, p, dest string, enc *json.Encoder) error {
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	rows, e := tx.Query("SELECT DISTINCT episode FROM events WHERE kind='lead' ORDER BY episode")
	if e != nil {
		return e
	}
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		ids = append(ids, id)
	}
	if e = rows.Err(); e != nil {
		return e
	}
	rows.Close()
	counts := map[string]int{}
	files := map[string]string{"train": "", "validation": "", "heldout": "", "negative": ""}
	seen := map[string]string{}
	for _, id := range ids {
		rs, err := records(tx, id)
		if err != nil {
			return err
		}
		s, err := replay(rs)
		if err != nil {
			return err
		}
		part := split(s.Family)
		for _, r := range rs {
			if r.Episode != id {
				return bad
			}
			if r.Task != "" {
				key := strings.Join(strings.Fields(strings.ToLower(r.Task)), " ")
				if prior, ok := seen[key]; ok && prior != s.Family {
					return errors.New("conflicting task families")
				}
				seen[key] = s.Family
			}
		}
		if s.Next != "done" && s.Next != "review" {
			counts["pending"]++
			continue
		}
		if s.Outcome != "independent" && s.Outcome != "transfer-pass" {
			if part == "train" {
				part = "negative"
			}
		}
		timeline, err := observations(tx, id)
		if err != nil {
			return err
		}
		b, err := json.Marshal(sample{timeline, 1, id, s.Family, s.Outcome, rs})
		if err != nil {
			return err
		}
		files[part] += string(b) + "\n"
		counts[part]++
	}
	hashes := map[string]string{}
	for k, b := range files {
		hashes[k] = digest(b)
	}
	summary := map[string]any{"version": 1, "project": p, "counts": counts, "sha256": hashes}
	if dest != "" {
		if e = os.Mkdir(dest, 0700); e != nil {
			return e
		}
		for k, b := range files {
			if e = os.WriteFile(filepath.Join(dest, k+".jsonl"), []byte(b), 0600); e != nil {
				return e
			}
		}
		b, err := json.MarshalIndent(summary, "", "  ")
		if err != nil {
			return err
		}
		if e = os.WriteFile(filepath.Join(dest, "manifest.json"), b, 0600); e != nil {
			return e
		}
	}
	return enc.Encode(summary)
}

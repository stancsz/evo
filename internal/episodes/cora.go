package episodes

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

var procedure = regexp.MustCompile("^[a-zA-Z0-9_-]+[.]md$")
var coraUsage = errors.New("expected cora query [ABSOLUTE_BUNDLE] with JSON input, cora status, or cora export ABSOLUTE_NEW_JSONL with approved mappings on stdin")

type coraInput struct {
	Query    string  `json:"query"`
	Retries  *uint32 `json:"retries,omitempty"`
	Failures *uint32 `json:"failures,omitempty"`
}
type mapping struct {
	Episode   string `json:"episode"`
	Procedure string `json:"procedure"`
	Approved  bool   `json:"approved"`
}

func decodeOne(in io.Reader, limit int64, v any) error {
	b, e := io.ReadAll(io.LimitReader(in, limit+1))
	if e != nil || int64(len(b)) > limit || !utf8.Valid(b) {
		return coraUsage
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return coraUsage
	}
	return nil
}

// Only the original symptom is available before intervention. Never infer
// features from later failures, teacher text or unrelated telemetry spans.
func exportCoRA(db *sql.DB, dest string, in io.Reader, out io.Writer) error {
	var labels []mapping
	if !filepath.IsAbs(dest) || decodeOne(in, 1<<20, &labels) != nil || len(labels) == 0 {
		return coraUsage
	}
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var buf bytes.Buffer
	seen := map[string]bool{}
	// Reject ambiguous labels, including collisions with withheld partitions.
	rows, e := tx.Query("SELECT DISTINCT episode FROM events WHERE kind='lead'")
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
	normalize := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
	withheld := map[string]bool{}
	for _, id := range ids {
		rs, err := records(tx, id)
		if err != nil {
			return err
		}
		for _, r := range rs {
			if split(r.Family) != "train" && r.Task != "" {
				withheld[normalize(r.Task)] = true
			}
		}
	}
	sources := map[string]string{}
	for _, l := range labels {
		if !l.Approved || !hexID.MatchString(l.Episode) || seen[l.Episode] || !procedure.MatchString(l.Procedure) || strings.EqualFold(l.Procedure, "index.md") {
			return bad
		}
		seen[l.Episode] = true
		rs, err := records(tx, l.Episode)
		if err != nil {
			return err
		}
		state, err := replay(rs)
		if err != nil || state.Next != "done" || split(state.Family) != "train" || (state.Outcome != "independent" && state.Outcome != "transfer-pass") {
			return bad
		}
		symptom := ""
		for _, r := range rs {
			if r.Episode != l.Episode {
				return bad
			}
			if r.Kind == "attempt" {
				symptom = strings.TrimSpace(r.Task)
				break
			}
		}
		key := normalize(symptom)
		if symptom == "" || withheld[key] || (sources[key] != "" && sources[key] != l.Procedure) {
			return bad
		}
		sources[key] = l.Procedure
		if err = json.NewEncoder(&buf).Encode(map[string]any{"input": coraInput{Query: symptom}, "source": l.Procedure}); err != nil {
			return err
		}
	}
	f, e := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(buf.Bytes())
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return json.NewEncoder(out).Encode(map[string]any{"examples": len(labels), "sha256": digest(buf.String())})
}

// Use only the trusted sibling executable. Neither a project directory nor
// agent-supplied JSON can replace the program or supply command flags.
func coraRuntime(args []string, in io.Reader, out io.Writer) error {
	self, e := os.Executable()
	if e != nil {
		return e
	}
	dir := filepath.Dir(self)
	exe := filepath.Join(dir, "cora")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	bundle := filepath.Join(dir, "lite-skill.cora")
	action := "query"
	var data []byte
	if args[1] == "status" && len(args) == 2 {
		action = "validate"
	} else if args[1] == "query" && len(args) <= 3 {
		if len(args) == 3 {
			bundle = args[2]
			if !filepath.IsAbs(bundle) {
				return coraUsage
			}
		}
		var req coraInput
		if decodeOne(in, 32768, &req) != nil || strings.TrimSpace(req.Query) == "" || utf8.RuneCountInString(req.Query) > 2048 {
			return coraUsage
		}
		data, e = json.Marshal(req)
		if e != nil {
			return e
		}
	} else {
		return coraUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, action, bundle)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(data)
	b, e := cmd.Output()
	if e != nil {
		return errors.New("CoRA unavailable or invalid bundle; check sibling cora executable and bundle")
	}
	var reply struct {
		Status, Source, Evidence string
		Valid                    bool
	}
	if json.Unmarshal(b, &reply) != nil {
		return errors.New("invalid CoRA response")
	}
	if action == "validate" && reply.Valid {
		return json.NewEncoder(out).Encode(map[string]any{"enabled": true, "bundle": bundle})
	}
	if action == "query" {
		switch reply.Status {
		case "abstain":
			return json.NewEncoder(out).Encode(map[string]any{"status": "abstain", "source": nil, "evidence": nil})
		case "retrieved":
			if procedure.MatchString(reply.Source) && reply.Evidence != "" {
				_, e = out.Write(b)
				return e
			}
		}
	}
	return errors.New("invalid CoRA response")
}

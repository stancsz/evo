package learning

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// RecordCommand never captures arguments, result text, paths, or search queries.
func RecordCommand(op string, status int, started time.Time, size int64, stats *RetrievalStats) {
	if os.Getenv("OTEL_SDK_DISABLED") == "true" {
		return
	}
	switch op {
	case "index", "ask", "show", "audit", "profile", "compile", "benchmark", "search", "check", "materialize", "init", "optimize", "workflow", "inspect", "validate", "context", "install", "evidence", "wiki", "route", "checkpoint", "resume", "orchestrate":
	default:
		return
	}
	store, err := openDefault()
	if err != nil {
		return
	}
	defer store.Close()
	ctx := context.Background()
	if on, e := store.TelemetryEnabled(ctx); e != nil || !on {
		return
	}
	outcome := "verified"
	if status != 0 {
		outcome = "failed"
	}
	_ = store.AppendTelemetry(ctx, Metric{CreatedAt: time.Now(), Operation: "lite_skill." + op, Elapsed: time.Since(started), Outcome: outcome, ResponseBytes: size, Retrieval: stats})
}

func telemetryCommand(args []string) error {
	s, err := openDefault()
	if err != nil {
		return err
	}
	defer s.Close()
	file := filepath.Join(s.root, "telemetry.jsonl")
	if args[0] == "purge" {
		if len(args) != 2 || args[1] != "--confirm" {
			return errors.New("purge requires --confirm")
		}
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if args[0] == "export" && len(args) == 3 && args[1] == "--otlp" {
		return sendSignals(file, args[2])
	}
	if args[0] == "export" {
		if len(args) != 3 || args[1] != "--out" {
			return errors.New("export --out NEW.jsonl")
		}
		data, e := os.ReadFile(file)
		if e != nil {
			return e
		}
		return newFile(args[2], data)
	}
	if len(args) != 1 {
		return errors.New("report takes no arguments")
	}
	type counter struct {
		Runs, Failed, ResponseBytes                           int
		Queries, WithHits, Hits, Experiences, EstimatedTokens int
		ElapsedMS                                             float64
	}
	type field struct {
		Key   string
		Value struct{ IntValue string }
	}
	type span struct {
		Name, StartTimeUnixNano, EndTimeUnixNano string
		Status                                   struct{ Code int }
		Attributes                               []field
	}
	counts := map[string]*counter{}
	f, e := os.Open(file)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if e == nil {
		defer f.Close()
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			var row struct {
				ResourceSpans []struct{ ScopeSpans []struct{ Spans []span } }
			}
			if e = json.Unmarshal(scanner.Bytes(), &row); e != nil {
				return e
			}
			for _, r := range row.ResourceSpans {
				for _, ss := range r.ScopeSpans {
					for _, p := range ss.Spans {
						if counts[p.Name] == nil {
							counts[p.Name] = &counter{}
						}
						c := counts[p.Name]
						c.Runs++
						if p.Status.Code == 2 {
							c.Failed++
						}
						var start, end int64
						fmt.Sscan(p.StartTimeUnixNano, &start)
						fmt.Sscan(p.EndTimeUnixNano, &end)
						c.ElapsedMS += float64(end-start) / 1e6
						for _, a := range p.Attributes {
							var n int
							fmt.Sscan(a.Value.IntValue, &n)
							switch a.Key {
							case "lite_skill.retrieval.hits":
								c.Queries++
								c.Hits += n
								if n > 0 {
									c.WithHits++
								}
							case "lite_skill.retrieval.experiences":
								c.Experiences += n
							case "lite_skill.response.estimated_tokens":
								c.EstimatedTokens += n
							case "lite_skill.response.bytes":
								if n > 0 {
									c.ResponseBytes += n
								}
							}
						}
					}
				}
			}
		}
		if err := scanner.Err(); err != nil {
			return err
		}
	}
	metrics, e := s.Metrics(context.Background())
	if e != nil {
		return e
	}
	type cohort struct {
		Runs, Failures, Promoted, Checks int
		ElapsedMS                        int64
	}
	cohorts := map[string]*cohort{"without_recall": {}, "with_recall": {}}
	for _, r := range metrics {
		key := "without_recall"
		if r.LessonsUsed > 0 {
			key = "with_recall"
		}
		c := cohorts[key]
		c.Runs++
		c.Promoted += r.Promoted
		c.Checks += r.Checks
		c.ElapsedMS += r.Elapsed.Milliseconds()
		if r.Outcome != "verified" {
			c.Failures++
		}
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"local_spans": counts, "recent_verifications": cohorts, "billed_usd": nil, "estimated_savings": nil})
}

func newFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, e := f.Write(data)
	ce := f.Close()
	if e != nil {
		return e
	}
	return ce
}

func exportWiki(args []string) error {
	fs := flag.NewFlagSet("wiki export", flag.ContinueOnError)
	var scope Scope
	fs.StringVar(&scope.SkillID, "skill", "", "skill ID")
	fs.StringVar(&scope.Version, "version", "", "skill version")
	fs.StringVar(&scope.Trigger, "trigger", "", "trigger")
	out := fs.String("out", "", "new local bundle")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := validScope(scope); err != nil {
		return err
	}
	if *out == "" || fs.NArg() != 0 {
		return errors.New("wiki export requires --out NEW")
	}
	s, err := openDefault()
	if err != nil {
		return err
	}
	defer s.Close()
	lessons, err := s.Lessons(context.Background(), scope)
	if err != nil {
		return err
	}
	if err = os.Mkdir(*out, 0700); err != nil {
		return err
	}
	var index strings.Builder
	index.WriteString("---\nokf_version: \"0.2\"\n---\n# Verified recoveries\n\n")
	for _, l := range lessons {
		name := hash(l.Markdown) + ".md"
		if err = newFile(filepath.Join(*out, name), []byte(l.Markdown)); err != nil {
			return err
		}
		fmt.Fprintf(&index, "- [%s](%s)\n", l.EvidenceID, name)
	}
	return newFile(filepath.Join(*out, "index.md"), []byte(index.String()))
}

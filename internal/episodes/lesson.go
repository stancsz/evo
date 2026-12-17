package episodes

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/stancsz/lite-skill/internal/learning"
	collector "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	logs "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

// Explicit summaries never enter the qualification replay or training dataset.
type lesson struct {
	Receipt, Family, Problem, Cause, Method, Evidence, Boundary, Help, Outcome string
	DurationMS, InputTokens, OutputTokens                                      *int64
	Reviewed                                                                   bool
}
type lessonResult struct {
	Ref       string
	Telemetry bool
}

func (v lesson) valid() bool {
	if !v.Reviewed || !hexID.MatchString(v.Receipt) || !identifier.MatchString(v.Family) {
		return false
	}
	for _, s := range []string{v.Family, v.Problem, v.Cause, v.Method, v.Evidence, v.Boundary} {
		if strings.TrimSpace(s) == "" || len(s) > 2048 || unsafe.MatchString(s) {
			return false
		}
	}
	for _, n := range []*int64{v.DurationMS, v.InputTokens, v.OutputTokens} {
		if n != nil && *n < 0 {
			return false
		}
	}
	switch v.Help {
	case "none", "advisor", "sol", "astra", "mixed":
	default:
		return false
	}
	switch v.Outcome {
	case "verified", "failed", "withdrawn":
		return true
	}
	return false
}

// Store a single local OTLP log alongside its lesson, outside remote exports.
func lessonLog(ref string, v lesson, at int64) ([]byte, error) {
	attrs := []*common.KeyValue{}
	add := func(k, s string) {
		attrs = append(attrs, &common.KeyValue{Key: k, Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: s}}})
	}
	add("lesson.ref", ref)
	add("lesson.help", v.Help)
	add("lesson.outcome", v.Outcome)
	for _, m := range []struct {
		k string
		n *int64
	}{{"duration_ms", v.DurationMS}, {"input_tokens", v.InputTokens}, {"output_tokens", v.OutputTokens}} {
		if m.n != nil {
			attrs = append(attrs, &common.KeyValue{Key: m.k, Value: &common.AnyValue{Value: &common.AnyValue_IntValue{IntValue: *m.n}}})
		}
	}
	log := &logs.LogRecord{TimeUnixNano: uint64(at), Body: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: "lite_skill.student.lesson"}}, Attributes: attrs}
	scope := &logs.ScopeLogs{Scope: &common.InstrumentationScope{Name: "lite-skill"}, LogRecords: []*logs.LogRecord{log}}
	return protojson.Marshal(&collector.ExportLogsServiceRequest{ResourceLogs: []*logs.ResourceLogs{{ScopeLogs: []*logs.ScopeLogs{scope}}}})
}

func saveLesson(db *sql.DB, h string, in io.Reader, out io.Writer) error {
	flag, err := os.ReadFile(filepath.Join(h, "enabled"))
	if err != nil || string(flag) != "1" {
		return errors.New("collection disabled")
	}
	var v lesson
	raw, err := io.ReadAll(io.LimitReader(in, 65537))
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err != nil || len(raw) > 65536 || d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF || !v.valid() {
		return bad
	}
	store, err := learning.Open(filepath.Dir(h))
	if err != nil {
		return err
	}
	defer store.Close()
	ctx := context.Background()
	memory, err := store.LearningEnabled(ctx)
	if err != nil {
		return err
	}
	if !memory {
		return errors.New("memory disabled")
	}
	on, err := store.TelemetryEnabled(ctx)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(v)
	key := make([]byte, 16)
	if _, err = rand.Read(key); err != nil {
		return err
	}
	ref := hex.EncodeToString(key)
	at := time.Now().UnixNano()
	var signal []byte
	if on && enabled(h) {
		signal, err = lessonLog(ref, v, at)
		if err != nil {
			return err
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec("INSERT INTO lessons(receipt,ref,at,body,signal) VALUES(?,?,?,?,?) ON CONFLICT(receipt) DO NOTHING", v.Receipt, ref, at, body, signal)
	if err != nil {
		return err
	}
	var prior []byte
	var res lessonResult
	if err = tx.QueryRow("SELECT ref,body,signal IS NOT NULL FROM lessons WHERE receipt=?", v.Receipt).Scan(&res.Ref, &prior, &res.Telemetry); err != nil {
		return err
	}
	if !bytes.Equal(prior, body) {
		return errors.New("lesson receipt conflict")
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(res)
}

func readLesson(db *sql.DB, args []string, out io.Writer) error {
	if len(args) != 3 {
		return usage
	}
	key := args[2]
	enc := json.NewEncoder(out)
	if args[1] == "recall" {
		if !identifier.MatchString(key) {
			return bad
		}
		rows, err := db.Query("SELECT ref,body FROM lessons WHERE json_extract(CAST(body AS TEXT),'$.Family')=? ORDER BY at DESC LIMIT 5", key)
		if err != nil {
			return err
		}
		defer rows.Close()
		hits := []map[string]string{}
		for rows.Next() {
			var ref string
			var data []byte
			var v lesson
			if rows.Scan(&ref, &data) != nil || json.Unmarshal(data, &v) != nil || !v.valid() {
				return bad
			}
			hits = append(hits, map[string]string{"Ref": ref, "Outcome": v.Outcome, "Problem": v.Problem, "Boundary": v.Boundary})
		}
		if err = rows.Err(); err != nil {
			return err
		}
		return enc.Encode(hits)
	}
	if _, err := hex.DecodeString(key); err != nil || len(key) != 32 {
		return bad
	}
	var data []byte
	if args[1] == "otel" {
		if err := db.QueryRow("SELECT signal FROM lessons WHERE ref=? AND signal IS NOT NULL", key).Scan(&data); err != nil {
			return err
		}
		return enc.Encode(json.RawMessage(data))
	}
	if err := db.QueryRow("SELECT body FROM lessons WHERE ref=?", key).Scan(&data); err != nil {
		return err
	}
	return enc.Encode(json.RawMessage(data))
}

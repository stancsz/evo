package episodes

import (
	"bytes"
	"encoding/json"
	collector "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"io"
	"strings"
	"testing"
)

func TestLessonRoundTrip(t *testing.T) {
	t.Setenv("LITE_SKILL_HOME", t.TempDir())
	t.Setenv("OTEL_SDK_DISABLED", "")
	t.Setenv("CODEX_ORCHESTRATOR_TELEMETRY", "")
	project := t.TempDir()
	t.Chdir(project)
	call := func(cmd string, v lesson, ok bool) string {
		t.Helper()
		b, _ := json.Marshal(v)
		var out bytes.Buffer
		err := Run(strings.Fields(cmd), bytes.NewReader(b), &out)
		if (err == nil) != ok {
			t.Fatalf("%s: %v %s", cmd, err, out.String())
		}
		return out.String()
	}
	v := lesson{Receipt: digest("one"), Family: "retry", Problem: "private-canary", Cause: "stale", Method: "refresh", Evidence: "passed", Boundary: "local", Help: "sol", Outcome: "verified", Reviewed: true}
	const save = "student record --lesson"
	call(save, v, false)
	call("collect enable", v, true)
	call("student record", v, false)
	b, _ := json.Marshal(v)
	pr, pw := io.Pipe()
	pr.Close()
	if Run(strings.Fields(save), bytes.NewReader(b), pw) == nil {
		t.Fatal("expected broken output")
	}
	pw.Close()
	first := call(save, v, true)
	var res lessonResult
	if json.Unmarshal([]byte(first), &res) != nil || !res.Telemetry || len(res.Ref) != 32 || first != call(save, v, true) {
		t.Fatal(first)
	}
	a := res.Ref
	v.Method = "changed"
	call(save, v, false)
	v.Receipt = digest("two")
	if json.Unmarshal([]byte(call(save, v, true)), &res) != nil || res.Ref == a {
		t.Fatal("ref collision")
	}
	if !strings.Contains(call("student lesson "+a, v, true), "refresh") {
		t.Fatal("lost private method")
	}
	for _, ref := range []string{a, res.Ref} {
		raw := call("student otel "+ref, v, true)
		var req collector.ExportLogsServiceRequest
		if protojson.Unmarshal([]byte(raw), &req) != nil || !strings.Contains(raw, ref) || strings.Contains(raw, "canary") || strings.Contains(raw, "refresh") || strings.Contains(raw, v.Receipt) || len(req.ResourceLogs[0].ScopeLogs[0].LogRecords) != 1 {
			t.Fatal(raw)
		}
	}
	if strings.Count(call("student recall retry", v, true), "private-canary") != 2 || strings.TrimSpace(call("student recall different", v, true)) != "[]" {
		t.Fatal("wrong family or duplicate")
	}
	t.Chdir(t.TempDir())
	call("student otel "+a, v, false)
	call("student lesson "+a, v, false)
	t.Chdir(project)
	t.Setenv("OTEL_SDK_DISABLED", "true")
	v.Receipt = digest("off")
	if json.Unmarshal([]byte(call(save, v, true)), &res) != nil || res.Telemetry {
		t.Fatal("opt-out")
	}
	call("student otel "+res.Ref, v, false)
	t.Setenv("OTEL_SDK_DISABLED", "")
	if json.Unmarshal([]byte(call(save, v, true)), &res) != nil || res.Telemetry {
		t.Fatal("unexpected backfill")
	}
	v.Reviewed = false
	call(save, v, false)
	v.Reviewed = true
	v.Method = "password"
	call(save, v, false)
	call("collect purge --confirm", v, true)
	call("student lesson "+a, v, false)
	call("student otel "+a, v, false)
}

package learning

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

var telemetryMu sync.Mutex

func appendOTLP(ctx context.Context, root string, metric Metric, maxLines int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if maxLines < 3 {
		return errors.New("telemetry retention must allow at least three signal records")
	}
	now := metric.CreatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nanos := uint64(now.UnixNano())
	resource := &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
		{Key: "service.name", Value: stringValue("lite-skill")},
		{Key: "learning.scope_hash", Value: stringValue(metric.ScopeHash)},
		{Key: "learning.outcome", Value: stringValue(metric.Outcome)},
	}}
	traceID, spanID := randomBytes(16), randomBytes(8)
	if b, e := hex.DecodeString(metric.RunID); e == nil && len(b) == 16 {
		traceID = b
	}
	if metric.Operation == "" {
		metric.Operation = "learning.run"
	}
	span := &tracepb.Span{
		TraceId: traceID, SpanId: spanID, Name: metric.Operation, Kind: tracepb.Span_SPAN_KIND_INTERNAL,
		StartTimeUnixNano: uint64(now.Add(-metric.Elapsed).UnixNano()), EndTimeUnixNano: nanos,
		Attributes: []*commonpb.KeyValue{
			intAttr("lite_skill.response.bytes", metric.ResponseBytes), intAttr("lite_skill.memory.recall", int64(metric.LessonsUsed)),
			intAttr("learning.verification.calls", int64(metric.Checks)),
			intAttr("lite_skill.memory.verified", int64(metric.Promoted)),
		},
	}
	if stats := metric.Retrieval; stats != nil {
		span.Attributes = append(span.Attributes, intAttr("lite_skill.retrieval.hits", int64(stats.Hits)), intAttr("lite_skill.retrieval.experiences", int64(stats.Experiences)), intAttr("lite_skill.response.estimated_tokens", (metric.ResponseBytes+3)/4))
	}
	if metric.Outcome == "verified" {
		span.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK}
	} else {
		span.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR}
	}
	scope := &commonpb.InstrumentationScope{Name: "lite-skill", Version: "0.1.0"}
	traces := &collectortracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{Resource: resource, ScopeSpans: []*tracepb.ScopeSpans{{Scope: scope, Spans: []*tracepb.Span{span}}}}}}
	iteration := &metricspb.Metric{Name: "lite_skill.run.count", Unit: "{run}", Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
		DataPoints:             []*metricspb.NumberDataPoint{{TimeUnixNano: nanos, Value: &metricspb.NumberDataPoint_AsInt{AsInt: 1}}},
		AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA, IsMonotonic: true,
	}}}
	lessons := &metricspb.Metric{Name: "lite_skill.memory.recall", Unit: "{lesson}", Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
		DataPoints:             []*metricspb.NumberDataPoint{{TimeUnixNano: nanos, Value: &metricspb.NumberDataPoint_AsInt{AsInt: int64(metric.LessonsUsed)}}},
		AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA, IsMonotonic: true,
	}}}
	duration := &metricspb.Metric{Name: "lite_skill.run.duration", Unit: "ms", Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{
		DataPoints: []*metricspb.NumberDataPoint{{TimeUnixNano: nanos, Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: float64(metric.Elapsed.Milliseconds())}}},
	}}}
	metrics := &collectormetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{Resource: resource, ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: scope, Metrics: []*metricspb.Metric{iteration, lessons, duration}}}}}}
	log := &logspb.LogRecord{TraceId: traceID, SpanId: spanID,
		TimeUnixNano: nanos, SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_INFO, SeverityText: "INFO",
		Body:       &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: metric.Operation}},
		Attributes: []*commonpb.KeyValue{intAttr("lite_skill.memory.recall", int64(metric.LessonsUsed)), intAttr("learning.verification.calls", int64(metric.Checks)), intAttr("lite_skill.memory.verified", int64(metric.Promoted))},
	}
	logs := &collectorlogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{Resource: resource, ScopeLogs: []*logspb.ScopeLogs{{Scope: scope, LogRecords: []*logspb.LogRecord{log}}}}}}
	payloads := []proto.Message{traces, metrics, logs}
	lines := make([][]byte, 0, len(payloads))
	for _, payload := range payloads {
		line, err := (protojson.MarshalOptions{UseEnumNumbers: true}).Marshal(payload)
		if err != nil {
			return err
		}
		// OTLP JSON uses hexadecimal identifiers, unlike generic ProtoJSON.
		for _, id := range [][]byte{traceID, spanID} {
			line = bytes.ReplaceAll(line, []byte("\""+base64.StdEncoding.EncodeToString(id)+"\""), []byte("\""+hex.EncodeToString(id)+"\""))
		}
		lines = append(lines, line)
	}

	return appendOTLPLines(root, lines, maxLines)
}

// appendOTLPLines appends one local OTel payload to the telemetry log with
// bounded retention and private permissions.
func appendOTLPLines(root string, lines [][]byte, maxLines int) error {
	if maxLines < 3 {
		return errors.New("telemetry retention must allow at least three signal records")
	}
	telemetryMu.Lock()
	defer telemetryMu.Unlock()
	path := filepath.Join(root, "telemetry.jsonl")
	if info, e := os.Lstat(path); e == nil && !info.Mode().IsRegular() {
		return errors.New("invalid telemetry file")
	}
	if info, e := os.Stat(path); e == nil && info.Size() < 8<<20 && maxLines >= 9999 {
		// Single append per run, rotate periodically rather than rewriting the log on every call.
		if info.ModTime().After(time.Now().Add(-30 * 24 * time.Hour)) {
			f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
			if e != nil {
				return e
			}
			_, e = f.Write(append(bytes.Join(lines, []byte("\n")), '\n'))
			ce := f.Close()
			if e != nil {
				return e
			}
			return ce
		}
	}
	existing, e := os.ReadFile(path)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if info, e := os.Stat(path); e == nil && info.ModTime().Before(time.Now().Add(-30*24*time.Hour)) {
		existing = nil
	}
	old := strings.Split(strings.TrimSpace(string(existing)), "\n")
	if len(old) == 1 && old[0] == "" {
		old = nil
	}
	keep := maxLines - maxLines%3 - len(lines)
	if keep > 3000 {
		keep = 3000
	}
	if keep < 0 {
		keep = 0
	}
	if len(old) > keep {
		old = old[len(old)-keep:]
	}
	tmp, err := os.CreateTemp(root, "telemetry-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	for _, line := range old {
		if line != "" {
			if _, err = tmp.Write(append([]byte(line), '\n')); err != nil {
				tmp.Close()
				return err
			}
		}
	}
	for _, line := range lines {
		if _, err = tmp.Write(append(line, '\n')); err != nil {
			tmp.Close()
			return err
		}
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func stringValue(value string) *commonpb.AnyValue {
	return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: value}}
}
func intAttr(key string, value int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: value}}}
}
func randomBytes(size int) []byte {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return make([]byte, size)
	}
	return b
}

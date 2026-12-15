package learning

import (
	"context"
	"crypto/rand"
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
		{Key: "service.name", Value: stringValue("lite-skill-learning")},
		{Key: "learning.scope_hash", Value: stringValue(metric.ScopeHash)},
		{Key: "learning.outcome", Value: stringValue(metric.Outcome)},
	}}
	traceID, spanID := randomBytes(16), randomBytes(8)
	span := &tracepb.Span{
		TraceId: traceID, SpanId: spanID, Name: "learning.run", Kind: tracepb.Span_SPAN_KIND_INTERNAL,
		StartTimeUnixNano: uint64(now.Add(-metric.Elapsed).UnixNano()), EndTimeUnixNano: nanos,
		Attributes: []*commonpb.KeyValue{
			intAttr("learning.lessons.used", int64(metric.LessonsUsed)),
			intAttr("learning.verification.calls", int64(metric.Checks)),
			intAttr("learning.candidate.promoted", int64(metric.Promoted)),
		},
	}
	if metric.Outcome == "verified" {
		span.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK}
	} else {
		span.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR}
	}
	scope := &commonpb.InstrumentationScope{Name: "lite-skill-learning", Version: "0.1.0"}
	traces := &collectortracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{Resource: resource, ScopeSpans: []*tracepb.ScopeSpans{{Scope: scope, Spans: []*tracepb.Span{span}}}}}}
	iteration := &metricspb.Metric{Name: "learning.iterations", Unit: "{run}", Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
		DataPoints:             []*metricspb.NumberDataPoint{{TimeUnixNano: nanos, Value: &metricspb.NumberDataPoint_AsInt{AsInt: 1}}},
		AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA, IsMonotonic: true,
	}}}
	lessons := &metricspb.Metric{Name: "learning.lessons.used", Unit: "{lesson}", Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
		DataPoints:             []*metricspb.NumberDataPoint{{TimeUnixNano: nanos, Value: &metricspb.NumberDataPoint_AsInt{AsInt: int64(metric.LessonsUsed)}}},
		AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA, IsMonotonic: true,
	}}}
	duration := &metricspb.Metric{Name: "learning.iteration.duration", Unit: "ms", Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{
		DataPoints: []*metricspb.NumberDataPoint{{TimeUnixNano: nanos, Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: float64(metric.Elapsed.Milliseconds())}}},
	}}}
	metrics := &collectormetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{Resource: resource, ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: scope, Metrics: []*metricspb.Metric{iteration, lessons, duration}}}}}}
	log := &logspb.LogRecord{
		TimeUnixNano: nanos, SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_INFO, SeverityText: "INFO",
		Body:       &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "learning iteration completed"}},
		Attributes: []*commonpb.KeyValue{intAttr("learning.lessons.used", int64(metric.LessonsUsed)), intAttr("learning.verification.calls", int64(metric.Checks)), intAttr("learning.candidate.promoted", int64(metric.Promoted))},
	}
	logs := &collectorlogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{Resource: resource, ScopeLogs: []*logspb.ScopeLogs{{Scope: scope, LogRecords: []*logspb.LogRecord{log}}}}}}
	payloads := []proto.Message{traces, metrics, logs}
	lines := make([][]byte, 0, len(payloads))
	for _, payload := range payloads {
		line, err := protojson.Marshal(payload)
		if err != nil {
			return err
		}
		lines = append(lines, line)
	}

	telemetryMu.Lock()
	defer telemetryMu.Unlock()
	path := filepath.Join(root, "telemetry.jsonl")
	existing, _ := os.ReadFile(path)
	old := strings.Split(strings.TrimSpace(string(existing)), "\n")
	if len(old) == 1 && old[0] == "" {
		old = nil
	}
	keep := maxLines - len(lines)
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

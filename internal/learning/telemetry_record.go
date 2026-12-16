package learning

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"os"
	"strings"
	"time"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricpb "go.opentelemetry.io/proto/otlp/metrics/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// TelemetryRecord is one bounded, structured local fact about a host
// session. It carries allowlisted values only: no raw text, prompt, code,
// credential, filesystem path, session identifier or thread identifier.
type TelemetryRecord struct {
	Source            string
	Event             string
	Status            string
	Role              string
	Model             string
	Effort            string
	TurnOrdinal       int
	Duration          time.Duration
	InputTokens       *int64
	CachedInputTokens *int64
	OutputTokens      *int64
	ReasoningTokens   *int64
	TotalTokens       *int64
	ContextWindow     int64
	Reuse             *bool
	BilledUSD         *float64
	EstimatedUSD      *float64
	PriceVersion      string
	Coverage          string
	Quality           string
	Attempts          int
	Retries           int
	Failures          int
	Verified          int
	Subagents         int
}

// AppendTelemetryRecord writes one local structured record into the home
// telemetry log. The record never leaves the machine and never carries an
// identifier.
func AppendTelemetryRecord(home string, record TelemetryRecord) error {
	if home == "" {
		return os.ErrInvalid
	}
	return appendOTLPRecord(home, "lite_skill.telemetry", telemetryAttributes(record), record.Duration)
}

// telemetryAttributes builds the fixed attribute set of one telemetry record.
func telemetryAttributes(record TelemetryRecord) []*commonpb.KeyValue {
	attributes := []*commonpb.KeyValue{
		{Key: "lite_skill.telemetry.source", Value: stringValue(telemetryBounded(record.Source))},
		{Key: "lite_skill.telemetry.event", Value: stringValue(telemetryBounded(record.Event))},
	}
	add := func(key, value string) {
		if value == "" {
			return
		}
		attributes = append(attributes, &commonpb.KeyValue{Key: key, Value: stringValue(telemetryBounded(value))})
	}
	add("lite_skill.telemetry.status", record.Status)
	add("lite_skill.telemetry.role", record.Role)
	add("lite_skill.telemetry.model", record.Model)
	add("lite_skill.telemetry.effort", record.Effort)
	add("lite_skill.telemetry.price_version", record.PriceVersion)
	add("lite_skill.telemetry.coverage", record.Coverage)
	add("lite_skill.telemetry.quality", record.Quality)
	if record.TurnOrdinal > 0 {
		attributes = append(attributes, intAttr("lite_skill.telemetry.turn_ordinal", int64(record.TurnOrdinal)))
	}
	addInt := func(key string, value *int64) {
		if value == nil {
			return
		}
		attributes = append(attributes, intAttr(key, *value))
	}
	addInt("lite_skill.telemetry.input_tokens", record.InputTokens)
	addInt("lite_skill.telemetry.cached_input_tokens", record.CachedInputTokens)
	addInt("lite_skill.telemetry.output_tokens", record.OutputTokens)
	addInt("lite_skill.telemetry.reasoning_tokens", record.ReasoningTokens)
	addInt("lite_skill.telemetry.total_tokens", record.TotalTokens)
	if record.ContextWindow > 0 {
		attributes = append(attributes, intAttr("lite_skill.telemetry.context_window", record.ContextWindow))
	}
	if record.Reuse != nil {
		attributes = append(attributes, &commonpb.KeyValue{Key: "lite_skill.telemetry.reuse", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: *record.Reuse}}})
	}
	if record.BilledUSD != nil {
		attributes = append(attributes, &commonpb.KeyValue{Key: "lite_skill.telemetry.billed_usd", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: *record.BilledUSD}}})
	}
	if record.EstimatedUSD != nil {
		attributes = append(attributes, &commonpb.KeyValue{Key: "lite_skill.telemetry.estimated_usd", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: *record.EstimatedUSD}}})
	}
	for _, entry := range []struct {
		key   string
		value int
	}{
		{"lite_skill.telemetry.attempts", record.Attempts},
		{"lite_skill.telemetry.retries", record.Retries},
		{"lite_skill.telemetry.failures", record.Failures},
		{"lite_skill.telemetry.verified", record.Verified},
		{"lite_skill.telemetry.subagents", record.Subagents},
	} {
		if entry.value > 0 {
			attributes = append(attributes, intAttr(entry.key, int64(entry.value)))
		}
	}
	attributes = append(attributes, intAttr("lite_skill.telemetry.elapsed_ms", record.Duration.Milliseconds()))
	return attributes
}

// telemetryBounded keeps a recorded value short and free of control
// characters.
func telemetryBounded(value string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, value)
	if len(cleaned) > 64 {
		return cleaned[:64]
	}
	return cleaned
}

// appendOTLPRecord writes one local trace, metric and log record with the
// shared OTLP writer of this package.
func appendOTLPRecord(home, operation string, attributes []*commonpb.KeyValue, elapsed time.Duration) error {
	if home == "" {
		return os.ErrInvalid
	}
	if elapsed < 0 {
		elapsed = 0
	}
	now := time.Now().UTC()
	nanos := uint64(now.UnixNano())
	traceID, spanID := randomBytes(16), randomBytes(8)
	span := &tracepb.Span{
		TraceId: traceID, SpanId: spanID, Name: operation, Kind: tracepb.Span_SPAN_KIND_INTERNAL,
		StartTimeUnixNano: uint64(now.Add(-elapsed).UnixNano()), EndTimeUnixNano: nanos,
		Attributes: attributes,
	}
	resource := &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
		{Key: "service.name", Value: stringValue("lite-skill")},
		{Key: "lite_skill.telemetry.operation", Value: stringValue(operation)},
	}}
	scope := &commonpb.InstrumentationScope{Name: "lite-skill", Version: "0.1.0"}
	traces := &collectortracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{Resource: resource, ScopeSpans: []*tracepb.ScopeSpans{{Scope: scope, Spans: []*tracepb.Span{span}}}}}}
	duration := &metricspb.Metric{Name: "lite_skill.telemetry.elapsed_ms", Unit: "ms", Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{
		DataPoints: []*metricspb.NumberDataPoint{{TimeUnixNano: nanos, Value: &metricspb.NumberDataPoint_AsInt{AsInt: elapsed.Milliseconds()}}},
	}}}
	metrics := &collectormetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricpb.ResourceMetrics{{Resource: resource, ScopeMetrics: []*metricpb.ScopeMetrics{{Scope: scope, Metrics: []*metricpb.Metric{duration}}}}}}
	logs := &collectorlogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{Resource: resource, ScopeLogs: []*logspb.ScopeLogs{{Scope: scope, LogRecords: []*logspb.LogRecord{{
		TraceId: traceID, SpanId: spanID,
		TimeUnixNano: nanos, SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_INFO, SeverityText: "INFO",
		Body:       &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: operation}},
		Attributes: attributes,
	}}}}}}}
	payloads := []proto.Message{traces, metrics, logs}
	lines := make([][]byte, 0, len(payloads))
	for _, payload := range payloads {
		line, err := (protojson.MarshalOptions{UseEnumNumbers: true}).Marshal(payload)
		if err != nil {
			return err
		}
		line = bytes.ReplaceAll(line, []byte(`"`+base64.StdEncoding.EncodeToString(traceID)+`"`), []byte(`"`+hex.EncodeToString(traceID)+`"`))
		line = bytes.ReplaceAll(line, []byte(`"`+base64.StdEncoding.EncodeToString(spanID)+`"`), []byte(`"`+hex.EncodeToString(spanID)+`"`))
		lines = append(lines, line)
	}
	return appendOTLPLines(home, lines, 10000)
}

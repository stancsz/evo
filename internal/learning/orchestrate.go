package learning

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
) // OrchestratorRecord is one bounded, structured local record of an
// orchestrate action. It carries allowlisted values only: no raw text,
// command line, identifier, path or secret.
type OrchestratorRecord struct {
	Action                string
	Status                string
	Outcome               string
	Elapsed               time.Duration
	RouteKind             string
	RequestedModel        string
	RequestedEffort       string
	RequestedWorker       string
	RequestedAdapter      string
	RecommendedLeadModel  string
	RecommendedLeadEffort string
	ActualModel           string
	ActualEffort          string
	ProjectScope          string
	TaskScope             string
	SessionScope          string
	PolicyDigest          string
	HookEvent             string
	GuardDecision         string
	ReasonCode            string
	Failures              int
	AmbiguousFailures     int
	Rework                int
	Verified              bool
	LearningStatus        string
	ScopeCount            int
	SessionReused         *bool
	InputTokens           *int64
	CachedInputTokens     *int64
	OutputTokens          *int64
	BilledUSD             *float64
	EstimatedUSD          *float64
}

// OrchestratorTelemetryEnabled reports whether one local orchestrate record
// may be written. It never creates the learning database.
func OrchestratorTelemetryEnabled(home string) bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("CODEX_ORCHESTRATOR_TELEMETRY")), "off") {
		return false
	}
	info, err := os.Stat(filepath.Join(home, "learning.sqlite"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true
		}
		return false
	}
	if !info.Mode().IsRegular() {
		return false
	}
	store, err := Open(home)
	if err != nil {
		return false
	}
	defer store.Close()
	enabled, err := store.TelemetryEnabled(context.Background())
	if err != nil {
		return false
	}
	return enabled
}

// AppendOrchestratorRecord writes one local structured record per orchestrate
// action into the home telemetry log. The record never leaves the machine.
func AppendOrchestratorRecord(home string, record OrchestratorRecord) error {
	if home == "" {
		return os.ErrInvalid
	}
	now := time.Now().UTC()
	attributes := orchestratorAttributes(record)
	elapsed := record.Elapsed
	if elapsed < 0 {
		elapsed = 0
	}
	operation := "lite_skill.orchestrate"
	traceID, spanID := randomBytes(16), randomBytes(8)
	span := &tracepb.Span{
		TraceId: traceID, SpanId: spanID, Name: operation, Kind: tracepb.Span_SPAN_KIND_INTERNAL,
		StartTimeUnixNano: uint64(now.Add(-elapsed).UnixNano()), EndTimeUnixNano: uint64(now.UnixNano()),
		Attributes: attributes,
	}
	traces := &collectortracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
		{Key: "service.name", Value: stringValue("lite-skill")},
		{Key: "lite_skill.orchestrate.action", Value: stringValue(orchestratorBounded(record.Action))},
	}}, ScopeSpans: []*tracepb.ScopeSpans{{Scope: &commonpb.InstrumentationScope{Name: "lite-skill", Version: "0.1.0"}, Spans: []*tracepb.Span{span}}}}}}
	duration := &metricspb.Metric{Name: "lite_skill.orchestrate.elapsed_ms", Unit: "ms", Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{
		DataPoints: []*metricspb.NumberDataPoint{{TimeUnixNano: uint64(now.UnixNano()), Value: &metricspb.NumberDataPoint_AsInt{AsInt: elapsed.Milliseconds()}}},
	}}}
	metrics := &collectormetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
		{Key: "service.name", Value: stringValue("lite-skill")},
	}}, ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: &commonpb.InstrumentationScope{Name: "lite-skill", Version: "0.1.0"}, Metrics: []*metricspb.Metric{duration}}}}}}
	logs := &collectorlogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
		{Key: "service.name", Value: stringValue("lite-skill")},
	}}, ScopeLogs: []*logspb.ScopeLogs{{Scope: &commonpb.InstrumentationScope{Name: "lite-skill", Version: "0.1.0"}, LogRecords: []*logspb.LogRecord{{
		TraceId: traceID, SpanId: spanID,
		TimeUnixNano: uint64(now.UnixNano()), SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_INFO, SeverityText: "INFO",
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
		// The trace and span identifiers are hex, like the existing writer.
		line = bytes.ReplaceAll(line, []byte(`"`+base64.StdEncoding.EncodeToString(traceID)+`"`), []byte(`"`+hex.EncodeToString(traceID)+`"`))
		line = bytes.ReplaceAll(line, []byte(`"`+base64.StdEncoding.EncodeToString(spanID)+`"`), []byte(`"`+hex.EncodeToString(spanID)+`"`))
		lines = append(lines, line)
	}
	return appendOTLPLines(home, lines, 10000)
}

// orchestratorAttributes builds the fixed attribute set of one record.
func orchestratorAttributes(record OrchestratorRecord) []*commonpb.KeyValue {
	attributes := []*commonpb.KeyValue{
		{Key: "lite_skill.orchestrate.action", Value: stringValue(orchestratorBounded(record.Action))},
		{Key: "lite_skill.orchestrate.status", Value: stringValue(orchestratorBounded(record.Status))},
	}
	add := func(key, value string) {
		if value == "" {
			return
		}
		attributes = append(attributes, &commonpb.KeyValue{Key: key, Value: stringValue(orchestratorBounded(value))})
	}
	add("lite_skill.orchestrate.outcome", record.Outcome)
	add("lite_skill.orchestrate.route_kind", record.RouteKind)
	add("lite_skill.orchestrate.requested_model", record.RequestedModel)
	add("lite_skill.orchestrate.requested_effort", record.RequestedEffort)
	add("lite_skill.orchestrate.requested_worker", record.RequestedWorker)
	add("lite_skill.orchestrate.requested_adapter", record.RequestedAdapter)
	add("lite_skill.orchestrate.recommended_lead_model", record.RecommendedLeadModel)
	add("lite_skill.orchestrate.recommended_lead_effort", record.RecommendedLeadEffort)
	add("lite_skill.orchestrate.actual_model", record.ActualModel)
	add("lite_skill.orchestrate.actual_effort", record.ActualEffort)
	add("lite_skill.orchestrate.project_scope", record.ProjectScope)
	add("lite_skill.orchestrate.task_scope", record.TaskScope)
	add("lite_skill.orchestrate.session_scope", record.SessionScope)
	add("lite_skill.orchestrate.policy_digest", record.PolicyDigest)
	add("lite_skill.orchestrate.hook_event", record.HookEvent)
	add("lite_skill.orchestrate.guard_decision", record.GuardDecision)
	add("lite_skill.orchestrate.reason_code", record.ReasonCode)
	add("lite_skill.orchestrate.learning_status", record.LearningStatus)
	if record.Failures > 0 {
		attributes = append(attributes, intAttr("lite_skill.orchestrate.failures", int64(record.Failures)))
	}
	if record.AmbiguousFailures > 0 {
		attributes = append(attributes, intAttr("lite_skill.orchestrate.ambiguous_failures", int64(record.AmbiguousFailures)))
	}
	if record.Rework > 0 {
		attributes = append(attributes, intAttr("lite_skill.orchestrate.rework", int64(record.Rework)))
	}
	if record.Verified {
		attributes = append(attributes, &commonpb.KeyValue{Key: "lite_skill.orchestrate.verified", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}})
	}
	if record.ScopeCount > 0 {
		attributes = append(attributes, intAttr("lite_skill.orchestrate.scope_count", int64(record.ScopeCount)))
	}
	if record.SessionReused != nil {
		attributes = append(attributes, &commonpb.KeyValue{Key: "lite_skill.orchestrate.session_reused", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: *record.SessionReused}}})
	}
	if record.InputTokens != nil {
		attributes = append(attributes, intAttr("lite_skill.orchestrate.input_tokens", *record.InputTokens))
	}
	if record.CachedInputTokens != nil {
		attributes = append(attributes, intAttr("lite_skill.orchestrate.cached_input_tokens", *record.CachedInputTokens))
	}
	if record.OutputTokens != nil {
		attributes = append(attributes, intAttr("lite_skill.orchestrate.output_tokens", *record.OutputTokens))
	}
	if record.BilledUSD != nil {
		attributes = append(attributes, &commonpb.KeyValue{Key: "lite_skill.orchestrate.billed_usd", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: *record.BilledUSD}}})
	}
	if record.EstimatedUSD != nil {
		attributes = append(attributes, &commonpb.KeyValue{Key: "lite_skill.orchestrate.estimated_usd", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: *record.EstimatedUSD}}})
	}
	attributes = append(attributes, intAttr("lite_skill.orchestrate.elapsed_ms", record.Elapsed.Milliseconds()))
	return attributes
}

// orchestratorBounded keeps a recorded value short and free of control
// characters.
func orchestratorBounded(value string) string {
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

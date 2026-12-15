package learning

import (
	"context"
	logs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type traceSink struct {
	traces.UnimplementedTraceServiceServer
}
type metricSink struct {
	metrics.UnimplementedMetricsServiceServer
}
type logSink struct {
	logs.UnimplementedLogsServiceServer
}

func (traceSink) Export(ctx context.Context, r *traces.ExportTraceServiceRequest) (*traces.ExportTraceServiceResponse, error) {
	if len(r.ResourceSpans[0].ScopeSpans[0].Spans[0].TraceId) != 16 {
		panic("invalid trace ID")
	}
	return &traces.ExportTraceServiceResponse{}, nil
}
func (metricSink) Export(ctx context.Context, r *metrics.ExportMetricsServiceRequest) (*metrics.ExportMetricsServiceResponse, error) {
	return &metrics.ExportMetricsServiceResponse{}, nil
}
func (logSink) Export(ctx context.Context, r *logs.ExportLogsServiceRequest) (*logs.ExportLogsServiceResponse, error) {
	return &logs.ExportLogsServiceResponse{}, nil
}

func TestCollectorLocalOptIn(t *testing.T) {
	root := t.TempDir()
	if e := appendOTLP(context.Background(), root, Metric{RunID: newID(), Outcome: "verified", Elapsed: time.Millisecond}, 3); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(root, "telemetry.jsonl")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://example.com")
	if sendSignals(file, "grpc") == nil {
		t.Fatal("plaintext remote endpoint")
	}
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	server := grpc.NewServer()
	traces.RegisterTraceServiceServer(server, traceSink{})
	metrics.RegisterMetricsServiceServer(server, metricSink{})
	logs.RegisterLogsServiceServer(server, logSink{})
	go server.Serve(listener)
	defer server.Stop()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://"+listener.Addr().String())
	if e := sendSignals(file, "grpc"); e != nil {
		t.Fatal(e)
	}
	calls := make(chan string, 3)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/x-protobuf" {
			t.Error("wrong request")
		}
		calls <- r.URL.Path
	}))
	defer h.Close()
	os.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", h.URL)
	if e := sendSignals(file, "http/protobuf"); e != nil {
		t.Fatal(e)
	}
	if len(calls) != 3 || <-calls != "/v1/traces" || <-calls != "/v1/metrics" || <-calls != "/v1/logs" {
		t.Fatal("signals")
	}
}

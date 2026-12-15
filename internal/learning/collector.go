package learning

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	logs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// Local files use OTLP hexadecimal IDs. Convert just those fields when reading
// into generated protobuf types. No inference or provider calls on this path.
var hexID = regexp.MustCompile(`"(?:traceId|spanId|parentSpanId)"\s*:\s*"[0-9a-f]+"`)

func parseSignal(row []byte) (string, proto.Message, proto.Message, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(row, &keys); err != nil || len(keys) != 1 {
		return "", nil, nil, errors.New("invalid local record")
	}
	var req, res proto.Message
	var signal string
	switch {
	case keys["resourceSpans"] != nil:
		signal = "traces"
		req = &traces.ExportTraceServiceRequest{}
		res = &traces.ExportTraceServiceResponse{}
	case keys["resourceMetrics"] != nil:
		signal = "metrics"
		req = &metrics.ExportMetricsServiceRequest{}
		res = &metrics.ExportMetricsServiceResponse{}
	case keys["resourceLogs"] != nil:
		signal = "logs"
		req = &logs.ExportLogsServiceRequest{}
		res = &logs.ExportLogsServiceResponse{}
	default:
		return "", nil, nil, errors.New("unknown OTLP signal")
	}
	data := hexID.ReplaceAllFunc(row, func(b []byte) []byte {
		parts := bytes.Split(b, []byte{'"'})
		id, _ := hex.DecodeString(string(parts[3]))
		parts[3] = []byte(base64.StdEncoding.EncodeToString(id))
		return bytes.Join(parts, []byte{'"'})
	})
	return signal, req, res, protojson.Unmarshal(data, req)
}

func sendSignals(file, protocol string) error {
	endpoint, e := url.Parse(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
	if e != nil || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return errors.New("set an explicit OTEL_EXPORTER_OTLP_ENDPOINT base URL")
	}
	local := net.ParseIP(endpoint.Hostname()).IsLoopback()
	if endpoint.Scheme != "https" && !(local && endpoint.Scheme == "http") {
		return errors.New("HTTPS required except for loopback IPs")
	}
	if protocol != "grpc" && protocol != "http/protobuf" {
		return errors.New("expected grpc or http/protobuf")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	f, e := os.Open(file)
	if e != nil {
		return e
	}
	defer f.Close()
	var client *grpc.ClientConn
	if protocol == "grpc" {
		if strings.Trim(endpoint.Path, "/") != "" {
			return errors.New("gRPC endpoint must not include path")
		}
		creds := credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
		if endpoint.Scheme == "http" {
			creds = insecure.NewCredentials()
		}
		client, e = grpc.NewClient("passthrough:///"+endpoint.Host, grpc.WithTransportCredentials(creds), grpc.WithDisableRetry())
		if e != nil {
			return e
		}
		defer client.Close()
	}
	httpClient := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	scanner := bufio.NewScanner(f)
	sent := 0
	for scanner.Scan() {
		signal, req, res, err := parseSignal(scanner.Bytes())
		if err != nil {
			return err
		}
		if client != nil {
			method := map[string]string{"traces": "/" + traces.TraceService_ServiceDesc.ServiceName + "/Export", "metrics": "/" + metrics.MetricsService_ServiceDesc.ServiceName + "/Export", "logs": "/" + logs.LogsService_ServiceDesc.ServiceName + "/Export"}[signal]
			err = client.Invoke(ctx, method, req, res)
		} else {
			blob, err0 := proto.Marshal(req)
			if err0 != nil {
				return err0
			}
			request, err0 := http.NewRequestWithContext(ctx, "POST", endpoint.JoinPath("v1", signal).String(), bytes.NewReader(blob))
			if err0 != nil {
				return err0
			}
			request.Header.Set("Content-Type", "application/x-protobuf")
			reply, err0 := httpClient.Do(request)
			if err0 != nil {
				return err0
			}
			body, readErr := io.ReadAll(io.LimitReader(reply.Body, 65536))
			reply.Body.Close()
			if reply.StatusCode != 200 || readErr != nil {
				return fmt.Errorf("collector did not accept %s after %d sends (HTTP %d)", signal, sent, reply.StatusCode)
			}
			err = proto.Unmarshal(body, res)
		}
		if err != nil {
			return err
		}
		if proto.Size(res) > 0 {
			return fmt.Errorf("collector returned partial status on %s after %d sends", signal, sent)
		}
		sent++
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	fmt.Printf("sent_records=%d\n", sent)
	return nil
}

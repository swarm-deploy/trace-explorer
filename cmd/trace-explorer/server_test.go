package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/swarm-deploy/trace-explorer/internal/jaeger"
	"github.com/swarm-deploy/trace-explorer/internal/read"
	"github.com/swarm-deploy/trace-explorer/internal/sourcehttp"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const sampleID = "abcdef0123456789abcdef0123456789"
const rootChunk = `{"result":{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"frontend"}}]},"scopeSpans":[{"spans":[{"traceId":"` + sampleID + `","spanId":"aaaaaaaaaaaaaaaa","name":"GET /","kind":2,"startTimeUnixNano":"1000000000","endTimeUnixNano":"1010000000","status":{"code":1}}]}]}]}}`
const dbChunk = `{"result":{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"db"}}]},"scopeSpans":[{"spans":[{"traceId":"` + sampleID + `","spanId":"bbbbbbbbbbbbbbbb","parentSpanId":"aaaaaaaaaaaaaaaa","name":"update","kind":3,"startTimeUnixNano":"1000000001","endTimeUnixNano":"1000000002","attributes":[{"key":"error.type","value":{"stringValue":"23502"}},{"key":"db.statement","value":{"stringValue":"private"}}],"status":{"code":2,"message":"NOT NULL constraint"},"links":[{"traceId":"` + sampleID + `","spanId":"cccccccccccccccc"}]}]}]}]}}`
const failedChunk = `{"error":{"grpcCode":14,"message":"private"}}`

func localClient(t *testing.T, handler http.HandlerFunc) pb.TraceReadServiceClient {
	t.Helper()
	backend := httptest.NewServer(handler)
	t.Cleanup(backend.Close)
	source, err := sourcehttp.New(backend.URL + "/prefix")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(source.Close)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	pb.RegisterTraceReadServiceServer(server, read.New(jaeger.New(source)))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return clientFor(t, listener.Addr().String())
}

func TestReadStream(t *testing.T) {
	var calls atomic.Int32
	client := localClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/prefix/api/v3/traces/"+sampleID || r.URL.Query().Get("raw_traces") != "true" {
			t.Errorf("unexpected path %s", r.URL)
		}
		_, _ = fmt.Fprintln(w, rootChunk, dbChunk, failedChunk)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	raw, err := client.GetTrace(ctx, &pb.GetTraceRequest{TraceId: strings.ToUpper(sampleID)})
	if err != nil || raw.Completeness != pb.Completeness_PARTIAL || len(raw.Data.ResourceSpans) != 2 {
		t.Fatalf("expected partial stream: %v, %v", raw, err)
	}
	span := raw.Data.ResourceSpans[1].ScopeSpans[0].Spans[0]
	if span.StartTimeUnixNano != 1000000001 || fmt.Sprintf("%x/%x", span.ParentSpanId, span.Links[0].SpanId) != "aaaaaaaaaaaaaaaa/cccccccccccccccc" {
		t.Fatalf("wrong IDs or time: %v", span)
	}
	compact, err := client.GetCompressedTrace(ctx, &pb.GetCompressedTraceRequest{TraceId: sampleID, MaxBytes: 2048})
	if err != nil || compact.Completeness != pb.Completeness_PARTIAL || len(compact.Json) > 2048 || compact.Truncated || !strings.Contains(string(compact.Json), `"completeness":"partial"`) {
		t.Fatalf("compact: %v, %v", compact, err)
	}
	details, err := client.GetSpanDetails(ctx, &pb.GetSpanDetailsRequest{TraceId: sampleID, SpanIds: []string{"BBBBBBBBBBBBBBBB", "dddddddddddddddd"}})
	if err != nil || details.Completeness != pb.Completeness_PARTIAL || len(details.MissingSpanIds) != 1 || details.MissingSpanIds[0] != "dddddddddddddddd" || strings.Contains(string(details.Json), "GET /") {
		t.Fatalf("wrong details: %v, %v", details, err)
	}
	for _, result := range [][]byte{compact.Json, details.Json} {
		if !json.Valid(result) || !strings.Contains(string(result), "NOT NULL") || strings.Contains(string(result), "private") {
			t.Fatal("invalid diagnostic view")
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("expected one read per call, got %d", calls.Load())
	}
}

func window(service string) *pb.SearchTracesRequest {
	return &pb.SearchTracesRequest{ServiceName: service, From: timestamppb.New(time.Unix(1, 0)), To: timestamppb.New(time.Unix(2, 0)), Limit: 5}
}

func TestSameSpanSearch(t *testing.T) {
	var calls atomic.Int32
	client := localClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		if r.URL.Path != "/prefix/api/v3/traces" || q.Get("query.service_name") == "" || q.Get("query.start_time_min") != "1970-01-01T00:00:01Z" || q.Get("query.start_time_max") != "1970-01-01T00:00:02Z" || q.Get("query.search_depth") != "5" || !strings.Contains(q.Get("query.attributes"), `"error":"true"`) {
			t.Errorf("unexpected query %s", r.URL)
		}
		_, _ = fmt.Fprintln(w, rootChunk, dbChunk)
	})
	in := window("db")
	in.OperationName = "update"
	in.ErrorsOnly = true
	in.SpanAttributes = map[string]string{"error.type": "23502"}
	out, err := client.SearchTraces(t.Context(), in)
	if err != nil || len(out.Traces) != 1 || out.Traces[0].TraceId != sampleID || out.Traces[0].RootService != "frontend" || out.Traces[0].Duration.AsDuration() != 10*time.Millisecond {
		t.Fatalf("candidates: %v, %v", out, err)
	}
	in.SpanAttributes = nil
	in.ResourceAttributes = map[string]string{"error.type": "23502"}
	out, err = client.SearchTraces(t.Context(), in)
	if err != nil || len(out.Traces) != 0 {
		t.Fatal("matched span attribute as resource attribute")
	}
	in = window("frontend")
	in.ErrorsOnly = true
	out, err = client.SearchTraces(t.Context(), in)
	if err != nil || len(out.Traces) != 0 {
		t.Fatal("incorrectly propagated child error")
	}
	in.MinDuration = durationpb.New(time.Millisecond)
	_, err = client.SearchTraces(t.Context(), in)
	if status.Code(err) != codes.Unimplemented || calls.Load() != 3 {
		t.Fatalf("unsupported predicate must not query source: %v", err)
	}
}

func TestReadFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		http       int
		code       codes.Code
	}{
		{"absent", `{"error":{"httpCode":404,"message":"No traces found"}}`, 404, codes.NotFound},
		{"stream error", failedChunk, 200, codes.Unavailable},
		{"bad id", strings.Replace(rootChunk, sampleID, "11111111111111111111111111111111", 1), 200, codes.Unavailable},
		{"malformed", rootChunk + "private", 200, codes.Unavailable},
		{"rate limit", "private", 429, codes.ResourceExhausted},
		{"timeout", "private", 504, codes.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := localClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.http)
				_, _ = io.WriteString(w, tc.body)
			})
			_, err := client.GetTrace(t.Context(), &pb.GetTraceRequest{TraceId: sampleID})
			if status.Code(err) != tc.code || strings.Contains(err.Error(), "private") {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.code == codes.NotFound {
				out, err := client.SearchTraces(t.Context(), window("db"))
				if err != nil || len(out.Traces) != 0 {
					t.Fatalf("expected empty search: %v", err)
				}
			}
		})
	}
}

func TestConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace.yaml")
	base := "grpc:\n  address: '127.0.0.1:0'\ndatasource:\n  provider: jaeger\n  endpoint: http://jaeger:16686\n"
	for _, extra := range []string{"", "  typo: true\n", "---\nextra: true\n"} {
		if err := os.WriteFile(path, []byte(base+extra), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfig(path)
		if extra != "" {
			if err == nil {
				t.Fatalf("accepted %q", extra)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := serve(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		cfg.Datasource.Provider = "unknown"
		if err := serve(ctx, cfg); err == nil {
			t.Fatal("accepted unsupported provider")
		}
	}
}

func TestValidationBeforeSourceRead(t *testing.T) {
	client := localClient(t, func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected backend query") })
	ctx := t.Context()
	check := func(want codes.Code, err error) {
		t.Helper()
		if status.Code(err) != want {
			t.Errorf("want %s, got %v", want, err)
		}
	}
	for _, id := range []string{"", strings.Repeat("0", 32), strings.Repeat("x", 32), sampleID[:16]} {
		_, err := client.GetTrace(ctx, &pb.GetTraceRequest{TraceId: id})
		check(codes.InvalidArgument, err)
	}
	_, err := client.GetCompressedTrace(ctx, &pb.GetCompressedTraceRequest{TraceId: sampleID, Profile: 99})
	check(codes.InvalidArgument, err)
	_, err = client.GetCompressedTrace(ctx, &pb.GetCompressedTraceRequest{TraceId: sampleID, MaxBytes: 1<<20 + 1})
	check(codes.ResourceExhausted, err)
	_, err = client.GetSpanDetails(ctx, &pb.GetSpanDetailsRequest{TraceId: sampleID, SpanIds: make([]string, 17)})
	check(codes.ResourceExhausted, err)
	_, err = client.ListServices(ctx, &pb.ListServicesRequest{Limit: 101})
	check(codes.ResourceExhausted, err)
	_, err = client.ListOperations(ctx, &pb.ListOperationsRequest{})
	check(codes.InvalidArgument, err)
	_, err = client.SearchTraces(ctx, &pb.SearchTracesRequest{ServiceName: "checkout"})
	check(codes.InvalidArgument, err)
	q := window("checkout")
	q.To = timestamppb.New(q.From.AsTime().Add(25 * time.Hour))
	_, err = client.SearchTraces(ctx, q)
	check(codes.ResourceExhausted, err)
}

func TestUnsafeSearchRejectedBeforeRead(t *testing.T) {
	var calls atomic.Int32
	client := localClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, rootChunk)
	})
	ctx := t.Context()
	for _, tc := range []struct{ name, key, value string }{
		{"auth header", "http.request.header.authorization", "hidden"},
		{"api key", "x-api-key", "hidden"},
		{"cookie", "http.request.header.Cookie", "hidden"},
		{"token", "accessToken", "hidden"},
		{"dsn", "db.connection_string", "hidden"},
		{"sql", "db.statement", "hidden"},
		{"query", "query", "hidden"},
		{"raw backend", "traceql", "hidden"},
		{"address", "endpoint", "hidden"},
		{"custom address", "clientEndpoint", "hidden"},
		{"url as key", "https://hidden", "prod"},
		{"url as value", "custom", "https://hidden"},
		{"protocol relative URL", "custom", "//hidden"},
		{"credentials", "custom", "Bearer hidden"},
		{"basic auth", "custom", "Basic hidden"},
		{"raw selector", "custom", "{ resource.service.name = \"hidden\" }"},
		{"raw SQL", "custom", "SELECT hidden FROM table"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := window("frontend")
			for _, scope := range []*map[string]string{&q.ResourceAttributes, &q.SpanAttributes} {
				*scope = map[string]string{tc.key: tc.value}
				_, err := client.SearchTraces(ctx, q)
				if status.Code(err) != codes.InvalidArgument || strings.Contains(err.Error(), "hidden") {
					t.Fatalf("expected safe InvalidArgument: %v", err)
				}
				*scope = nil
			}
		})
	}
	q := window("https://hidden")
	_, err := client.ListOperations(ctx, &pb.ListOperationsRequest{ServiceName: q.ServiceName})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid service accepted: %v", err)
	}
	q = window("frontend")
	q.OperationName = "Bearer hidden"
	_, err = client.SearchTraces(ctx, q)
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid operation accepted: %v", err)
	}
	if calls.Load() != 0 {
		t.Errorf("%d unsafe requests reached the source", calls.Load())
	}
}

func TestSourceMissVersusFailure(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		http       int
		code       codes.Code
	}{
		{"missing query route", "unknown route", 404, codes.Unavailable},
		{"empty body", "", 200, codes.Unavailable},
		{"whitespace body", "  ", 200, codes.Unavailable},
		{"unsupported", `{"error":{"grpcCode":12,"message":"private"}}`, 200, codes.Unimplemented},
		{"cancelled", `{"error":{"grpcCode":1,"message":"private"}}`, 200, codes.Canceled},
		{"missing stream route", `{"error":{"httpCode":404,"message":"unknown route"}}`, 200, codes.Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := localClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.http)
				_, _ = io.WriteString(w, tc.body)
			})
			_, err := client.GetTrace(t.Context(), &pb.GetTraceRequest{TraceId: sampleID})
			if status.Code(err) != tc.code || strings.Contains(err.Error(), "private") {
				t.Errorf("get returned %v, want %v", err, tc.code)
			}
			_, err = client.SearchTraces(t.Context(), window("db"))
			if status.Code(err) != tc.code || strings.Contains(err.Error(), "private") {
				t.Errorf("search returned %v, want %v", err, tc.code)
			}
		})
	}
}

func TestSearchDepthBeforeScopeCheck(t *testing.T) {
	client := localClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, dbChunk) })
	q := window("db")
	q.Limit = 1
	q.ResourceAttributes = map[string]string{"error.type": "23502"}
	result, err := client.SearchTraces(t.Context(), q)
	if err != nil || len(result.Traces) != 0 || result.Completeness != pb.Completeness_PARTIAL {
		t.Fatalf("scope check removed the only candidate at search_depth: %v, %v", result, err)
	}
}

func TestSearchKeepsDiagnosticLabels(t *testing.T) {
	q := window("orders-service")
	q.OperationName = "POST /orders/{id}"
	q.ResourceAttributes = map[string]string{"docker.swarm.service.name": "api_checkout", "security.level": "high", "author.name": "Ada"}
	q.SpanAttributes = map[string]string{"http.response.status_code": "500", "duration": "22", "url.path": "/orders", "custom-label": "example"}
	expected := maps.Clone(q.ResourceAttributes)
	maps.Copy(expected, q.SpanAttributes)
	client := localClient(t, func(w http.ResponseWriter, r *http.Request) {
		params := r.URL.Query()
		var attrs map[string]string
		if params.Get("query.service_name") != q.ServiceName || params.Get("query.operation_name") != q.OperationName || json.Unmarshal([]byte(params.Get("query.attributes")), &attrs) != nil || !maps.Equal(expected, attrs) {
			t.Error("lost an exact filter")
		}
		_, _ = io.WriteString(w, `{"result":{"resourceSpans":[]}}`)
	})
	if _, err := client.SearchTraces(t.Context(), q); err != nil {
		t.Fatal(err)
	}
}

func TestSpanLimitAcrossChunks(t *testing.T) {
	client := localClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, rootChunk+`{"result":{"resourceSpans":[{"scopeSpans":[{"spans":[`+strings.Repeat("{},", 9999)+`{}]}]}]}}`)
	})
	_, err := client.GetTrace(t.Context(), &pb.GetTraceRequest{TraceId: sampleID})
	if status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("expected response limit before ID decoding, got %v", err)
	}
}

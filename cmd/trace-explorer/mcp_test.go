package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/swarm-deploy/trace-explorer/internal/testtrace"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protojson"
)

func address(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}

func configFor(t *testing.T, endpoint, block string) config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "service.yaml")
	doc := fmt.Sprintf("grpc: {address: '%s'}\ndatasource: {provider: jaeger, endpoint: '%s'}\n%s", address(t), endpoint, block)
	if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func start(t *testing.T, cfg config) pb.TraceReadServiceClient {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, cfg) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(12 * time.Second):
			t.Error("service did not stop")
		}
	})
	c := clientFor(t, cfg.GRPC.Address)
	call, cancelCall := context.WithTimeout(ctx, 10*time.Second)
	defer cancelCall()
	if r, err := c.ListServices(call, &pb.ListServicesRequest{}, grpc.WaitForReady(true)); err != nil || len(r.Services) == 0 {
		t.Fatal("gRPC unavailable", err)
	}
	return c
}

func TestMCPConfig(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, `{"services":["checkout"]}`) }))
	defer source.Close()
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = occupied.Close() }()
	for _, block := range []string{"", "mcp: {enabled: false, address: '" + occupied.Addr().String() + "'}"} {
		cfg := configFor(t, source.URL, block)
		if cfg.MCP.Enabled {
			t.Fatal("enabled unexpectedly")
		}
		start(t, cfg)
	}
	cfg := configFor(t, source.URL, "mcp: {enabled: true}")
	if cfg.MCP.Address != "127.0.0.1:8080" {
		t.Fatal(cfg.MCP.Address)
	}
	cfg.MCP.Address = occupied.Addr().String()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err = serve(ctx, cfg); err == nil || !strings.Contains(err.Error(), "MCP") {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", cfg.GRPC.Address)
	if err != nil {
		t.Fatal("gRPC listener leaked", err)
	}
	_ = ln.Close()
}

func connect(t *testing.T, ctx context.Context, url string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "smoke", Version: "v1"}, nil)
	session, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	t.Log("MCP protocol", session.InitializeResult().ProtocolVersion)
	return session
}

type args = map[string]any

func invoke(t *testing.T, ctx context.Context, s *mcp.ClientSession, name string, in args) string {
	t.Helper()
	r, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: in})
	if err != nil {
		t.Fatal(err)
	}
	if r.IsError || len(r.Content) != 0 || r.StructuredContent == nil {
		t.Fatalf("%s: unexpected response %+v", name, r)
	}
	data, err := json.Marshal(r.StructuredContent)
	if err != nil {
		t.Fatal("malformed result")
	}
	return string(data)
}

func exercise(t *testing.T, ctx context.Context, s *mcp.ClientSession, now time.Time) {
	t.Helper()
	list, err := s.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 4 {
		t.Fatal(err, list)
	}
	for _, tool := range list.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || tool.InputSchema == nil || tool.Description == "" {
			t.Fatal(tool.Name)
		}
	}
	if !strings.Contains(invoke(t, ctx, s, "trace_service_list", args{}), "checkout") {
		t.Fatal("missing service")
	}
	if !strings.Contains(invoke(t, ctx, s, "trace_operation_list", args{"service_name": "checkout"}), "POST /orders") {
		t.Fatal("missing operation")
	}
	found := invoke(t, ctx, s, "trace_search", args{"service_name": "checkout", "from": now.Add(-time.Hour), "to": now, "errors_only": true})
	if !strings.Contains(found, testtrace.ID) || strings.Contains(found, testtrace.SuccessID) {
		t.Fatal(found)
	}
	compact := invoke(t, ctx, s, "trace_get", args{"trace_id": testtrace.ID})
	details := invoke(t, ctx, s, "trace_get", args{"trace_id": testtrace.ID, "span_ids": []string{testtrace.DBSpan}})
	for _, data := range []string{compact, details} {
		if !strings.Contains(data, testtrace.DBSpan) || !strings.Contains(data, "NOT NULL") || !strings.Contains(data, "postgresql") || !strings.Contains(data, "INSERT INTO") {
			t.Fatal(data)
		}
	}
	if !strings.Contains(compact, "500") {
		t.Fatal(compact)
	}
	t.Log("trace_get", compact)
}

func TestMCPLive(t *testing.T) {
	endpoint := os.Getenv("TRACE_LIVE_MCP")
	if endpoint == "" {
		t.Skip("set TRACE_LIVE_MCP after seeding the Jaeger fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	exercise(t, ctx, connect(t, ctx, endpoint), time.Now().UTC())
}

func TestMCPTransport(t *testing.T) {
	now := time.Unix(1710000000, 0).UTC()
	data := testtrace.New(now.Add(-time.Minute))
	network := data.ResourceSpans[1].ScopeSpans[0].Spans[0]
	network.Name = "swarm.GetNetwork"
	network.Attributes = testtrace.NetworkAttributes()
	payload, err := protojson.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	body := string(payload)
	for _, id := range []string{testtrace.ID, "1111111111111111", "2222222222222222", testtrace.DBSpan} {
		raw, _ := hex.DecodeString(id)
		body = strings.ReplaceAll(body, base64.StdEncoding.EncodeToString(raw), id)
	}
	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/services":
			_, _ = fmt.Fprint(w, `{"services":["checkout"]}`)
		case "/api/v3/operations":
			_, _ = fmt.Fprint(w, `{"operations":[{"name":"POST /orders"}]}`)
		case "/api/v3/traces/" + testtrace.SuccessID:
			started <- struct{}{}
			<-r.Context().Done()
			canceled <- struct{}{}
		case "/api/v3/traces", "/api/v3/traces/" + testtrace.ID:
			_, _ = fmt.Fprintf(w, `{"result":%s}{"error":{"grpcCode":13,"message":"TRACE_SECRET_812"}}`, body)
		default:
			http.Error(w, testtrace.Secret, http.StatusServiceUnavailable)
		}
	}))
	defer source.Close()
	cfg := configFor(t, source.URL, "mcp: {enabled: true, address: '"+address(t)+"'}")
	c := start(t, cfg)
	endpoint := "http://" + cfg.MCP.Address + "/mcp"
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	s := connect(t, ctx, endpoint)
	exercise(t, ctx, s, now)
	for _, in := range []args{
		{"trace_id": testtrace.ID},
		{"trace_id": testtrace.ID, "span_ids": []string{"2222222222222222"}},
	} {
		out := invoke(t, ctx, s, "trace_get", in)
		for _, want := range []string{"prod_frontend", "6ksmpy4s11oxq58agsipjda0l", "Москва / зона №2", "c4f873f23678e347d31a06f2ce90ab1c5cb652ce"} {
			if !strings.Contains(out, want) {
				t.Errorf("missing network or custom attribute %q", want)
			}
		}
	}
	r, err := c.GetCompressedTrace(ctx, &pb.GetCompressedTraceRequest{TraceId: testtrace.ID, MaxBytes: 900})
	if err != nil || !r.Truncated || r.Completeness != pb.Completeness_PARTIAL {
		t.Fatal(err, r)
	}
	small := invoke(t, ctx, s, "trace_get", args{"trace_id": testtrace.ID, "max_bytes": 900})
	var expected any
	if err = json.Unmarshal(r.Json, &expected); err != nil {
		t.Fatal(err)
	}
	canon, _ := json.Marshal(expected)
	if small != string(canon) || len(small) > 900 {
		t.Fatal(small, string(canon))
	}
	// Verify actual HTTP bytes as well as the SDK's decoded object.
	wire := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"trace_get","arguments":{"trace_id":"` + testtrace.ID + `","max_bytes":900}}}`
	for _, test := range []struct {
		body   string
		status int
	}{{wire, 200}, {strings.Repeat(" ", 65536) + wire, 413}} {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(test.body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Origin", "http://"+request.Host)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil || response.StatusCode != test.status {
			t.Fatalf("status %d: %s (%v)", response.StatusCode, body, err)
		}
		if test.status == 200 && (len(body) > len(small)+200 || strings.Count(string(body), testtrace.ID) != 1) {
			t.Fatalf("unexpected wire response: %s", body)
		}
	}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "https://untrusted.invalid")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatal(resp.Status)
	}
	if _, err = s.CallTool(ctx, &mcp.CallToolParams{Name: "trace_raw", Arguments: args{}}); err == nil {
		t.Fatal("unknown tool accepted")
	}
	invoke(t, ctx, s, "trace_get", args{"trace_id": testtrace.ID, "span_ids": nil, "profile": nil, "max_bytes": nil})
	invoke(t, ctx, s, "trace_search", args{"service_name": "checkout", "from": now.Add(-48 * time.Hour), "to": now, "limit": nil, "span_attributes": args{"http.response.status_code": 500, "retry": false, "db.statement": "SELECT 1"}})
	for _, in := range []args{
		{"trace_id": testtrace.ID, "span_ids": []string{}},
		{"trace_id": testtrace.ID, "profile": testtrace.Secret},
		{"trace_id": "invalid"}, {"trace_id": testtrace.ID, "profile": "full"}, {"trace_id": testtrace.ID, "max_bytes": 1 << 21},
		{"trace_id": testtrace.ID, "profile": "compact", "span_ids": []string{testtrace.DBSpan}},
		{"trace_id": testtrace.ID, "url": "http://untrusted.invalid"}, {"trace_id": strings.Repeat("a", 32)},
	} {
		result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "trace_get", Arguments: in})
		if err != nil || !result.IsError {
			t.Error("expected tool error for", in, err)
			continue
		}
		encoded, _ := json.Marshal(result)
		if strings.Contains(string(encoded), testtrace.Secret) {
			t.Fatal("leaked backend error")
		}
	}
	for _, input := range []args{
		{"from": testtrace.Secret},
		{"span_attributes": args{"retry": nil}},
		{"resource_attributes": args{"value": []int{1}}},
	} {
		input["service_name"] = "checkout"
		input["to"] = now
		if _, ok := input["from"]; !ok {
			input["from"] = now.Add(-time.Hour)
		}
		result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "trace_search", Arguments: input})
		encoded, _ := json.Marshal(result)
		if err != nil || !result.IsError || strings.Contains(string(encoded), testtrace.Secret) {
			t.Errorf("unsafe search validation: %s (%v)", encoded, err)
		}
	}
	call, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() {
		_, err := s.CallTool(call, &mcp.CallToolParams{Name: "trace_get", Arguments: args{"trace_id": testtrace.SuccessID}})
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := c.ListServices(ctx, &pb.ListServicesRequest{}); err != nil {
		t.Fatal(err)
	}
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("source did not observe cancellation")
	}
}

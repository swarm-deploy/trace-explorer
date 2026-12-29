package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/swarm-deploy/trace-explorer/internal/read"
	"github.com/swarm-deploy/trace-explorer/internal/testtrace"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type source struct {
	read.Source
	data   *otlp.TracesData
	err    error
	search *pb.SearchTracesRequest
}

func (s *source) Trace(context.Context, string) (*otlp.TracesData, bool, error) {
	return s.data, s.data != nil, s.err
}

func (s *source) Search(_ context.Context, in *pb.SearchTracesRequest) ([]*pb.TraceSummary, bool, error) {
	s.search = in
	return []*pb.TraceSummary{{TraceId: testtrace.ID, RootService: "checkout"}}, true, nil
}

func (s *source) handler() http.Handler {
	return routes(read.New(s), fstest.MapFS{"index.html": {Data: []byte("trace page")}})
}

func TestBrowserTrace(t *testing.T) {
	s := &source{data: testtrace.New(time.Unix(1_750_000_000, 123))}
	batch := s.data.ResourceSpans[1].ScopeSpans[0]
	batch.Scope = &common.InstrumentationScope{Name: "orders-lib"}
	db := batch.Spans[1]
	db.Attributes = append(db.Attributes,
		&common.KeyValue{Key: "orders.sequence", Value: &common.AnyValue{Value: &common.AnyValue_IntValue{IntValue: 9007199254740993}}},
		&common.KeyValue{Key: "orders.comment", Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: "retry requested"}}},
		&common.KeyValue{Key: "gen_ai.input.messages", Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: "user content"}}},
	)
	db.Links = []*otlp.Span_Link{{TraceId: db.TraceId, SpanId: db.ParentSpanId, Attributes: db.Attributes}}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/traces/"+testtrace.ID, nil))
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Header())
	}
	for _, secret := range []string{testtrace.Secret, "INSERT INTO", "authorization", "user content", "null value in column"} {
		if !strings.Contains(w.Body.String(), secret) {
			t.Fatalf("missing %q in browser response", secret)
		}
	}
	var view traceView
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Spans) != 3 || view.PartialDetails || view.Completeness != "PARTIAL" {
		t.Fatal("lost spans or partial result indication")
	}
	row := view.Spans[2]
	if row.ID != testtrace.DBSpan || row.Parent != view.Spans[1].ID || row.Start != db.StartTimeUnixNano ||
		view.Resources[row.Resource][0].Value != "orders" || view.Scopes[row.Scope].Name != "orders-lib" {
		t.Fatal("lost identity or timing", row)
	}
	if row.Diagnosis != db.Status.Message || row.Events[0].Attributes[0].Value != "NotNullViolation" ||
		row.Links[0].Trace != testtrace.ID || row.Links[0].Span != row.Parent {
		t.Fatal("lost diagnostics", row)
	}
	fields := map[string]attribute{}
	for _, a := range row.Attributes {
		fields[a.Key] = a
	}
	if !fields["error.type"].Filter || fields["orders.sequence"].Value != "9007199254740993" ||
		fields["orders.comment"].Value != "retry requested" || !fields["gen_ai.input.messages"].Filter || fields["orders.sequence"].Type != "int" {
		t.Fatal(fields)
	}
}

func TestInspectorKeepsLargeAttributeAndEventSets(t *testing.T) {
	data := testtrace.New(time.Unix(1_750_000_000, 0))
	sp := data.ResourceSpans[0].ScopeSpans[0].Spans[0]
	for i := range 130 {
		sp.Attributes = append(sp.Attributes, &common.KeyValue{Key: fmt.Sprintf("key%d", i), Value: sp.Attributes[0].Value})
		sp.Events = append(sp.Events, &otlp.Span_Event{Name: fmt.Sprintf("event%d", i)})
		sp.Links = append(sp.Links, &otlp.Span_Link{TraceId: sp.TraceId, SpanId: sp.SpanId})
	}
	view, err := project(t.Context(), &pb.GetTraceResponse{Data: data})
	if err != nil {
		t.Fatal(err)
	}
	row := view.Spans[0]
	if view.PartialDetails || len(row.Attributes) != len(sp.Attributes) ||
		len(row.Events) != len(sp.Events) || len(row.Links) != len(sp.Links) {
		t.Fatal("inspector dropped recorded details")
	}
}

func TestBrowserNetworkAttributes(t *testing.T) {
	s := &source{data: testtrace.New(time.Unix(1_750_000_000, 0))}
	batch := s.data.ResourceSpans[0]
	sp := batch.ScopeSpans[0].Spans[0]
	sp.Name = "swarm.GetNetwork"
	sp.Attributes = testtrace.NetworkAttributes()
	batch.Resource.Attributes = append(batch.Resource.Attributes, sp.Attributes[2])
	batch.ScopeSpans[0].Scope = &common.InstrumentationScope{Attributes: sp.Attributes[2:3]}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/traces/"+testtrace.ID, nil))
	var view traceView
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || !strings.Contains(w.Body.String(), testtrace.Secret) {
		t.Fatal("missing attributes", err)
	}
	result := view.Spans[0]
	attrs := map[string]attribute{}
	for _, a := range result.Attributes {
		attrs[a.Key] = a
	}
	if attrs["swarm-deploy.resource.network.name"].Value != "prod_frontend" ||
		attrs["swarm-deploy.resource.network.id"].Value != "6ksmpy4s11oxq58agsipjda0l" ||
		attrs["custom.revision"].Value != "c4f873f23678e347d31a06f2ce90ab1c5cb652ce" {
		t.Error("missing network identity or custom revision")
	}
	for _, list := range [][]attribute{result.Attributes, view.Resources[result.Resource], view.Scopes[result.Scope].Attributes} {
		found := false
		for _, a := range list {
			if a.Key == "custom:region" && a.Value == "Москва / зона №2" && a.Filter {
				found = true
			}
		}
		if !found {
			t.Error("lost exact search for custom keys")
		}
	}
}

func TestBrowserSearch(t *testing.T) {
	const query = `{"serviceName":"orders","from":"2026-01-01T10:00:00Z","to":"2026-01-01T11:00:00Z","spanAttributes":{"error.type":"23502"},"resourceAttributes":{"deployment.environment.name":"smoke"}}`
	s := &source{}
	h := s.handler()
	for _, tc := range []struct {
		body, mime, origin string
		want               int
	}{
		{query, "application/json", "https://other.invalid", 403},
		{query, "text/plain", "", 415},
		{strings.Repeat("x", 65537), "application/json", "", 413},
		{`{"traceql":"unsupported"}`, "application/json", "", 400},
		{strings.Replace(query, "error.type", "", 1), "application/json", "", 400},
		{query, "application/json", "", 200},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/search", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.mime)
		r.Header.Set("Origin", tc.origin)
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("got %d, want %d", w.Code, tc.want)
		}
		if w.Code != 200 {
			if s.search != nil {
				t.Fatal("invalid search reached source")
			}
			continue
		}
		if s.search.GetSpanAttributes()["error.type"] != "23502" || s.search.GetResourceAttributes()["deployment.environment.name"] != "smoke" ||
			!strings.Contains(w.Body.String(), testtrace.ID) || !strings.Contains(w.Body.String(), "PARTIAL") {
			t.Fatal("incorrect search", s.search, w.Body)
		}
	}
}

func TestBrowserRoutesAndFailures(t *testing.T) {
	s := &source{}
	h := s.handler()
	check := func(path string, code int) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != code || strings.Contains(w.Body.String(), testtrace.Secret) {
			t.Fatalf("%s returned %d, want %d, check for leaked error text", path, w.Code, code)
		}
	}
	check("/", 200)
	check("/mcp", 404)
	check("/api/traces/bad", 400)
	path := "/api/traces/" + testtrace.ID
	check(path, 404)
	s.err = status.Error(codes.Unavailable, testtrace.Secret)
	check(path, 502)
	s.err = nil
	s.data = testtrace.New(time.Now())
	batch := s.data.ResourceSpans[1].ScopeSpans[0]
	batch.Spans[0].SpanId = batch.Spans[1].SpanId
	check(path, 502)
}

func TestBrowserLargeSpan(t *testing.T) {
	s := &source{data: testtrace.New(time.Unix(1, 0))}
	db := s.data.ResourceSpans[1].ScopeSpans[0].Spans[1]
	db.Name = "GetSecretValue"
	for range 130 {
		db.Attributes = append(db.Attributes, db.Attributes[0])
		db.Events = append(db.Events, db.Events[0])
		db.Links = append(db.Links, &otlp.Span_Link{TraceId: db.TraceId, SpanId: db.ParentSpanId})
	}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/traces/"+testtrace.ID, nil))
	var view traceView
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	row := view.Spans[2]
	if row.Name != db.Name || len(row.Attributes) != len(db.Attributes) || len(row.Events) != len(db.Events) || len(row.Links) != 130 || view.PartialDetails {
		t.Fatal("incomplete browser view")
	}
}

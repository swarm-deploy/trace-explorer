package tempo_test

import (
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/swarm-deploy/trace-explorer/internal/sourcehttp"
	"github.com/swarm-deploy/trace-explorer/internal/tempo"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func source(t *testing.T, path string, params url.Values, body string) *tempo.Reader {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/select/tempo/"+path || !reflect.DeepEqual(r.URL.Query(), params) || r.Header.Get("Accept") != "application/json" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		_, _ = fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	c, err := sourcehttp.New(srv.URL + "/select/tempo/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return tempo.New(c)
}

const traceID = "0123456789abcdef0123456789abcdef"

func TestReadV2(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
		code codes.Code
	}{
		{"empty body", "", codes.Unavailable},
		{"error alongside empty trace", `{"trace":{},"error":"private text"}`, codes.Unavailable},
		{"invalid document", `{"error":"private text"}`, codes.Unavailable},
		{"Tempo miss", `{"trace":{}}`, codes.NotFound},
		{"VictoriaTraces miss", `{"trace":{"resourceSpans":[]}}`, codes.NotFound},
		{"partial without spans", `{"trace":{},"status":1}`, codes.Unavailable},
		{"partial", `{"trace":{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"ASNFZ4mrze8BI0VniavN7w==","spanId":"ERERERERERE=","kind":"SPAN_KIND_CLIENT","startTimeUnixNano":"1798475231747670236","status":{"code":"STATUS_CODE_ERROR"}}]}]}]},"status":"PARTIAL","message":"private text"}`, codes.OK},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := source(t, "api/v2/traces/"+traceID, url.Values{"span_pruning": {"false"}}, test.body)
			data, partial, err := r.Trace(t.Context(), traceID)
			if status.Code(err) != test.code {
				t.Fatalf("got %v, want %v", err, test.code)
			}
			if test.code != codes.OK {
				return
			}
			span := data.ResourceSpans[0].ScopeSpans[0].Spans[0]
			if !partial || hex.EncodeToString(span.TraceId) != traceID || span.Kind != otlp.Span_SPAN_KIND_CLIENT || span.Status.GetCode() != otlp.Status_STATUS_CODE_ERROR || span.StartTimeUnixNano != 1798475231747670236 {
				t.Fatalf("partial %v, span %v", partial, span)
			}
		})
	}
}

func request() *pb.SearchTracesRequest {
	return &pb.SearchTracesRequest{ServiceName: "db", From: timestamppb.New(time.Unix(100, 0)), To: timestamppb.New(time.Unix(110, 0)), Limit: 4}
}

func TestTraceQL(t *testing.T) {
	in := request()
	in.ErrorsOnly = true
	in.MinDuration = durationpb.New(time.Millisecond + 1)
	in.ResourceAttributes = map[string]string{"env.name": "prod"}
	in.SpanAttributes = map[string]string{"foo": `a\b`}
	in.OperationName = `buy" } || { true`
	r := source(t, "api/search", url.Values{
		"start": {"100"}, "end": {"110"}, "limit": {"4"},
		"q": {`{ resource.service.name = "db" && name = "buy\" } || { true" && status = error && traceDuration >= 1000001ns && resource.env.name = "prod" && span.foo = "a\\b" }`},
	}, `{"traces":[
 {"traceID":"123456789ABCDEF0123456789ABCDEF","rootServiceName":"store","rootTraceName":"buy","startTimeUnixNano":"1798475231747670235","durationMs":19},
 {"traceID":"11111111111111111111111111111111","rootServiceName":"<root span not yet received>","startTimeUnixNano":1798475231747670236}
 ],"metrics":{"totalJobs":2,"completedJobs":1}}`)
	rows, partial, err := r.Search(t.Context(), in)
	if err != nil || !partial || len(rows) != 2 {
		t.Fatalf("got %v partial=%v err=%v", rows, partial, err)
	}
	if rows[0].TraceId != traceID || rows[0].RootService != "store" || rows[0].RootOperation != "buy" || rows[0].StartTime.AsTime().UnixNano() != 1798475231747670235 || rows[0].Duration.AsDuration() != 19*time.Millisecond {
		t.Errorf("first row %v", rows[0])
	}
	if rows[1].StartTime.AsTime().UnixNano() != 1798475231747670236 || rows[1].Duration != nil || rows[1].RootService != "" {
		t.Errorf("second row %v", rows[1])
	}
}

func TestUnsupportedFiltersNeverRead(t *testing.T) {
	r := tempo.New(nil)
	in := request()
	in.From.Nanos = 1
	if _, _, err := r.Search(t.Context(), in); status.Code(err) != codes.Unimplemented {
		t.Errorf("time precision: %v", err)
	}
}

func TestTypedAndQuotedFilters(t *testing.T) {
	in := request()
	in.ResourceAttributes = map[string]string{"swarm-deploy.resource.service.name": "api"}
	in.SpanAttributes = map[string]string{"retry": "false", "http.response.status_code": "500", "ratio": "1.5", `x = "a" || status`: "error"}
	in.SpanAttributeTypes = map[string]string{"retry": "bool", "http.response.status_code": "int", "ratio": "double"}
	r := source(t, "api/search", url.Values{"start": {"100"}, "end": {"110"}, "limit": {"4"}, "q": {`{ resource.service.name = "db" && resource.swarm-deploy.resource.service.name = "api" && span.http.response.status_code = 500 && span.ratio = 1.5 && span.retry = false && span."x = \"a\" || status" = "error" }`}}, `{"traces":[]}`)
	if _, _, err := r.Search(t.Context(), in); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryLimit(t *testing.T) {
	r := source(t, "api/v2/search/tag/name/values", url.Values{"limit": {"1"}, "q": {`{ resource.service.name = "store" }`}}, `{"tagValues":[{"type":"string","value":"buy"},{"type":"string","value":"pay"}]}`)
	values, partial, err := r.Operations(t.Context(), "store", 1)
	if err != nil || !partial || !slices.Equal(values, []string{"buy"}) {
		t.Fatalf("got %v partial=%v err=%v", values, partial, err)
	}
}

func TestDiscoveryCompleteness(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		partial bool
		code    codes.Code
	}{
		{"incomplete jobs", `{"tagValues":[{"type":"string","value":"db"}],"metrics":{"totalJobs":3,"completedJobs":1}}`, true, codes.OK},
		{"complete jobs", `{"tagValues":[{"type":"string","value":"db"}],"metrics":{"totalJobs":2,"completedJobs":2}}`, false, codes.OK},
		{"missing tag", `{"tagValues":[null]}`, false, codes.Unavailable},
		{"error", `{"error":"private text","tagValues":[]}`, false, codes.Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := source(t, "api/v2/search/tag/resource.service.name/values", url.Values{"limit": {"4"}}, tc.body)
			names, partial, err := r.Services(t.Context(), 4)
			if status.Code(err) != tc.code || partial != tc.partial || tc.code == codes.OK && !slices.Equal(names, []string{"db"}) {
				t.Fatalf("got %v partial=%v err=%v", names, partial, err)
			}
		})
	}
}

func TestSearchPage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		count   int
		partial bool
		code    codes.Code
	}{
		{"no candidates", `{"traces":[]}`, 0, false, codes.OK},
		{"error", `{"traces":[],"error":"private text"}`, 0, false, codes.Unavailable},
		{"oversized source list", `{"traces":[{"traceID":"1"},` + strings.Repeat(`{"traceID":"2"},`, 10000) + `{"traceID":"3"}]}`, 1, true, codes.OK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := source(t, "api/search", url.Values{"start": {"100"}, "end": {"110"}, "limit": {"1"}, "q": {`{ resource.service.name = "db" }`}}, tc.body)
			in := request()
			in.Limit = 1
			rows, partial, err := r.Search(t.Context(), in)
			if status.Code(err) != tc.code || partial != tc.partial || len(rows) != tc.count {
				t.Fatalf("got %v partial=%v err=%v", rows, partial, err)
			}
		})
	}
}

func TestSpanCountLimit(t *testing.T) {
	body := `{"trace":{"resourceSpans":[{"scopeSpans":[{"spans":[` + strings.Repeat(`{},`, 10000) + `{}]}]}]}}`
	r := source(t, "api/v2/traces/"+traceID, url.Values{"span_pruning": {"false"}}, body)
	data, _, err := r.Trace(t.Context(), traceID)
	if data != nil || status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("expected span limit, got %v", err)
	}
}

package compress_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/swarm-deploy/trace-explorer/internal/testtrace"
	"github.com/swarm-deploy/trace-explorer/pkg/compress"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func sample(count int) *otlp.TracesData {
	data := testtrace.New(time.Unix(100, 0))
	batch := data.ResourceSpans[1].ScopeSpans[0]
	parent := batch.Spans[0]
	for i := 3; i < count; i++ {
		start := parent.StartTimeUnixNano + uint64(i)*1000
		if i > count/2 {
			start += 6_000_000
		}
		batch.Spans = append(batch.Spans, &otlp.Span{
			TraceId: parent.TraceId, SpanId: binary.BigEndian.AppendUint64(nil, uint64(i)), ParentSpanId: parent.SpanId,
			Name: "lookup", Kind: otlp.Span_SPAN_KIND_CLIENT, StartTimeUnixNano: start, EndTimeUnixNano: start + 5000})
	}
	return data
}

func project(t testing.TB, d *otlp.TracesData, o compress.Options) compress.Result {
	t.Helper()
	r, err := compress.Compress(d, o)
	if err != nil {
		t.Fatal(err)
	}
	s := r.Stats
	if !json.Valid(r.JSON) || s.SourceSpans != s.IndividualSpans+s.OmittedSpans+s.GroupedSourceSpans || len(r.SpanIDs) < s.IndividualSpans+s.GroupRows || len(r.SpanIDs) > s.SourceSpans {
		t.Fatalf("inconsistent result %+v", s)
	}
	return r
}

func TestProfiles(t *testing.T) {
	for _, profile := range []string{"summary", "compact", "errors"} {
		t.Run(profile, func(t *testing.T) {
			d := sample(100)
			original := proto.Clone(d)
			o := compress.Options{Profile: profile, Completeness: "partial"}
			result := project(t, d, o)
			if !proto.Equal(d, original) {
				t.Fatal("input modified")
			}
			for _, want := range []string{testtrace.DBSpan, "NOT NULL", "postgresql", "500", `"completeness":"partial"`, `"truncated":false`} {
				if !bytes.Contains(result.JSON, []byte(want)) {
					t.Fatalf("missing %s: %s", want, result.JSON)
				}
			}
			slices.Reverse(d.ResourceSpans[1].ScopeSpans[0].Spans)
			slices.Reverse(d.ResourceSpans)
			if !bytes.Equal(result.JSON, project(t, d, o).JSON) {
				t.Fatal("unstable order")
			}
			if profile == "errors" && result.Stats.IndividualSpans != 3 {
				t.Fatal(result.Stats)
			}
			if profile == "compact" {
				if result.Stats.GroupRows != 2 || result.Stats.GroupedSourceSpans != 97 || !strings.Contains(string(result.JSON), `"sum_ns":240000,"interval_ns":52000`) {
					t.Fatal(string(result.JSON))
				}
				var rows struct{ Rows [][]any }
				if err := json.Unmarshal(result.JSON, &rows); err != nil {
					t.Fatal(err)
				}
				for _, row := range rows.Rows {
					id := result.SpanIDs[uint32(row[0].(float64))]
					details, missing, err := compress.Details(d, []string{id, "ffffffffffffffff"})
					if err != nil || !slices.Equal(missing, []string{"ffffffffffffffff"}) || !bytes.Contains(details, []byte(id)) {
						t.Fatalf("unresolved reference %q %v %v", id, missing, err)
					}
				}
			}
		})
	}
}

func TestCustomAttributes(t *testing.T) {
	d := sample(30)
	spans := d.ResourceSpans[1].ScopeSpans[0].Spans
	// A successful, fast leaf has no other reason to carry an annotation.
	spans[2].Attributes = testtrace.NetworkAttributes()
	if !bytes.Contains(project(t, d, compress.Options{}).JSON, []byte(`"swarm-deploy.resource.network.name":"prod_frontend"`)) {
		t.Fatal("lost custom attributes on an ordinary leaf")
	}

	db := spans[1]
	db.Events[0].Attributes = append(db.Events[0].Attributes, testtrace.NetworkAttributes()...)
	db.Links = []*otlp.Span_Link{{TraceId: db.TraceId, SpanId: db.ParentSpanId, Attributes: testtrace.NetworkAttributes()}}
	details, _, err := compress.Details(d, []string{testtrace.DBSpan})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Spans []struct {
			Events, Links []struct{ Attributes map[string]string }
		}
	}
	if err := json.Unmarshal(details, &result); err != nil {
		t.Fatal(err)
	}
	span := result.Spans[0]
	if span.Events[0].Attributes["custom:region"] != "Москва / зона №2" ||
		span.Links[0].Attributes["swarm-deploy.resource.network.name"] != "prod_frontend" ||
		!bytes.Contains(details, []byte(testtrace.Secret)) {
		t.Fatal("lost custom attributes in event or link details")
	}
}

func TestDetailBudgetIncludesCustomValues(t *testing.T) {
	d := sample(3)
	db := d.ResourceSpans[1].ScopeSpans[0].Spans[1]
	db.Attributes = []*common.KeyValue{{Key: "custom.value", Value: &common.AnyValue{
		Value: &common.AnyValue_StringValue{StringValue: strings.Repeat("x", 1<<19)},
	}}}
	if _, _, err := compress.Details(d, []string{testtrace.DBSpan}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := compress.Details(d, []string{testtrace.DBSpan, testtrace.DBSpan}); !errors.Is(err, compress.ErrLimit) {
		t.Fatalf("expected the 1 MiB limit, got %v", err)
	}
}

func TestBudget(t *testing.T) {
	d := sample(100)
	full := project(t, d, compress.Options{})
	for _, limit := range []int{1, 100, 450, 900, len(full.JSON) - 1, len(full.JSON), 1 << 20, 1<<20 + 1} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			o := compress.Options{MaxBytes: limit}
			if limit < 400 || limit > 1<<20 {
				want := compress.ErrBudget
				if limit > 1<<20 {
					want = compress.ErrLimit
				}
				if _, err := compress.Compress(d, o); !errors.Is(err, want) {
					t.Fatal(err)
				}
				return
			}
			r := project(t, d, o)
			if len(r.JSON) > limit || r.Stats.Truncated != (limit < len(full.JSON)) {
				t.Fatal(limit, len(r.JSON), r.Stats)
			}
			if limit == 450 && r.Stats.HiddenErrors != 3 {
				t.Fatal(r.Stats)
			}
			if limit == 900 && !bytes.Contains(r.JSON, []byte("NOT NULL")) {
				t.Fatal(string(r.JSON))
			}
		})
	}
}

func TestExceptionsAndLinks(t *testing.T) {
	d := sample(100)
	spans := d.ResourceSpans[1].ScopeSpans[0].Spans
	db := spans[1]
	db.Status = nil
	spans[0].Status = nil
	d.ResourceSpans[0].ScopeSpans[0].Spans[0].Status = nil
	db.Name = "Bearer " + testtrace.Secret
	spans[4].Links = []*otlp.Span_Link{{TraceId: db.TraceId, SpanId: db.SpanId}}
	spans[8].EndTimeUnixNano += 200_000_000
	r := project(t, d, compress.Options{Profile: "errors"})
	if r.Stats.IndividualSpans != 3 || !bytes.Contains(r.JSON, []byte(`"errors":0`)) || !bytes.Contains(r.JSON, []byte("exception_observed")) {
		t.Fatal(string(r.JSON))
	}
	r = project(t, d, compress.Options{})
	for _, want := range []string{"links", "200005000", "0000000000000009", "Bearer " + testtrace.Secret} {
		if !bytes.Contains(r.JSON, []byte(want)) {
			t.Fatal(want, string(r.JSON))
		}
	}
}

func TestMalformedAndDeep(t *testing.T) {
	d := sample(10000)
	spans := d.ResourceSpans[1].ScopeSpans[0].Spans
	for i := 1; i < len(spans); i++ {
		spans[i].ParentSpanId = spans[i-1].SpanId
	}
	spans[0].ParentSpanId = spans[len(spans)-1].SpanId
	r := project(t, d, compress.Options{Profile: "errors"})
	if !bytes.Contains(r.JSON, []byte(`"cycles":1`)) || !r.Stats.Truncated {
		t.Fatal(r.Stats)
	}
	spans[0].ParentSpanId = []byte("abcdefgh")
	spans[2].ParentSpanId = nil
	r = project(t, d, compress.Options{})
	if !bytes.Contains(r.JSON, []byte(`"orphans":1`)) || !bytes.Contains(r.JSON, []byte(`"roots":2`)) {
		t.Fatal(r.Stats)
	}
	spans[1].SpanId = spans[0].SpanId
	if _, err := compress.Compress(d, compress.Options{}); !errors.Is(err, compress.ErrDuplicate) {
		t.Fatal(err)
	}
}

func TestSize(t *testing.T) {
	for _, n := range []int{3, 100, 1000, 10000} {
		d := sample(n)
		wire, err := protojson.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err = json.Compact(&buf, wire); err != nil {
			t.Fatal(err)
		}
		r := project(t, d, compress.Options{})
		if !bytes.Contains(r.JSON, []byte("NOT NULL")) || !bytes.Contains(r.JSON, []byte(testtrace.DBSpan)) {
			t.Fatal("lost cause")
		}
		t.Logf("%d spans: %d -> %d bytes", n, buf.Len(), len(r.JSON))
		if n == 3 {
			t.Log(string(r.JSON))
		}
	}
}

func BenchmarkCompress(b *testing.B) {
	for _, n := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			d := sample(n)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := compress.Compress(d, compress.Options{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestBudgetKeepsSmallerFailuresAndResolvesParents(t *testing.T) {
	d := sample(3)
	db := d.ResourceSpans[1].ScopeSpans[0].Spans[1]
	for range 7 {
		db.Events = append(db.Events, &otlp.Span_Event{Name: strings.Repeat("x-", 45)})
	}
	r := project(t, d, compress.Options{MaxBytes: 900})
	if !r.Stats.Truncated || r.Stats.HiddenErrors != 1 || !bytes.Contains(r.JSON, []byte("500")) || len(r.JSON) > 900 {
		t.Fatal(string(r.JSON))
	}

	r = project(t, sample(3), compress.Options{MaxBytes: 900})
	var view struct{ Rows [][]any }
	if err := json.Unmarshal(r.JSON, &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Rows) != 1 || r.SpanIDs[uint32(view.Rows[0][1].(float64))] != "2222222222222222" {
		t.Fatalf("unresolved parent in %s, table %v", r.JSON, r.SpanIDs)
	}
}

func TestOriginalNamesAndStatus(t *testing.T) {
	d := sample(3)
	db := d.ResourceSpans[1].ScopeSpans[0].Spans[1]
	db.Name = "SELECT 123456"
	db.Events = []*otlp.Span_Event{{Name: "Basic dXNlcjpwYXNz"}}
	db.Status.Message = "failed request 12350299"
	db.Attributes = nil
	detail, _, err := compress.Details(d, []string{testtrace.DBSpan})
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{detail, project(t, d, compress.Options{}).JSON} {
		for _, want := range []string{"SELECT 123456", "Basic dXNlcjpwYXNz", "failed request 12350299"} {
			if !bytes.Contains(data, []byte(want)) {
				t.Errorf("missing %q in %s", want, data)
			}
		}
	}
}

func TestStatusSignalsSurviveGrouping(t *testing.T) {
	d := sample(30)
	root := d.ResourceSpans[0].ScopeSpans[0].Spans[0]
	for _, sp := range d.ResourceSpans[1].ScopeSpans[0].Spans[2:] {
		sp.Attributes = root.Attributes[:1]
	}
	r := project(t, d, compress.Options{})
	if r.Stats.GroupRows != 0 || bytes.Count(r.JSON, []byte("http.response.status_code")) != 28 || !bytes.Contains(r.JSON, []byte(`"errors":3`)) {
		t.Fatal(string(r.JSON))
	}
}

func TestOrdinaryRowsAndFullDetails(t *testing.T) {
	d := sample(16)
	batch := d.ResourceSpans[1].ScopeSpans[0]
	batch.Scope = &common.InstrumentationScope{Name: "lib@v1", Version: "v1", Attributes: testtrace.NetworkAttributes()}
	for i, sp := range batch.Spans[2:] {
		sp.Name = fmt.Sprintf("GetSecretValue %d", i)
	}
	r := project(t, d, compress.Options{})
	var view struct{ Rows [][]json.RawMessage }
	if err := json.Unmarshal(r.JSON, &view); err != nil {
		t.Fatal(err)
	}
	for i, row := range view.Rows {
		if len(row) < 9 || !bytes.Contains(row[8], []byte(r.SpanIDs[uint32(i+1)])) {
			t.Fatalf("row cannot be opened by a JSON-only client: %s", row)
		}
	}
	db := batch.Spans[1]
	db.Status.Message = "no space left on device"
	for i := range 70 {
		db.Events = append(db.Events, &otlp.Span_Event{Name: fmt.Sprintf("event%d", i)})
		db.Links = append(db.Links, &otlp.Span_Link{TraceId: db.TraceId, SpanId: db.ParentSpanId, Attributes: testtrace.NetworkAttributes()[:1]})
	}
	raw, _, err := compress.Details(d, []string{testtrace.DBSpan})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"event69", "no space left on device", "db.statement", "lib@v1", "deployment.environment.name", "CLIENT", "null value in column"} {
		if !bytes.Contains(raw, []byte(value)) {
			t.Errorf("missing %s", value)
		}
	}
	if bytes.Count(raw, []byte("swarm-deploy.resource.network.id")) != 71 {
		t.Error("missing link or scope attributes")
	}
}

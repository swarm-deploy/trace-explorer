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
	if !json.Valid(r.JSON) || s.SourceSpans != s.IndividualSpans+s.OmittedSpans+s.GroupedSourceSpans || len(r.SpanIDs) != s.IndividualSpans+s.GroupRows {
		t.Fatalf("inconsistent result %+v", s)
	}
	if bytes.Contains(r.JSON, []byte(testtrace.Secret)) || bytes.Contains(r.JSON, []byte("INSERT INTO")) {
		t.Fatal("sensitive output")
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
					if err != nil || !slices.Equal(missing, []string{"ffffffffffffffff"}) || !bytes.Contains(details, []byte(id)) || bytes.Contains(details, []byte(testtrace.Secret)) {
						t.Fatalf("unresolved or unsafe reference %q %v %v", id, missing, err)
					}
				}
			}
		})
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
	for _, want := range []string{"links", "200005000", "0000000000000009", "[redacted]"} {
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

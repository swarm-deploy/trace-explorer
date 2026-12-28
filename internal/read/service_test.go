package read_test

import (
	"context"
	"testing"
	"time"

	"github.com/swarm-deploy/trace-explorer/internal/read"
	"github.com/swarm-deploy/trace-explorer/internal/testtrace"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type traceSource struct {
	read.Source
	data    *otlp.TracesData
	partial bool
}

func (s traceSource) Trace(context.Context, string) (*otlp.TracesData, bool, error) {
	return s.data, s.partial, nil
}

func TestRawTraceRejectsInvalidSourceIdentifiers(t *testing.T) {
	for name, change := range map[string]func(*otlp.Span){
		"zero span":    func(s *otlp.Span) { s.SpanId = make([]byte, 8) },
		"short span":   func(s *otlp.Span) { s.SpanId = []byte{1} },
		"zero parent":  func(s *otlp.Span) { s.ParentSpanId = make([]byte, 8) },
		"invalid link": func(s *otlp.Span) { s.Links = []*otlp.Span_Link{{TraceId: make([]byte, 16), SpanId: s.SpanId}} },
	} {
		t.Run(name, func(t *testing.T) {
			data := testtrace.New(time.Unix(1, 0))
			change(data.ResourceSpans[0].ScopeSpans[0].Spans[0])
			_, err := read.New(traceSource{data: data}).GetTrace(t.Context(), &pb.GetTraceRequest{TraceId: testtrace.ID})
			if status.Code(err) != codes.Unavailable {
				t.Fatalf("expected invalid source error, got %v", err)
			}
		})
	}
}

func TestPartialEmptyTraceNeverSignalsAbsence(t *testing.T) {
	_, err := read.New(traceSource{partial: true}).GetTrace(t.Context(), &pb.GetTraceRequest{TraceId: testtrace.ID})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("expected source failure, got %v", err)
	}
}

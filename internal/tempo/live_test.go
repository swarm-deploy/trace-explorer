package tempo_test

import (
	"context"
	"encoding/hex"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/swarm-deploy/trace-explorer/internal/sourcehttp"
	"github.com/swarm-deploy/trace-explorer/internal/tempo"
	"github.com/swarm-deploy/trace-explorer/internal/testtrace"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestLive is intentionally opt-in and must target fresh, disposable instances.
func TestLive(t *testing.T) {
	endpoint := os.Getenv("TEMPO_TEST_QUERY")
	ingest := os.Getenv("TEMPO_TEST_OTLP")
	if endpoint == "" || ingest == "" {
		t.Skip("set TEMPO_TEST_QUERY and TEMPO_TEST_OTLP for a disposable backend")
	}
	client, err := sourcehttp.New(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	reader := tempo.New(client)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	at := time.Now().UTC().Add(-time.Second)
	fixture := testtrace.New(at)
	// Deliberately make the root successful so a cross-span error match is detectable.
	fixture.ResourceSpans[0].ScopeSpans[0].Spans[0].Status.Code = otlp.Status_STATUS_CODE_OK
	db := fixture.ResourceSpans[1].ScopeSpans[0].Spans[1]
	db.Attributes = append(db.Attributes,
		&common.KeyValue{Key: "swarm-deploy.resource.service.name", Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: "cloud-secrets"}}},
		&common.KeyValue{Key: "retries", Value: &common.AnyValue{Value: &common.AnyValue_IntValue{IntValue: 2}}},
		&common.KeyValue{Key: "cached", Value: &common.AnyValue{Value: &common.AnyValue_BoolValue{BoolValue: true}}})
	if err := testtrace.Export(ctx, ingest, fixture); err != nil {
		t.Fatal(err)
	}
	search := &pb.SearchTracesRequest{
		From:        timestamppb.New(at.Truncate(time.Second).Add(-time.Minute)),
		To:          timestamppb.New(at.Truncate(time.Second).Add(time.Minute)),
		ServiceName: "orders", ErrorsOnly: true, OperationName: "INSERT orders",
		MinDuration:        durationpb.New(50 * time.Millisecond),
		ResourceAttributes: map[string]string{"deployment.environment.name": "smoke"},
		SpanAttributes:     map[string]string{"db.system.name": "postgresql"},
		Limit:              10,
	}
	// Query-by-ID, discovery and search become consistent at different times.
	for {
		rows, partial, err := reader.Search(ctx, search)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) > 0 {
			if len(rows) != 1 || partial || rows[0].TraceId != testtrace.ID || rows[0].RootService != "checkout" || !rows[0].StartTime.AsTime().Equal(at) || rows[0].Duration.AsDuration() != 100*time.Millisecond {
				t.Fatalf("unexpected summary %v, partial %v", rows, partial)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("trace never became searchable")
		case <-time.After(time.Second):
		}
	}
	data, partial, err := reader.Trace(ctx, testtrace.ID)
	if err != nil || partial {
		t.Fatalf("read trace: %v partial %v", err, partial)
	}
	var spans int
	var matched bool
	for _, rs := range data.ResourceSpans {
		for _, ss := range rs.ScopeSpans {
			spans += len(ss.Spans)
			for _, sp := range ss.Spans {
				if hex.EncodeToString(sp.SpanId) == testtrace.DBSpan {
					matched = hex.EncodeToString(sp.TraceId) == testtrace.ID && sp.Status.GetCode() == otlp.Status_STATUS_CODE_ERROR && sp.Kind == otlp.Span_SPAN_KIND_CLIENT && sp.StartTimeUnixNano == uint64(at.UnixNano()+10_000_000)
				}
			}
		}
	}
	if spans != 3 || !matched {
		t.Fatalf("expected 3 spans with an error on the database call, got %d, matched %v", spans, matched)
	}
	if _, _, err := reader.Trace(ctx, testtrace.SuccessID); status.Code(err) != codes.NotFound {
		t.Fatalf("missing trace: %v", err)
	}
	services, _, err := reader.Services(ctx, 10)
	if err != nil || !slices.Contains(services, "orders") || !slices.Contains(services, "checkout") {
		t.Fatalf("services %v: %v", services, err)
	}
	operations, _, err := reader.Operations(ctx, "orders", 10)
	if err != nil || !slices.Contains(operations, "INSERT orders") || slices.Contains(operations, "POST /orders") {
		t.Fatalf("operation scope %v: %v", operations, err)
	}

	// Change one predicate at a time and confirm that the candidate disappears.
	requireEmpty := func() {
		t.Helper()
		rows, _, err := reader.Search(ctx, search)
		if err != nil || len(rows) != 0 {
			t.Fatalf("unexpected match for %v: %v %v", search, rows, err)
		}
	}
	search.SpanAttributes = map[string]string{"swarm-deploy.resource.service.name": "cloud-secrets", "retries": "2", "cached": "true"}
	search.SpanAttributeTypes = map[string]string{"retries": "int", "cached": "bool"}
	if rows, _, err := reader.Search(ctx, search); err != nil || len(rows) != 1 {
		t.Fatalf("typed filters: %v %v", rows, err)
	}
	search.SpanAttributes["retries"] = "3"
	requireEmpty()
	search.SpanAttributes = nil
	search.SpanAttributeTypes = nil
	search.MinDuration = durationpb.New(101 * time.Millisecond)
	requireEmpty()
	search.MinDuration = nil
	search.SpanAttributes = map[string]string{"deployment.environment.name": "smoke"}
	requireEmpty()
	search.SpanAttributes = nil
	search.ResourceAttributes = nil
	search.OperationName = "POST /orders"
	requireEmpty()
	search.OperationName = ""
	search.ServiceName = "checkout"
	requireEmpty()
	search.ErrorsOnly = false
	if rows, _, err := reader.Search(ctx, search); err != nil || len(rows) != 1 {
		t.Fatalf("missing successful root %v: %v", rows, err)
	}
}

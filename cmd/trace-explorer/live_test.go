package main

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/swarm-deploy/trace-explorer/internal/read"
	"github.com/swarm-deploy/trace-explorer/internal/testtrace"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func clientFor(t *testing.T, addr string) pb.TraceReadServiceClient {
	t.Helper()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(read.MaxResponseBytes), grpc.MaxCallSendMsgSize(64<<10)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return pb.NewTraceReadServiceClient(conn)
}

func TestJaegerLive(t *testing.T) {
	addr, otlpEndpoint := os.Getenv("TRACE_LIVE_GRPC"), os.Getenv("TRACE_LIVE_OTLP")
	if addr == "" || otlpEndpoint == "" {
		t.Skip("requires explicit TRACE_LIVE_GRPC and TRACE_LIVE_OTLP")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	client := clientFor(t, addr)
	at := time.Now().UTC().Add(-time.Second)
	req := &pb.GetTraceRequest{TraceId: testtrace.ID}
	// Jaeger memory appends duplicate spans if the fixture is exported twice.
	if _, err := client.GetTrace(ctx, req, grpc.WaitForReady(true)); status.Code(err) == codes.NotFound {
		if err := testtrace.Send(ctx, otlpEndpoint, at); err != nil {
			t.Fatal(err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	for {
		result, err := client.GetTrace(ctx, req)
		if err == nil && len(result.Data.ResourceSpans) >= 2 {
			break
		}
		if err != nil && status.Code(err) != codes.NotFound {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("trace did not become visible")
		case <-time.After(200 * time.Millisecond):
		}
	}
	services, err := client.ListServices(ctx, &pb.ListServicesRequest{Limit: 100})
	if err != nil || !slices.Contains(services.GetServices(), "checkout") {
		t.Fatalf("services: %v, %v", services, err)
	}
	operations, err := client.ListOperations(ctx, &pb.ListOperationsRequest{ServiceName: "checkout"})
	if err != nil || !slices.Contains(operations.GetOperations(), "POST /orders") {
		t.Fatalf("operations: %v, %v", operations, err)
	}
	query := &pb.SearchTracesRequest{ServiceName: "checkout", OperationName: "POST /orders", From: timestamppb.New(at.Add(-time.Hour)), To: timestamppb.Now(), Limit: 10}
	candidates, err := client.SearchTraces(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, tr := range candidates.Traces {
		ids[tr.TraceId] = true
	}
	if !ids[testtrace.ID] || !ids[testtrace.SuccessID] {
		t.Fatalf("want successful and failed checkouts in the last hour: %v", candidates)
	}
	query.ErrorsOnly = true
	candidates, err = client.SearchTraces(ctx, query)
	if err != nil || len(candidates.GetTraces()) != 1 || candidates.Traces[0].TraceId != testtrace.ID {
		t.Fatalf("errors: %v, %v", candidates, err)
	}
	query.ServiceName = "orders"
	query.OperationName = "INSERT orders"
	query.ResourceAttributes = map[string]string{"deployment.environment.name": "smoke"}
	query.SpanAttributes = map[string]string{"error.type": "23502"}
	candidates, err = client.SearchTraces(ctx, query)
	if err != nil || len(candidates.GetTraces()) != 1 || candidates.Traces[0].RootService != "checkout" {
		t.Fatalf("scoped search: %v, %v", candidates, err)
	}
	compact, err := client.GetCompressedTrace(ctx, &pb.GetCompressedTraceRequest{TraceId: testtrace.ID})
	if err != nil {
		t.Fatal(err)
	}
	details, err := client.GetSpanDetails(ctx, &pb.GetSpanDetailsRequest{TraceId: testtrace.ID, SpanIds: []string{testtrace.DBSpan}})
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range [][]byte{compact.Json, details.Json} {
		if !json.Valid(result) || !strings.Contains(string(result), "NOT NULL") || !strings.Contains(string(result), testtrace.DBSpan) || strings.Contains(string(result), testtrace.Secret) || strings.Contains(string(result), "INSERT INTO") {
			t.Fatal("missing DB diagnosis or leaked private data")
		}
	}
	if !strings.Contains(string(compact.Json), "500") {
		t.Fatal("lost HTTP 500 evidence")
	}
	t.Logf("verified trace %s and DB span %s, compact %d bytes", testtrace.ID, testtrace.DBSpan, len(compact.Json))
}

package testtrace

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"time"

	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// Send exports both traces to an OTLP HTTP base URL using OTLP protobuf.
// TracesData and ExportTraceServiceRequest have identical wire fields.
func Send(ctx context.Context, endpoint string, at time.Time) error {
	data := New(at)
	base := uint64(at.UnixNano())
	data.ResourceSpans = append(data.ResourceSpans, batch("checkout", &otlp.Span{TraceId: raw(SuccessID), SpanId: raw("4444444444444444"), Name: "POST /orders", Kind: otlp.Span_SPAN_KIND_SERVER, StartTimeUnixNano: base + 200_000_000, EndTimeUnixNano: base + 220_000_000, Status: &otlp.Status{Code: otlp.Status_STATUS_CODE_OK}}))
	return Export(ctx, endpoint, data)
}

// Export writes synthetic OTLP data to an explicit test endpoint.
func Export(ctx context.Context, endpoint string, data *otlp.TracesData) error {
	body, err := proto.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal test traces: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/v1/traces", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build OTLP request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("export test traces: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("OTLP returned HTTP %d", resp.StatusCode)
	}
	return nil
}

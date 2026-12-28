package otlpjson

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestCheckSpans(t *testing.T) {
	const data = `{"resourceSpans":[{"scopeSpans":[{"spans":[{"name":"spans","attributes":[{"key":"spans","value":{"stringValue":"spans"}}]}]},{"sp\u0061ns":[{},{}]}]}]}`
	for _, tc := range []struct {
		name      string
		body      string
		remaining int
		want      codes.Code
	}{
		{"exact", data, 3, codes.OK},
		{"across scopes", data, 2, codes.ResourceExhausted},
		{"snake case", `{"resource_spans":[{"scope_spans":[{"spans":[{}]}]}]}`, 0, codes.ResourceExhausted},
		{"empty chunk", `{"resourceSpans":[]}`, 0, codes.OK},
		{"malformed", `{"resourceSpans":[`, 1, codes.Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckSpans(t.Context(), []byte(tc.body), tc.remaining); status.Code(err) != tc.want {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := CheckSpans(ctx, []byte(data), MaxSpans); status.Code(err) != codes.Canceled {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

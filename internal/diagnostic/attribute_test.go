package diagnostic_test

import (
	"testing"

	"github.com/swarm-deploy/trace-explorer/internal/diagnostic"
	common "go.opentelemetry.io/proto/otlp/common/v1"
)

func TestAttributeValue(t *testing.T) {
	text := func(s string) *common.AnyValue {
		return &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: s}}
	}
	number := &common.AnyValue{Value: &common.AnyValue_IntValue{IntValue: 42}}
	for _, tc := range []struct {
		key   string
		value *common.AnyValue
		want  string
	}{
		{"clientEndpoint", text("payments"), "payments"},
		{"db.query.summary", text("lookup by ID"), "lookup by ID"},
		{"gen_ai.usage.input_tokens", number, "42"},
		{"app.cached", &common.AnyValue{Value: &common.AnyValue_BoolValue{}}, "false"},
		{"app.ratio", &common.AnyValue{Value: &common.AnyValue_DoubleValue{DoubleValue: 0.25}}, "0.25"},
		{"http.request.header.x-team", text("opaque"), ""},
		{"custom.clientSecret", text("opaque"), ""},
		{"custom.accessToken", number, ""},
		{"db.query.text", text("opaque"), ""},
		{"gen_ai.tool.call.arguments", text("opaque"), ""},
		{"gen_ai.input.messages", text("opaque"), ""},
		{"app.note", text("Bearer opaque"), ""},
		{"app.bytes", &common.AnyValue{Value: &common.AnyValue_BytesValue{BytesValue: []byte("opaque")}}, ""},
	} {
		t.Run(tc.key, func(t *testing.T) {
			got, ok := diagnostic.AttributeValue(&common.KeyValue{Key: tc.key, Value: tc.value})
			if got != tc.want || ok != (tc.want != "") {
				t.Fatalf("got %q, visible=%t, want %q", got, ok, tc.want)
			}
		})
	}
}

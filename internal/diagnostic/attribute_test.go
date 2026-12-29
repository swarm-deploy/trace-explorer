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
	array := &common.AnyValue{Value: &common.AnyValue_ArrayValue{ArrayValue: &common.ArrayValue{
		Values: []*common.AnyValue{number, text("cloud-secrets")},
	}}}
	for _, tc := range []struct {
		key   string
		value *common.AnyValue
		want  string
	}{
		{"batch", array, `{"arrayValue":{"values":[{"intValue":"42"},{"stringValue":"cloud-secrets"}]}}`},
		{"clientEndpoint", text("payments"), "payments"},
		{"db.query.summary", text("lookup by ID"), "lookup by ID"},
		{"gen_ai.usage.input_tokens", number, "42"},
		{"app.cached", &common.AnyValue{Value: &common.AnyValue_BoolValue{}}, "false"},
		{"app.ratio", &common.AnyValue{Value: &common.AnyValue_DoubleValue{DoubleValue: 0.25}}, "0.25"},
		{"http.request.header.x-team", text("opaque"), "opaque"},
		{"custom.clientSecret", text("opaque"), "opaque"},
		{"custom.accessToken", number, "42"},
		{"db.query.text", text("opaque"), "opaque"},
		{"gen_ai.tool.call.arguments", text("opaque"), "opaque"},
		{"gen_ai.input.messages", text("opaque"), "opaque"},
		{"app.note", text("Bearer opaque"), "Bearer opaque"},
		{"app.bytes", &common.AnyValue{Value: &common.AnyValue_BytesValue{BytesValue: []byte("opaque")}}, "b3BhcXVl"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			got, _ := diagnostic.AttributeValue(&common.KeyValue{Key: tc.key, Value: tc.value})
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

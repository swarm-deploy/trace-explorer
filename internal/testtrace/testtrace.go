// Package testtrace provides synthetic OTLP input for explicit integration tests.
package testtrace

import (
	"encoding/hex"
	"time"

	common "go.opentelemetry.io/proto/otlp/common/v1"
	resource "go.opentelemetry.io/proto/otlp/resource/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
)

// ID identifies the failed checkout.
const ID = "11111111222222223333333344444444"

// SuccessID identifies a successful checkout in the same window.
const SuccessID = "55555555666666667777777788888888"

// DBSpan identifies the failed database operation.
const DBSpan = "3333333333333333"

// Secret is synthetic private data that must never appear in tool output.
const Secret = "TRACE_SECRET_812"

func raw(id string) []byte {
	b, err := hex.DecodeString(id)
	if err != nil {
		panic(err)
	}
	return b
}

func attr(k, v string) *common.KeyValue {
	return &common.KeyValue{Key: k, Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: v}}}
}

// NetworkAttributes mixes ordinary Swarm and application fields with private data.
func NetworkAttributes() []*common.KeyValue {
	return []*common.KeyValue{
		attr("swarm-deploy.resource.network.id", "6ksmpy4s11oxq58agsipjda0l"),
		attr("swarm-deploy.resource.network.name", "prod_frontend"),
		attr("custom:region", "Москва / зона №2"),
		attr("custom.revision", "c4f873f23678e347d31a06f2ce90ab1c5cb652ce"),
		attr("custom.clientSecret", Secret),
		attr("custom.note", "Bearer "+Secret),
		attr("gen_ai.tool.call.arguments", Secret),
	}
}

func batch(service string, spans ...*otlp.Span) *otlp.ResourceSpans {
	return &otlp.ResourceSpans{
		Resource:   &resource.Resource{Attributes: []*common.KeyValue{attr("service.name", service), attr("deployment.environment.name", "smoke")}},
		ScopeSpans: []*otlp.ScopeSpans{{Spans: spans}},
	}
}

// New constructs a three-span failing request starting at at.
func New(at time.Time) *otlp.TracesData {
	base := uint64(at.UnixNano())
	root := &otlp.Span{TraceId: raw(ID), SpanId: raw("1111111111111111"), Name: "POST /orders", Kind: otlp.Span_SPAN_KIND_SERVER, StartTimeUnixNano: base, EndTimeUnixNano: base + 100_000_000, Status: &otlp.Status{Code: otlp.Status_STATUS_CODE_ERROR}, Attributes: []*common.KeyValue{attr("http.response.status_code", "500"), attr("http.request.header.authorization", "Bearer "+Secret)}}
	child := &otlp.Span{TraceId: raw(ID), ParentSpanId: root.SpanId, SpanId: raw("2222222222222222"), Name: "CreateOrder", Kind: otlp.Span_SPAN_KIND_SERVER, StartTimeUnixNano: base + 5_000_000, EndTimeUnixNano: base + 90_000_000, Status: &otlp.Status{Code: otlp.Status_STATUS_CODE_ERROR}}
	db := &otlp.Span{TraceId: raw(ID), ParentSpanId: child.SpanId, SpanId: raw(DBSpan), Name: "INSERT orders", Kind: otlp.Span_SPAN_KIND_CLIENT, StartTimeUnixNano: base + 10_000_000, EndTimeUnixNano: base + 11_000_000, Status: &otlp.Status{Code: otlp.Status_STATUS_CODE_ERROR, Message: "NOT NULL constraint violation"}, Attributes: []*common.KeyValue{attr("db.system.name", "postgresql"), attr("error.type", "23502"), attr("db.statement", "INSERT INTO orders VALUES ('"+Secret+"')")}, Events: []*otlp.Span_Event{{Name: "exception", TimeUnixNano: base + 10_500_000, Attributes: []*common.KeyValue{attr("exception.type", "NotNullViolation"), attr("exception.message", "null value in column violates NOT NULL constraint")}}}}
	return &otlp.TracesData{ResourceSpans: []*otlp.ResourceSpans{batch("checkout", root), batch("orders", child, db)}}
}

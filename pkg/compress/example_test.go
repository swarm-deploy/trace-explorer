package compress_test

import (
	"fmt"

	"github.com/swarm-deploy/trace-explorer/pkg/compress"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
)

func ExampleCompress() {
	span := &otlp.Span{TraceId: []byte("0123456789abcdef"), SpanId: []byte("abcdefgh"), Name: "checkout", StartTimeUnixNano: 1, EndTimeUnixNano: 51}
	data := &otlp.TracesData{ResourceSpans: []*otlp.ResourceSpans{{ScopeSpans: []*otlp.ScopeSpans{{Spans: []*otlp.Span{span}}}}}}
	result, err := compress.Compress(data, compress.Options{MaxBytes: 4096})
	if err != nil {
		panic(err)
	}
	fmt.Println(result.Stats.IndividualSpans, result.SpanIDs[1])
	// Output: 1 6162636465666768
}

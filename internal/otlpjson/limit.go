// Package otlpjson checks response bounds before allocating protobuf objects.
package otlpjson

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// MaxSpans is the maximum total span count across a response's OTLP chunks.
const MaxSpans = 10000

// CheckSpans scans a single TracesData object within the remaining span budget.
// A byte limit alone still allows millions of empty span objects. The actual
// schema and IDs are validated separately during and after protobuf decoding.
func CheckSpans(ctx context.Context, data []byte, remaining int) error {
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	invalid := status.Error(codes.Unavailable, "invalid OTLP response")
	for {
		if err := ctx.Err(); err != nil {
			return status.FromContextError(err).Err()
		}
		tok, err := dec.ReadToken()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return invalid
		}
		// Only an object key can appear immediately before an array. This also
		// handles escaped keys and both resourceSpans and resource_spans.
		if tok.Kind() != '"' || tok.String() != "spans" || dec.PeekKind() != '[' {
			continue
		}
		if _, err := dec.ReadToken(); err != nil {
			return invalid
		}
		for dec.PeekKind() != ']' {
			if err := ctx.Err(); err != nil {
				return status.FromContextError(err).Err()
			}
			if remaining <= 0 {
				return status.Errorf(codes.ResourceExhausted, "response exceeds %d spans", MaxSpans)
			}
			remaining--
			if dec.SkipValue() != nil {
				return invalid
			}
		}
	}
}

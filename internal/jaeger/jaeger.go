// Package jaeger reads the stable Jaeger Query v3 HTTP API.
package jaeger

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"

	"github.com/swarm-deploy/trace-explorer/internal/otlpjson"
	"github.com/swarm-deploy/trace-explorer/internal/sourcehttp"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
)

// Reader shares a bounded HTTP client across calls.
type Reader struct{ client *sourcehttp.Client }

// New creates a reader. The caller owns client.
func New(client *sourcehttp.Client) *Reader { return &Reader{client: client} }

var invalid = status.Error(codes.Unavailable, "invalid Jaeger response")

// Services lists unique service names.
func (r *Reader) Services(ctx context.Context, limit int) ([]string, bool, error) {
	data, err := r.client.Get(ctx, "/api/v3/services", nil)
	if err != nil {
		return nil, false, queryError(err)
	}
	var response struct{ Services []string }
	if json.Unmarshal(data, &response) != nil || response.Services == nil {
		return nil, false, invalid
	}
	return names(response.Services, limit)
}

// Operations collapses multiple span kinds with the same operation name.
func (r *Reader) Operations(ctx context.Context, service string, limit int) ([]string, bool, error) {
	data, err := r.client.Get(ctx, "/api/v3/operations", url.Values{"service": {service}})
	if err != nil {
		return nil, false, queryError(err)
	}
	var response struct{ Operations []struct{ Name string } }
	if json.Unmarshal(data, &response) != nil || response.Operations == nil {
		return nil, false, invalid
	}
	out := make([]string, 0, len(response.Operations))
	for _, op := range response.Operations {
		out = append(out, op.Name)
	}
	return names(out, limit)
}

func names(out []string, limit int) ([]string, bool, error) {
	slices.Sort(out)
	out = slices.Compact(out)
	return out[:min(limit, len(out))], len(out) > limit, nil
}

func queryError(err error) error {
	if status.Code(err) == codes.NotFound {
		return status.Error(codes.Unavailable, "Jaeger API v3 not found")
	}
	return err
}

// Trace concatenates all result chunks without merging resource identities.
func (r *Reader) Trace(ctx context.Context, id string) (*otlp.TracesData, bool, error) {
	return r.traces(ctx, "/api/v3/traces/"+id, url.Values{"raw_traces": {"true"}})
}

func (r *Reader) traces(ctx context.Context, path string, params url.Values) (*otlp.TracesData, bool, error) {
	data, err := r.client.Get(ctx, path, params)
	if status.Code(err) == codes.NotFound {
		// A proxy or a bad base path can also return HTTP 404. Only accept
		// the no-data response observed on Jaeger 2.23 as evidence of a miss.
		var reply struct{ Error streamError }
		if json.Unmarshal(data, &reply) != nil || !reply.Error.miss() {
			return nil, false, queryError(err)
		}
	}
	if err != nil {
		return nil, false, err
	}
	return decode(ctx, data)
}

type streamError struct {
	Code    int    `json:"grpcCode"`
	HTTP    int    `json:"httpCode"`
	Message string `json:"message"`
}

func (e streamError) miss() bool {
	return e.Code == int(codes.NotFound) || (e.Code == 0 && e.HTTP == 404 && e.Message == "No traces found")
}

func (e streamError) safeError() error {
	switch {
	case e.miss():
		return status.Error(codes.NotFound, "no traces found")
	case e.Code == int(codes.Canceled):
		return status.Error(codes.Canceled, "Jaeger request canceled")
	case e.Code == int(codes.Unimplemented) || e.HTTP == 501:
		return status.Error(codes.Unimplemented, "query not supported by Jaeger")
	case e.Code == int(codes.DeadlineExceeded) || e.HTTP == 504 || e.HTTP == 408:
		return status.Error(codes.DeadlineExceeded, "Jaeger timeout")
	case e.Code == int(codes.ResourceExhausted) || e.HTTP == 429 || e.HTTP == 413:
		return status.Error(codes.ResourceExhausted, "Jaeger limit exceeded")
	default:
		return status.Error(codes.Unavailable, "Jaeger stream failed")
	}
}

func decode(ctx context.Context, data []byte) (*otlp.TracesData, bool, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, false, invalid
	}
	out := new(otlp.TracesData)
	dec := json.NewDecoder(bytes.NewReader(data))
	count := 0
	for {
		if ctx.Err() != nil {
			return nil, false, status.FromContextError(ctx.Err()).Err()
		}
		var chunk struct {
			Result json.RawMessage
			Error  *streamError
		}
		err := dec.Decode(&chunk)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, false, invalid
		}
		if e := chunk.Error; e != nil {
			if count > 0 {
				return out, true, nil
			}
			return nil, false, e.safeError()
		}
		if err := otlpjson.CheckSpans(ctx, chunk.Result, otlpjson.MaxSpans-count); err != nil {
			return nil, false, err
		}
		var part otlp.TracesData
		if protojson.Unmarshal(chunk.Result, &part) != nil {
			return nil, false, invalid
		}
		for _, rs := range part.ResourceSpans {
			for _, ss := range rs.ScopeSpans {
				count += len(ss.Spans)
				for _, sp := range ss.Spans {
					if !decodeIDs(&sp.TraceId, &sp.SpanId) {
						return nil, false, invalid
					}
					if len(sp.ParentSpanId) > 0 && !decodeID(&sp.ParentSpanId, 8) {
						return nil, false, invalid
					}
					for _, link := range sp.Links {
						if !decodeIDs(&link.TraceId, &link.SpanId) {
							return nil, false, invalid
						}
					}
				}
			}
		}
		out.ResourceSpans = append(out.ResourceSpans, part.ResourceSpans...)
	}
	if count == 0 {
		return nil, false, status.Error(codes.NotFound, "no traces found")
	}
	return out, false, nil
}

func decodeIDs(traceID, spanID *[]byte) bool {
	return decodeID(traceID, 16) && decodeID(spanID, 8)
}

// Jaeger writes OTLP JSON, whose IDs are hex, unlike protojson's base64.
// A 16/32-digit hex string is also valid unpadded base64. Reverse only
// protojson's decoding of these fields, never attribute bytes or free text.
func decodeID(field *[]byte, size int) bool {
	if base64.StdEncoding.EncodedLen(len(*field)) != 2*size {
		return false
	}
	id, err := hex.DecodeString(base64.StdEncoding.EncodeToString(*field))
	if err != nil || bytes.Equal(id, make([]byte, size)) {
		return false
	}
	*field = id
	return true
}

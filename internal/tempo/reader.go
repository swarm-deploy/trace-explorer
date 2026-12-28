// Package tempo reads the standard Grafana Tempo API and its VictoriaTraces subset.
package tempo

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/swarm-deploy/trace-explorer/internal/otlpjson"
	"github.com/swarm-deploy/trace-explorer/internal/sourcehttp"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
)

// Reader accesses one configured Tempo endpoint.
type Reader struct{ client *sourcehttp.Client }

// New borrows the server's bounded HTTP client.
func New(c *sourcehttp.Client) *Reader { return &Reader{client: c} }

// Trace asks for standard OTLP without server-side grouping, including on
// servers where experimental span pruning is enabled by default.
func (r *Reader) Trace(ctx context.Context, id string) (*otlp.TracesData, bool, error) {
	data, err := r.client.Get(ctx, "api/v2/traces/"+id, url.Values{"span_pruning": {"false"}})
	if err != nil {
		return nil, false, err
	}
	var response struct {
		Trace  json.RawMessage
		Status json.RawMessage
		Error  *json.RawMessage
	}
	if json.Unmarshal(data, &response) != nil || response.Error != nil || len(response.Trace) == 0 || string(response.Trace) == "null" {
		return nil, false, invalidResponse()
	}
	partial := false
	switch string(response.Status) {
	case "", "0", `"COMPLETE"`:
	// PartialStatus is a proto3 enum. The default may be absent.
	case "1", `"PARTIAL"`:
		partial = true
	default:
		return nil, false, invalidResponse()
	}
	if err := otlpjson.CheckSpans(ctx, response.Trace, otlpjson.MaxSpans); err != nil {
		return nil, false, err
	}
	var out otlp.TracesData
	// Both backends use proto JSON (base64 bytes, named enums, decimal strings).
	if protojson.Unmarshal(response.Trace, &out) != nil {
		return nil, false, invalidResponse()
	}
	for _, resource := range out.ResourceSpans {
		for _, scope := range resource.ScopeSpans {
			if len(scope.Spans) > 0 {
				return &out, partial, nil
			}
		}
	}
	if partial {
		return nil, false, invalidResponse()
	}
	// Tempo returns trace:{} and VictoriaTraces trace:{resourceSpans:[]} for misses.
	return nil, false, status.Error(codes.NotFound, "trace not found")
}

// Only the trace endpoint can legitimately report a missing trace. Other
// missing routes indicate an unavailable API, never a successful empty search.
func queryError(err error) error {
	if status.Code(err) == codes.NotFound {
		return status.Error(codes.Unavailable, "Tempo query API not found")
	}
	return err
}

func invalidResponse() error {
	return status.Error(codes.Unavailable, "invalid response from Tempo")
}

// The search and tag-value endpoints both expose completedJobs and
// totalJobs. Keep explicit source failures distinct from empty pages.
type pageMetadata struct {
	Error   *json.RawMessage
	Metrics struct{ TotalJobs, CompletedJobs uint32 }
}

// decodePage limits allocation even if the source ignores the requested limit.
// The outer unmarshal has already validated the syntax of the entire array.
func decodePage[T any](ctx context.Context, meta pageMetadata, raw json.RawMessage, limit int) ([]T, bool, error) {
	if meta.Error != nil || len(raw) == 0 || raw[0] != '[' {
		return nil, false, invalidResponse()
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil, false, invalidResponse()
	}
	rows := make([]T, 0, limit)
	for len(rows) < limit && dec.More() {
		if err := ctx.Err(); err != nil {
			return nil, false, status.FromContextError(err).Err()
		}
		var row T
		if dec.Decode(&row) != nil {
			return nil, false, invalidResponse()
		}
		rows = append(rows, row)
	}
	return rows, meta.Metrics.CompletedJobs < meta.Metrics.TotalJobs || len(rows) == limit, nil
}

type searchResult struct {
	TraceID           string
	RootServiceName   string
	RootTraceName     string
	StartTimeUnixNano json.Number
	DurationMs        *uint32
}

var hexID = regexp.MustCompile(`^[a-fA-F0-9]{1,32}$`)

func (s searchResult) summary() (*pb.TraceSummary, error) {
	// Tempo strips leading zeroes, including a single leading zero nibble.
	if !hexID.MatchString(s.TraceID) || strings.Trim(s.TraceID, "0") == "" {
		return nil, invalidResponse()
	}
	out := &pb.TraceSummary{
		TraceId:       strings.Repeat("0", 32-len(s.TraceID)) + strings.ToLower(s.TraceID),
		RootService:   s.RootServiceName,
		RootOperation: s.RootTraceName,
	}
	// Both backends use this placeholder for traces with no recorded root.
	if out.RootService == "<root span not yet received>" && out.RootOperation == "" {
		out.RootService = ""
	}
	if s.StartTimeUnixNano != "" {
		ns, err := strconv.ParseUint(s.StartTimeUnixNano.String(), 10, 64)
		if err != nil {
			return nil, invalidResponse()
		}
		if ns > 0 {
			out.StartTime = timestamppb.New(time.Unix(int64(ns/1e9), int64(ns%1e9)))
		}
	}
	if s.DurationMs != nil {
		out.Duration = durationpb.New(time.Duration(*s.DurationMs) * time.Millisecond)
	}
	return out, nil
}

// Search uses one TraceQL selector. No trace fetches or post-hoc matching of
// sampled span sets are needed, even for an error in a non-root service.
func (r *Reader) Search(ctx context.Context, in *pb.SearchTracesRequest) ([]*pb.TraceSummary, bool, error) {
	params, err := query(in)
	if err != nil {
		return nil, false, err
	}
	data, err := r.client.Get(ctx, "api/search", params)
	if err != nil {
		return nil, false, queryError(err)
	}
	var response struct {
		pageMetadata
		Traces json.RawMessage
	}
	if json.Unmarshal(data, &response) != nil {
		return nil, false, invalidResponse()
	}
	rows, partial, err := decodePage[searchResult](ctx, response.pageMetadata, response.Traces, int(in.Limit))
	if err != nil {
		return nil, false, err
	}
	out := make([]*pb.TraceSummary, 0, len(rows))
	for _, match := range rows {
		item, err := match.summary()
		if err != nil {
			return nil, false, err
		}
		out = append(out, item)
	}
	return out, partial, nil
}

// Services lists resource.service.name values from the backend's discovery window.
func (r *Reader) Services(ctx context.Context, limit int) ([]string, bool, error) {
	return r.values(ctx, "resource.service.name", "", limit)
}

// Tempo tag discovery tolerates malformed matchers by ignoring them. Accept only
// service names that can be used without escapes or query delimiters here.
var discoveryName = regexp.MustCompile(`^[a-zA-Z0-9._:/-]+$`)

// Operations returns names scoped to one OTel service.
func (r *Reader) Operations(ctx context.Context, service string, limit int) ([]string, bool, error) {
	if !discoveryName.MatchString(service) {
		return nil, false, status.Error(codes.Unimplemented, "unsupported service name for Tempo tag discovery")
	}
	return r.values(ctx, "name", "{ "+serviceTerm(service)+" }", limit)
}

func (r *Reader) values(ctx context.Context, tag, q string, limit int) ([]string, bool, error) {
	params := url.Values{"limit": {strconv.Itoa(limit)}}
	if q != "" {
		params.Set("q", q)
	}
	data, err := r.client.Get(ctx, "api/v2/search/tag/"+tag+"/values", params)
	if err != nil {
		return nil, false, queryError(err)
	}
	var response struct {
		pageMetadata
		TagValues json.RawMessage
	}
	if json.Unmarshal(data, &response) != nil {
		return nil, false, invalidResponse()
	}
	type tagValue struct{ Type, Value string }
	rows, partial, err := decodePage[tagValue](ctx, response.pageMetadata, response.TagValues, limit)
	if err != nil {
		return nil, false, err
	}
	out := make([]string, 0, len(rows))
	for _, item := range rows {
		if item.Type == "" {
			return nil, false, invalidResponse()
		}
		if item.Type == "string" && item.Value != "" {
			out = append(out, item.Value)
		} else {
			partial = true
		}
	}
	return out, partial, nil
}

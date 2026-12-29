package jaeger

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/url"
	"strconv"
	"time"

	"github.com/swarm-deploy/trace-explorer/internal/diagnostic"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Search issues one bounded FindTraces call. The summaries endpoint cannot
// verify that status and scoped attributes belong to the same matching span.
func (r *Reader) Search(ctx context.Context, in *pb.SearchTracesRequest) ([]*pb.TraceSummary, bool, error) {
	params, err := query(in)
	if err != nil {
		return nil, false, err
	}
	traces, partial, err := r.traces(ctx, "/api/v3/traces", params)
	if status.Code(err) == codes.NotFound {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return summarize(traces, in, partial)
}

func query(in *pb.SearchTracesRequest) (url.Values, error) {
	if in.MinDuration != nil {
		return nil, status.Error(codes.Unimplemented, "Jaeger duration_min applies to spans, not traces")
	}
	params := url.Values{
		"query.service_name":   {in.ServiceName},
		"query.start_time_min": {in.From.AsTime().Format(time.RFC3339Nano)},
		"query.start_time_max": {in.To.AsTime().Format(time.RFC3339Nano)},
		"query.search_depth":   {strconv.Itoa(int(in.Limit))},
		"query.raw_traces":     {"true"},
	}
	if in.OperationName != "" {
		params.Set("query.operation_name", in.OperationName)
	}
	attributes := map[string]string{}
	if in.ErrorsOnly {
		attributes["error"] = "true"
	}
	for _, attrs := range []map[string]string{in.ResourceAttributes, in.SpanAttributes} {
		for k, v := range attrs {
			if old, ok := attributes[k]; ok && old != v {
				return nil, status.Error(codes.Unimplemented, "Jaeger cannot query two values for one attribute")
			}
			attributes[k] = v
		}
	}
	if len(attributes) > 0 {
		data, err := json.Marshal(attributes)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid attributes")
		}
		params.Set("query.attributes", string(data))
	}
	return params, nil
}

type candidate struct {
	start, end                 uint64
	roots                      int
	rootService, rootOperation string
	matched                    bool
}

func summarize(data *otlp.TracesData, in *pb.SearchTracesRequest, partial bool) ([]*pb.TraceSummary, bool, error) {
	all := map[string]*candidate{}
	var order []string
	for _, rs := range data.ResourceSpans {
		resource := rs.GetResource().GetAttributes()
		service := ""
		for _, kv := range resource {
			if kv.GetKey() == "service.name" {
				service = kv.GetValue().GetStringValue()
				break
			}
		}
		eligible := service == in.ServiceName && matchAttributes(resource, in.ResourceAttributes, in.ResourceAttributeTypes)
		for _, ss := range rs.ScopeSpans {
			for _, sp := range ss.Spans {
				id := hex.EncodeToString(sp.TraceId)
				c := all[id]
				if c == nil {
					c = &candidate{start: sp.StartTimeUnixNano}
					all[id] = c
					order = append(order, id)
				}
				if sp.EndTimeUnixNano < sp.StartTimeUnixNano || sp.EndTimeUnixNano > math.MaxInt64 {
					return nil, false, invalid
				}
				c.start = min(c.start, sp.StartTimeUnixNano)
				c.end = max(c.end, sp.EndTimeUnixNano)
				if len(sp.ParentSpanId) == 0 {
					c.roots++
					c.rootService, c.rootOperation = service, sp.Name
				}
				if eligible && matches(in, sp) {
					c.matched = true
				}
			}
		}
	}
	// Jaeger limits before we can check scope and status. Reaching the
	// depth can hide further candidates even when all returned rows fail.
	partial = partial || len(all) >= int(in.Limit)
	out := make([]*pb.TraceSummary, 0, min(len(all), int(in.Limit)))
	for _, id := range order {
		c := all[id]
		if !c.matched {
			continue
		}
		if len(out) == int(in.Limit) {
			break
		}
		tr := &pb.TraceSummary{TraceId: id}
		if c.start != 0 {
			tr.StartTime = timestamppb.New(time.Unix(0, int64(c.start)))
			tr.Duration = durationpb.New(time.Duration(c.end - c.start))
		}
		if c.roots == 1 {
			tr.RootService, tr.RootOperation = c.rootService, c.rootOperation
		}
		out = append(out, tr)
	}
	return out, partial, nil
}

func matches(in *pb.SearchTracesRequest, sp *otlp.Span) bool {
	start := time.Unix(0, int64(sp.StartTimeUnixNano))
	return !start.Before(in.From.AsTime()) && start.Before(in.To.AsTime()) &&
		(in.OperationName == "" || sp.Name == in.OperationName) &&
		(!in.ErrorsOnly || sp.GetStatus().GetCode() == otlp.Status_STATUS_CODE_ERROR) &&
		matchAttributes(sp.Attributes, in.SpanAttributes, in.SpanAttributeTypes)
}

func matchAttributes(entries []*common.KeyValue, expected, types map[string]string) bool {
	if len(expected) == 0 {
		return true
	}
	matched := make(map[string]bool, len(expected))
	for _, a := range entries {
		key := a.GetKey()
		if want, ok := expected[key]; ok {
			value, kind := diagnostic.AttributeValue(a)
			if value == want && (types[key] == "" || types[key] == kind) {
				matched[key] = true
			}
		}
	}
	return len(matched) == len(expected)
}

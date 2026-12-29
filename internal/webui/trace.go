package webui

import (
	"context"
	"encoding/hex"
	"strings"

	"github.com/swarm-deploy/trace-explorer/internal/diagnostic"
	"github.com/swarm-deploy/trace-explorer/internal/read"
	"github.com/swarm-deploy/trace-explorer/pkg/compress"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Keep shared metadata once, even when a single resource has thousands of spans.
// Nanosecond timestamps and int64 attributes must survive a JS round trip.
type traceView struct {
	Completeness   string        `json:"completeness"`
	Resources      [][]attribute `json:"resources"`
	Scopes         []scope       `json:"scopes"`
	Spans          []span        `json:"spans"`
	PartialDetails bool          `json:"partialDetails,omitempty"`
}
type attribute struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Filter bool   `json:"filter,omitempty"`
}
type scope struct {
	Name       string      `json:"name"`
	Version    string      `json:"version"`
	Attributes []attribute `json:"attributes"`
}
type span struct {
	ID         string      `json:"id"`
	Parent     string      `json:"parent"`
	Name       string      `json:"name"`
	Kind       string      `json:"kind"`
	Status     string      `json:"status"`
	Diagnosis  string      `json:"diagnosis,omitempty"`
	Start      uint64      `json:"start,string"`
	End        uint64      `json:"end,string"`
	Resource   int         `json:"resource"`
	Scope      int         `json:"scope"`
	Attributes []attribute `json:"attributes"`
	Events     []event     `json:"events,omitempty"`
	Links      []link      `json:"links,omitempty"`
}
type event struct {
	Name       string      `json:"name"`
	Time       uint64      `json:"time,string"`
	Attributes []attribute `json:"attributes"`
}
type link struct {
	Trace      string      `json:"trace"`
	Span       string      `json:"span"`
	Attributes []attribute `json:"attributes"`
}

func project(ctx context.Context, in *pb.GetTraceResponse) (*traceView, error) {
	view := &traceView{Completeness: in.Completeness.String()}
	seen := map[string]bool{}
	for _, rs := range in.Data.GetResourceSpans() {
		resource := rs.GetResource()
		rid := len(view.Resources)
		view.Resources = append(view.Resources, view.attrs(resource.GetAttributes(), resource.GetDroppedAttributesCount()))
		for _, ss := range rs.GetScopeSpans() {
			lib := ss.GetScope()
			sid := len(view.Scopes)
			view.Scopes = append(view.Scopes, scope{
				Name: compress.SafeName(lib.GetName()), Version: compress.SafeName(lib.GetVersion()),
				Attributes: view.attrs(lib.GetAttributes(), lib.GetDroppedAttributesCount()),
			})
			for _, sp := range ss.GetSpans() {
				if ctx.Err() != nil {
					return nil, status.FromContextError(ctx.Err()).Err()
				}
				id := hex.EncodeToString(sp.SpanId)
				if seen[id] || sp.EndTimeUnixNano < sp.StartTimeUnixNano {
					return nil, status.Error(codes.Unavailable, "invalid source trace")
				}
				seen[id] = true
				row := span{ID: id, Parent: hex.EncodeToString(sp.ParentSpanId), Name: compress.SafeName(sp.Name),
					Kind:      strings.TrimPrefix(sp.Kind.String(), "SPAN_KIND_"),
					Status:    strings.TrimPrefix(sp.GetStatus().GetCode().String(), "STATUS_CODE_"),
					Diagnosis: diagnostic.Diagnosis(sp.GetStatus().GetMessage()),
					Start:     sp.StartTimeUnixNano, End: sp.EndTimeUnixNano, Resource: rid, Scope: sid,
					Attributes: view.attrs(sp.Attributes, sp.DroppedAttributesCount),
				}
				view.details(&row, sp)
				view.Spans = append(view.Spans, row)
			}
		}
	}
	return view, nil
}

func (v *traceView) details(row *span, sp *otlp.Span) {
	const maxItems = 64
	if len(sp.Events) > maxItems || len(sp.Links) > maxItems || sp.DroppedEventsCount != 0 || sp.DroppedLinksCount != 0 {
		v.PartialDetails = true
	}
	for _, ev := range sp.Events[:min(len(sp.Events), maxItems)] {
		row.Events = append(row.Events, event{Name: compress.SafeName(ev.GetName()), Time: ev.GetTimeUnixNano(),
			Attributes: v.attrs(ev.GetAttributes(), ev.GetDroppedAttributesCount())})
	}
	for _, ref := range sp.Links[:min(len(sp.Links), maxItems)] {
		row.Links = append(row.Links, link{Trace: hex.EncodeToString(ref.GetTraceId()), Span: hex.EncodeToString(ref.GetSpanId()),
			Attributes: v.attrs(ref.GetAttributes(), ref.GetDroppedAttributesCount())})
	}
}

func (v *traceView) attrs(in []*common.KeyValue, dropped uint32) []attribute {
	const maxAttrs = 128
	if len(in) > maxAttrs || dropped != 0 {
		v.PartialDetails = true
	}
	out := make([]attribute, 0, min(len(in), maxAttrs))
	for _, kv := range in[:min(len(in), maxAttrs)] {
		value, ok := diagnostic.AttributeValue(kv)
		if !ok {
			v.PartialDetails = true
			continue
		}
		// Exact string filters must use the recorded value, never a diagnosis.
		filter := kv.GetValue().GetStringValue() == value && read.CanFilterAttribute(kv.Key, value)
		out = append(out, attribute{Key: kv.Key, Value: value, Filter: filter})
	}
	return out
}

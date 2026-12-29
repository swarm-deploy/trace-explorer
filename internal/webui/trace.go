package webui

import (
	"context"
	"encoding/hex"
	"strconv"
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
		key := kv.GetKey()
		if !read.ValidAttributeKey(key) {
			v.PartialDetails = true
			continue
		}
		a := attribute{Key: key, Value: "[redacted]"}
		if strings.HasPrefix(key, "gen_ai.") && !displayLabel(key) && !strings.HasPrefix(key, "gen_ai.usage.") {
			out = append(out, a)
			continue
		}
		switch x := kv.GetValue().GetValue().(type) {
		case *common.AnyValue_BoolValue:
			a.Value = strconv.FormatBool(x.BoolValue)
		case *common.AnyValue_IntValue:
			a.Value = strconv.FormatInt(x.IntValue, 10)
		case *common.AnyValue_DoubleValue:
			a.Value = strconv.FormatFloat(x.DoubleValue, 'g', -1, 64)
		case *common.AnyValue_StringValue:
			if key == "exception.message" || key == "error.message" {
				if d := diagnostic.Diagnosis(x.StringValue); d != "" {
					a.Value = d
				}
			} else if displayLabel(key) {
				a.Value = compress.SafeName(x.StringValue)
				a.Filter = read.CanFilterAttribute(key, a.Value)
			}
		}
		out = append(out, a)
	}
	return out
}

// Only short diagnostic dimensions may carry text. Unrecognized string values,
// model inputs/outputs, arbitrary payloads, arrays and stack traces stay private.
func displayLabel(key string) bool {
	switch key {
	case "service.name", "service.version", "service.namespace", "service.instance.id",
		"deployment.environment.name", "deployment.environment", "host.name", "host.arch", "os.type",
		"container.name", "container.id", "container.image.name", "container.image.tag",
		"telemetry.sdk.name", "telemetry.sdk.version", "telemetry.sdk.language",
		"docker.swarm.stack.name", "docker.swarm.service.name", "docker.swarm.node.name", "docker.swarm.task.name",
		"docker.swarm.service.id", "docker.swarm.node.id", "docker.swarm.task.id",
		"k8s.cluster.name", "k8s.namespace.name", "k8s.node.name", "k8s.pod.name", "k8s.deployment.name",
		"http.route", "http.request.method", "http.method", "http.response.status_code", "http.status_code", "url.scheme",
		"server.address", "client.address", "network.peer.address", "network.local.address", "network.transport", "network.type",
		"network.protocol.name", "network.protocol.version", "net.peer.name", "net.transport",
		"db.system.name", "db.system", "db.namespace", "db.name", "db.operation.name", "db.operation", "db.collection.name", "db.response.status_code",
		"rpc.system.name", "rpc.system", "rpc.service", "rpc.method", "rpc.status_code", "rpc.grpc.status_code",
		"messaging.system.name", "messaging.system", "messaging.destination.name", "messaging.destination", "messaging.operation.name", "messaging.operation.type", "messaging.operation", "messaging.destination.partition.id",
		"gen_ai.system", "gen_ai.provider.name", "gen_ai.operation.name", "gen_ai.request.model", "gen_ai.response.model", "gen_ai.tool.name", "gen_ai.tool.type", "gen_ai.tool.call.id",
		"code.function.name", "code.function", "code.namespace", "code.file.path", "code.filepath",
		"error.type", "exception.type", "swarm-deploy.resource.stack.name", "swarm-deploy.resource.service.name":
		return true
	}
	return false
}

// Package compress builds bounded diagnostic views of one OTLP trace.
// All returned telemetry is untrusted data, including names and status messages.
package compress

import (
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/swarm-deploy/trace-explorer/internal/diagnostic"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
)

func attributes(attrs []*common.KeyValue) map[string]string {
	out := map[string]string{}
	for _, a := range attrs {
		out[a.GetKey()], _ = diagnostic.AttributeValue(a)
	}
	return out
}

type event struct {
	Name       string            `json:"name"`
	Time       uint64            `json:"time_unix_ns"`
	Attributes map[string]string `json:"attributes,omitempty"`
	Dropped    uint32            `json:"dropped_attributes_count,omitempty"`
}
type link struct {
	TraceState string            `json:"trace_state,omitempty"`
	Flags      uint32            `json:"flags,omitempty"`
	Trace      string            `json:"trace_id"`
	Span       string            `json:"span_id"`
	Attributes map[string]string `json:"attributes,omitempty"`
	Dropped    uint32            `json:"dropped_attributes_count,omitempty"`
}
type evidence struct {
	Attributes    map[string]string `json:"attributes,omitempty"`
	StatusMessage string            `json:"status_message,omitempty"`
	Exception     bool              `json:"exception_observed,omitempty"`
	Events        []event           `json:"events,omitempty"`
	Links         []link            `json:"links,omitempty"`
	MoreEvents    int               `json:"omitted_events,omitempty"`
	MoreLinks     int               `json:"omitted_links,omitempty"`
}

func exceptionEvent(ev *otlp.Span_Event) bool {
	if ev.GetName() == "exception" {
		return true
	}
	for _, a := range ev.GetAttributes() {
		if strings.HasPrefix(a.GetKey(), "exception.") {
			return true
		}
	}
	return false
}

func inspect(s *otlp.Span, compact bool) evidence {
	e := evidence{Attributes: attributes(s.Attributes), StatusMessage: s.GetStatus().GetMessage()}
	for _, a := range s.Attributes {
		if strings.HasPrefix(a.GetKey(), "exception.") {
			e.Exception = true
		}
	}
	// Full details preserve source order. Compact views prioritize exceptions.
	const preview = 8
	events := s.Events
	if compact && len(events) > preview {
		events = make([]*otlp.Span_Event, 0, preview)
		for _, exceptions := range []bool{true, false} {
			for _, ev := range s.Events {
				if len(events) == preview {
					break
				}
				if exceptionEvent(ev) == exceptions {
					events = append(events, ev)
				}
			}
		}
		e.MoreEvents = len(s.Events) - len(events)
	}
	for _, ev := range events {
		e.Exception = e.Exception || exceptionEvent(ev)
		e.Events = append(e.Events, event{ev.GetName(), ev.GetTimeUnixNano(), attributes(ev.GetAttributes()), ev.GetDroppedAttributesCount()})
	}
	for _, l := range s.Links {
		if (compact && len(e.Links) >= preview) || !valid(l.GetSpanId(), 8) || !valid(l.GetTraceId(), 16) {
			e.MoreLinks++
			continue
		}
		e.Links = append(e.Links, link{Trace: hex.EncodeToString(l.TraceId), Span: hex.EncodeToString(l.SpanId), Attributes: attributes(l.Attributes), TraceState: l.TraceState, Flags: l.Flags, Dropped: l.DroppedAttributesCount})
	}
	return e
}

type metadata struct {
	Name       string            `json:"name,omitempty"`
	Version    string            `json:"version,omitempty"`
	Schema     string            `json:"schema_url,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`
	Dropped    uint32            `json:"dropped_attributes_count,omitempty"`
}
type detail struct {
	Kind              string   `json:"kind"`
	Flags             uint32   `json:"flags,omitempty"`
	TraceState        string   `json:"trace_state,omitempty"`
	Resource          metadata `json:"resource"`
	Scope             metadata `json:"scope"`
	DroppedAttributes uint32   `json:"dropped_attributes_count,omitempty"`
	DroppedEvents     uint32   `json:"dropped_events_count,omitempty"`
	DroppedLinks      uint32   `json:"dropped_links_count,omitempty"`
	ID                string   `json:"span_id"`
	Parent            string   `json:"parent_span_id,omitempty"`
	Service           string   `json:"service,omitempty"`
	Name              string   `json:"operation"`
	Status            string   `json:"status"`
	Start             uint64   `json:"start_unix_ns"`
	Duration          uint64   `json:"duration_ns"`
	evidence
}

// Details returns an object containing only requested spans and a separate list
// of missing IDs. IDs must be original nonzero hexadecimal span IDs.
func Details(data *otlp.TracesData, spanIDs []string) ([]byte, []string, error) {
	if len(spanIDs) > 16 {
		return nil, nil, ErrLimit
	}
	if len(spanIDs) == 0 {
		return nil, nil, ErrInvalid
	}
	t, err := index(data)
	if err != nil {
		return nil, nil, err
	}
	const maxBytes = 1 << 20
	remaining := maxBytes
	spans := []json.RawMessage{}
	missing := []string{}
	for _, id := range spanIDs {
		b, err := hex.DecodeString(id)
		if err != nil || !valid(b, 8) {
			return nil, nil, ErrInvalid
		}
		id = strings.ToLower(id)
		n := t.ids[id]
		if n == nil {
			missing = append(missing, id)
			continue
		}
		// Check each entry before expanding repeated IDs with large attributes.
		resource, scope := n.resource.GetResource(), n.scope.GetScope()
		raw, err := json.Marshal(detail{
			ID: id, Parent: n.parent, Service: n.service, Name: n.s.Name, Status: n.status(), Start: n.s.StartTimeUnixNano, Duration: n.duration(),
			Kind: strings.TrimPrefix(n.s.Kind.String(), "SPAN_KIND_"), Flags: n.s.Flags, TraceState: n.s.TraceState,
			DroppedAttributes: n.s.DroppedAttributesCount, DroppedEvents: n.s.DroppedEventsCount, DroppedLinks: n.s.DroppedLinksCount,
			Resource: metadata{Schema: n.resource.SchemaUrl, Attributes: attributes(resource.GetAttributes()), Dropped: resource.GetDroppedAttributesCount()},
			Scope:    metadata{Schema: n.scope.SchemaUrl, Name: scope.GetName(), Version: scope.GetVersion(), Attributes: attributes(scope.GetAttributes()), Dropped: scope.GetDroppedAttributesCount()},
			evidence: inspect(n.s, false),
		})
		if err != nil {
			return nil, nil, err
		}
		remaining -= len(raw)
		if remaining < 0 {
			return nil, nil, ErrLimit
		}
		spans = append(spans, raw)
	}
	raw, err := json.Marshal(map[string]any{"trace_id": t.id, "spans": spans})
	if len(raw) > maxBytes {
		return nil, nil, ErrLimit
	}
	return raw, missing, err
}

// Package compress builds bounded diagnostic views of one OTLP trace.
// All returned telemetry is untrusted data, even after minimization.
package compress

import (
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	common "go.opentelemetry.io/proto/otlp/common/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
)

var (
	namePattern = regexp.MustCompile(`^[a-zA-Z0-9_./{}:* -]{1,96}$`)
	sensitive   = regexp.MustCompile(`(?i)secret|token|password|cookie|authorization|bearer|\b(basic|select|exec)\s+|://|api[-_ ]?key|[a-z0-9]{28}|\b(update|delete|insert|alter|drop|create)\s+.*\s+`)
)

// SafeName permits short identifiers and route templates, rejecting credentials,
// query strings, typical SQL and free-form punctuation.
func SafeName(s string) string {
	if s == "" {
		return ""
	}
	if !namePattern.MatchString(s) || sensitive.MatchString(s) {
		return "[redacted]"
	}
	return s
}

var (
	notNull = regexp.MustCompile(`\bnot[- ]null\b|\bsqlstate[ :=]*23502\b|^23502$`)
	unique  = regexp.MustCompile(`\bunique constraint\b|\bsqlstate[ :=]*23505\b|^23505$`)
)

// Never forward free-form status/exception messages, including database values.
func diagnosis(s string) string {
	if s == "" {
		return ""
	}
	s = strings.ToLower(s)
	switch {
	case notNull.MatchString(s):
		return "NOT NULL constraint"
	case unique.MatchString(s):
		return "unique constraint"
	case strings.Contains(s, "foreign key constraint"):
		return "foreign key constraint"
	case strings.Contains(s, "deadline exceeded"):
		return "deadline exceeded"
	case strings.Contains(s, "connection refused"):
		return "connection refused"
	}
	return ""
}

func attributes(attrs []*common.KeyValue) map[string]string {
	out := map[string]string{}
	for _, a := range attrs {
		k, v := a.GetKey(), a.GetValue()
		switch k {
		case "error.type", "db.system", "db.system.name", "exception.type", "rpc.system", "http.request.method":
			if s := SafeName(v.GetStringValue()); s != "" {
				out[k] = s
			}
		case "http.response.status_code", "http.status_code", "rpc.grpc.status_code", "db.response.status_code":
			s := v.GetStringValue()
			if _, ok := v.GetValue().(*common.AnyValue_IntValue); ok {
				s = strconv.FormatInt(v.GetIntValue(), 10)
			}
			if _, err := strconv.ParseUint(s, 10, 32); err == nil && len(s) <= 5 {
				out[k] = s
			}
		case "exception.message", "error.message":
			if d := diagnosis(v.GetStringValue()); d != "" {
				out[k] = d
			}
		}
	}
	return out
}

type event struct {
	Name       string            `json:"name"`
	Time       uint64            `json:"time_unix_ns"`
	Attributes map[string]string `json:"attributes,omitempty"`
}
type link struct {
	Trace string `json:"trace_id"`
	Span  string `json:"span_id"`
}
type evidence struct {
	Attributes map[string]string `json:"attributes,omitempty"`
	Diagnosis  string            `json:"diagnosis,omitempty"`
	Exception  bool              `json:"exception_observed,omitempty"`
	Events     []event           `json:"events,omitempty"`
	Links      []link            `json:"links,omitempty"`
	MoreEvents int               `json:"omitted_events,omitempty"`
	MoreLinks  int               `json:"omitted_links,omitempty"`
}

func inspect(s *otlp.Span) evidence {
	e := evidence{Attributes: attributes(s.Attributes), Diagnosis: diagnosis(s.GetStatus().GetMessage())}
	for _, a := range s.Attributes {
		if strings.HasPrefix(a.GetKey(), "exception.") {
			e.Exception = true
		}
	}
	// Put exception events before other events so the event cap preserves them.
	for _, exception := range []bool{true, false} {
		for _, ev := range s.Events {
			isException := ev.GetName() == "exception"
			for _, a := range ev.GetAttributes() {
				if strings.HasPrefix(a.GetKey(), "exception.") {
					isException = true
				}
			}
			if isException != exception {
				continue
			}
			e.Exception = e.Exception || isException
			if len(e.Events) < 8 {
				e.Events = append(e.Events, event{SafeName(ev.GetName()), ev.GetTimeUnixNano(), attributes(ev.GetAttributes())})
			} else {
				e.MoreEvents++
			}
		}
	}
	for _, l := range s.Links {
		if len(e.Links) >= 8 || !valid(l.GetSpanId(), 8) || !valid(l.GetTraceId(), 16) {
			e.MoreLinks++
			continue
		}
		e.Links = append(e.Links, link{hex.EncodeToString(l.TraceId), hex.EncodeToString(l.SpanId)})
	}
	return e
}

type detail struct {
	ID       string `json:"span_id"`
	Parent   string `json:"parent_span_id,omitempty"`
	Service  string `json:"service,omitempty"`
	Name     string `json:"operation"`
	Status   string `json:"status"`
	Start    uint64 `json:"start_unix_ns"`
	Duration uint64 `json:"duration_ns"`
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
	spans := []detail{}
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
		spans = append(spans, detail{id, n.parent, n.service, SafeName(n.s.Name), n.status(), n.s.StartTimeUnixNano, n.duration(), n.e})
	}
	raw, err := json.Marshal(map[string]any{"trace_id": t.id, "spans": spans})
	if len(raw) > 1<<20 {
		return nil, nil, ErrLimit
	}
	return raw, missing, err
}

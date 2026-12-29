package compress

import (
	"bytes"
	"cmp"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"

	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
)

var (
	// ErrInvalid indicates invalid identifiers, mixed traces, timestamps, profile or completeness.
	ErrInvalid = errors.New("invalid trace or options")
	// ErrLimit indicates a hard limit on spans, details or output bytes.
	ErrLimit = errors.New("trace limit exceeded")
	// ErrBudget means even the diagnostic envelope cannot fit.
	ErrBudget = errors.New("JSON budget too small")
)

type node struct {
	resource                      *otlp.ResourceSpans
	s                             *otlp.Span
	scope                         *otlp.ScopeSpans
	id, parent, service           string
	e                             evidence
	ref                           uint32
	children, slow, orphan, cycle bool
}

func (n *node) duration() uint64 { return n.s.EndTimeUnixNano - n.s.StartTimeUnixNano }
func (n *node) status() string {
	return strings.TrimPrefix(n.s.GetStatus().GetCode().String(), "STATUS_CODE_")
}
func (n *node) failed() bool { return n.s.GetStatus().GetCode() == otlp.Status_STATUS_CODE_ERROR }
func (n *node) important() bool {
	a := n.e.Attributes
	if n.failed() || n.e.Exception || n.e.StatusMessage != "" {
		return true
	}
	if len(a) == 0 {
		return false
	}
	if a["error.type"] != "" || a["error.message"] != "" {
		return true
	}
	// Protocol failures are evidence even when OTel status is unset.
	// Only explicit ERROR status increments the failure counters.
	for _, key := range []string{"http.response.status_code", "http.status_code"} {
		if code, _ := strconv.Atoi(a[key]); code >= 400 && code <= 599 {
			return true
		}
	}
	code, _ := strconv.Atoi(a["rpc.grpc.status_code"])
	return code != 0
}

type trace struct {
	id                               string
	ids                              map[string]*node
	nodes                            []*node
	start, end                       uint64
	roots, orphans, cycles, failures int
	services                         []string
}

func valid(id []byte, size int) bool {
	return len(id) == size && !bytes.Equal(id, make([]byte, size))
}

func index(data *otlp.TracesData) (*trace, error) {
	t := &trace{ids: map[string]*node{}}
	services := map[string]bool{}
	for _, rs := range data.GetResourceSpans() {
		service := ""
		for _, a := range rs.GetResource().GetAttributes() {
			if a.GetKey() == "service.name" {
				service = a.GetValue().GetStringValue()
				break
			}
		}
		for _, sc := range rs.GetScopeSpans() {
			for _, s := range sc.GetSpans() {
				if len(t.nodes) >= 10000 {
					return nil, ErrLimit
				}
				if !valid(s.GetSpanId(), 8) || !valid(s.TraceId, 16) || s.EndTimeUnixNano < s.StartTimeUnixNano || (len(s.ParentSpanId) > 0 && !valid(s.ParentSpanId, 8)) {
					return nil, ErrInvalid
				}
				id := hex.EncodeToString(s.TraceId)
				if t.id != "" && t.id != id {
					return nil, ErrInvalid
				}
				t.id = id
				n := &node{s: s, scope: sc, resource: rs, id: hex.EncodeToString(s.SpanId), parent: hex.EncodeToString(s.ParentSpanId), service: service, e: inspect(s, true)}
				if t.ids[n.id] != nil {
					return nil, ErrDuplicate
				}
				if service != "" && !services[service] {
					t.services = append(t.services, service)
					services[service] = true
				}
				if n.failed() {
					t.failures++
				}
				t.ids[n.id] = n
				t.nodes = append(t.nodes, n)
				t.end = max(t.end, s.EndTimeUnixNano)
			}
		}
	}
	if len(t.nodes) == 0 {
		return nil, ErrInvalid
	}
	slices.Sort(t.services)
	slices.SortFunc(t.nodes, func(a, b *node) int {
		return cmp.Or(cmp.Compare(a.s.StartTimeUnixNano, b.s.StartTimeUnixNano), cmp.Compare(a.id, b.id))
	})
	t.start = t.nodes[0].s.StartTimeUnixNano
	// Follow each edge once. A second visit on the current path closes a cycle.
	seen := map[*node]int{}
	for i, n := range t.nodes {
		n.ref = uint32(i + 1)
		if n.parent == "" {
			t.roots++
		} else if p := t.ids[n.parent]; p == nil {
			n.orphan = true
			t.orphans++
		} else {
			p.children = true
		}
		for p := n; p != nil; p = t.ids[p.parent] {
			if seen[p] != 0 {
				if seen[p] == i+1 {
					t.cycles++
					for !p.cycle {
						p.cycle = true
						p = t.ids[p.parent]
					}
				}
				break
			}
			seen[p] = i + 1
		}
	}
	return t, nil
}

// ErrDuplicate rejects ambiguous original IDs instead of choosing one span.
var ErrDuplicate = errors.New("duplicate span id")

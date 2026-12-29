package compress

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	otlp "go.opentelemetry.io/proto/otlp/trace/v1"

	"google.golang.org/protobuf/proto"
)

// Options controls the projection of one trace.
type Options struct {
	// Profile selects compact (default), summary or errors.
	Profile string
	// Completeness describes the source: unknown (default), partial or complete.
	Completeness string
	// MaxBytes caps UTF-8 output. Zero selects 32 KiB. Hard maximum is 1 MiB.
	MaxBytes int
}

// Stats accounts for source spans exactly once.
type Stats struct {
	// SourceSpans is the input size.
	SourceSpans int `json:"source_spans"`
	// IndividualSpans counts ungrouped rows.
	IndividualSpans int `json:"individual_spans"`
	// GroupedSourceSpans counts spans represented by aggregates.
	GroupedSourceSpans int `json:"grouped_source_spans"`
	// GroupRows counts aggregate rows, not their members.
	GroupRows int `json:"group_rows"`
	// OmittedSpans counts spans excluded by profile or budget.
	OmittedSpans int `json:"omitted_spans"`
	// HiddenErrors counts omitted spans with ERROR status.
	HiddenErrors int `json:"hidden_errors"`
	// Truncated indicates budget loss independently of profile and source.
	Truncated bool `json:"truncated"`
}

// Result keeps the local ID namespace tied to exactly this projection.
type Result struct {
	// JSON is a complete UTF-8 object.
	JSON []byte
	// SpanIDs maps row and parent references to original or representative IDs.
	SpanIDs map[uint32]string
	// Stats matches the counters embedded in JSON.
	Stats Stats
}

type view struct {
	Trace    string   `json:"trace_id"`
	Source   string   `json:"completeness"`
	Start    uint64   `json:"start_unix_ns"`
	Duration uint64   `json:"duration_ns"`
	Errors   int      `json:"errors"`
	Services []string `json:"services,omitempty"`
	Roots    int      `json:"roots"`
	Orphans  int      `json:"orphans,omitempty"`
	Cycles   int      `json:"cycles,omitempty"`
	Stats
	Columns string            `json:"columns"`
	Rows    []json.RawMessage `json:"rows"`
}

type aggregate struct {
	Count    int    `json:"count"`
	Min      uint64 `json:"min_ns"`
	Max      uint64 `json:"max_ns"`
	Sum      uint64 `json:"sum_ns"`
	Interval uint64 `json:"interval_ns"`
}

type annotation struct {
	ID     string     `json:"span_id,omitempty"`
	Slow   bool       `json:"slow,omitempty"`
	Cycle  bool       `json:"cycle,omitempty"`
	Orphan bool       `json:"orphan,omitempty"`
	Group  *aggregate `json:"group,omitempty"`
	evidence
}

type row struct {
	n     *node
	group *aggregate
	tier  int
	raw   json.RawMessage
}

func (n *node) groupable() bool {
	return n.parent != "" && !n.children && !n.slow && !n.orphan && !n.important() && len(n.s.Events) == 0 && len(n.s.Links) == 0 && n.s.DroppedAttributesCount == 0 && n.s.DroppedEventsCount == 0 && n.s.DroppedLinksCount == 0 && n.s.GetStatus().GetMessage() == ""
}

func (n *node) matches(b *node) bool {
	if !b.groupable() || n.scope != b.scope || n.parent != b.parent || n.s.Name != b.s.Name || n.s.Kind != b.s.Kind || n.status() != b.status() || len(n.s.Attributes) != len(b.s.Attributes) {
		return false
	}
	for i, a := range n.s.Attributes {
		if !proto.Equal(a, b.s.Attributes[i]) {
			return false
		}
	}
	return true
}

func group(nodes []*node) *aggregate {
	first := nodes[0]
	if !first.groupable() {
		return nil
	}
	g := &aggregate{Min: first.duration()}
	for _, n := range nodes {
		if !first.matches(n) || ^uint64(0)-g.Sum < n.duration() {
			break
		}
		g.Count++
		g.Min = min(g.Min, n.duration())
		g.Max = max(g.Max, n.duration())
		g.Sum += n.duration()
		g.Interval = max(g.Interval, n.s.EndTimeUnixNano-first.s.StartTimeUnixNano)
	}
	if g.Count < 5 {
		return nil
	}
	return g
}

// Prioritize explicit diagnostic facts, then their ancestors. No recursion,
// even for a trace with a cycle or ten thousand nested spans.
func (t *trace) plan(profile string) []row {
	paths := map[*node]bool{}
	for _, n := range t.nodes {
		if n.important() {
			for p := n; p != nil && !paths[p]; p = t.ids[p.parent] {
				paths[p] = true
			}
		}
	}
	if profile != "errors" {
		slow := slices.Clone(t.nodes)
		slices.SortStableFunc(slow, func(a, b *node) int { return cmp.Compare(b.duration(), a.duration()) })
		for i, n := range slow[:min(5, len(slow))] {
			if profile != "summary" && (i > 0 && n.duration() == slow[i-1].duration() || i+1 < len(slow) && n.duration() == slow[i+1].duration()) {
				continue
			}
			n.slow = true
		}
	}
	rows := make([]row, 0, len(t.nodes))
	for i := 0; i < len(t.nodes); i++ {
		n := t.nodes[i]
		r := row{n: n}
		switch {
		case n.failed() && (n.e.Diagnosis != "" || n.e.Exception):
			r.tier = 0
		case n.failed():
			r.tier = 1
		case n.important():
			r.tier = 2
		case paths[n] && profile != "summary":
			r.tier = 3
		case n.slow:
			r.tier = 4
		case profile != "compact":
			continue
		default:
			r.tier = 5
			if g := group(t.nodes[i:]); g != nil {
				r.group = g
				i += g.Count - 1
			}
		}
		rows = append(rows, r)
	}
	slices.SortStableFunc(rows, func(a, b row) int {
		if a.tier == 4 && b.tier == 4 {
			return cmp.Compare(b.n.duration(), a.n.duration())
		}
		return cmp.Compare(a.tier, b.tier)
	})
	return rows
}

func (r row) encode(t *trace) json.RawMessage {
	n := r.n
	var parent any
	if p := t.ids[n.parent]; p != nil {
		parent = p.ref
	} else if n.orphan {
		parent = n.parent
	}
	fields := []any{n.ref, parent, n.service, SafeName(n.s.Name), strings.TrimPrefix(n.s.Kind.String(), "SPAN_KIND_"), n.s.StartTimeUnixNano - t.start, n.duration(), n.status()}
	if r.tier < 5 || r.group != nil || n.orphan || n.cycle || len(n.e.Attributes) > 0 || len(n.s.Events)+len(n.s.Links) > 0 {
		fields = append(fields, annotation{n.id, n.slow, n.cycle, n.orphan, r.group, n.e})
	}
	raw, _ := json.Marshal(fields)
	return raw
}

// Compress returns a deterministic projection without modifying the input.
// Missing parents and cycles remain visible. Duplicate IDs are ambiguous and
// rejected. Only the original response's SpanIDs can resolve local references.
func Compress(data *otlp.TracesData, options Options) (Result, error) {
	profile := strings.ToLower(options.Profile)
	if profile == "" {
		profile = "compact"
	}
	if profile != "compact" && profile != "summary" && profile != "errors" {
		return Result{}, ErrInvalid
	}
	source := strings.ToLower(options.Completeness)
	if source == "" {
		source = "unknown"
	}
	if source != "unknown" && source != "complete" && source != "partial" {
		return Result{}, ErrInvalid
	}
	budget := options.MaxBytes
	if budget == 0 {
		budget = 32 << 10
	}
	if budget > 1<<20 {
		return Result{}, ErrLimit
	}
	t, err := index(data)
	if err != nil {
		return Result{}, err
	}
	v := view{Trace: t.id, Source: source, Start: t.start, Duration: t.end - t.start, Errors: t.failures, Roots: t.roots, Orphans: t.orphans, Cycles: t.cycles,
		Stats:   Stats{SourceSpans: len(t.nodes), OmittedSpans: len(t.nodes), HiddenErrors: t.failures},
		Columns: "ref,parent,service,operation,kind,offset_ns,duration_ns,status,details?", Rows: []json.RawMessage{}}
	if profile == "summary" {
		v.Services = t.services
	}
	rows := t.plan(profile)
	// Measure rows once. Count changes (including the truncation flag) are
	// measured on the small empty envelope only near the byte boundary.
	empty, _ := json.Marshal(v)
	if len(empty) > budget+1 {
		return Result{}, ErrBudget
	}
	used := 0
	initialStats, _ := json.Marshal(v.Stats)
	fixed := len(empty) - len(initialStats)
	selected := rows[:0]
	for _, r := range rows {
		raw := r.encode(t)
		size := used + len(raw)
		if len(selected) > 0 {
			size++
		}
		stats := v.Stats
		if r.group == nil {
			stats.IndividualSpans++
			stats.OmittedSpans--
		} else {
			stats.GroupRows++
			stats.GroupedSourceSpans += r.group.Count
			stats.OmittedSpans -= r.group.Count
		}
		if r.n.failed() {
			stats.HiddenErrors--
		}
		stats.Truncated = len(selected)+1 < len(rows)
		if len(empty)+size+32 > budget {
			encoded, _ := json.Marshal(stats)
			if fixed+len(encoded)+size > budget {
				// A large event list must not suppress smaller failures.
				continue
			}
		}
		v.Stats = stats
		r.raw = raw
		selected = append(selected, r)
		used = size
	}
	v.Truncated = len(selected) < len(rows)
	slices.SortFunc(selected, func(a, b row) int { return cmp.Compare(a.n.ref, b.n.ref) })
	ids := make(map[uint32]string, len(selected))
	for _, r := range selected {
		ids[r.n.ref] = r.n.id
		if parent := t.ids[r.n.parent]; parent != nil {
			ids[parent.ref] = parent.id
		}
		v.Rows = append(v.Rows, r.raw)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return Result{}, err
	}
	if len(raw) > budget {
		return Result{}, ErrBudget
	}
	return Result{raw, ids, v.Stats}, nil
}

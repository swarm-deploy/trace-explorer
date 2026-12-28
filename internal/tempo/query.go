package tempo

import (
	"maps"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Only allow unambiguous unquoted TraceQL keys. Scope is never supplied by a caller.
var keyPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]*(\.[a-zA-Z_0-9]+)*$`)

func query(in *pb.SearchTracesRequest) (url.Values, error) {
	// Both APIs use uint32 epoch seconds. Rounding outward would broaden the search.
	if in.From.Nanos != 0 || in.To.Nanos != 0 || in.From.Seconds <= 0 || in.To.Seconds > math.MaxUint32 {
		return nil, status.Error(codes.Unimplemented, "Tempo requires positive, whole-second search bounds through uint32 epoch seconds")
	}
	terms := []string{serviceTerm(in.ServiceName)}
	if in.OperationName != "" {
		terms = append(terms, "name = "+strconv.Quote(in.OperationName))
	}
	if in.ErrorsOnly {
		terms = append(terms, "status = error")
	}
	if d := in.MinDuration; d != nil {
		terms = append(terms, "traceDuration >= "+strconv.FormatInt(d.AsDuration().Nanoseconds(), 10)+"ns")
	}
	for _, attrs := range []struct {
		scope string
		tags  map[string]string
	}{{"resource.", in.ResourceAttributes}, {"span.", in.SpanAttributes}} {
		for _, k := range slices.Sorted(maps.Keys(attrs.tags)) {
			if !keyPattern.MatchString(k) {
				return nil, status.Error(codes.Unimplemented, "unsupported TraceQL attribute key")
			}
			terms = append(terms, attrs.scope+k+" = "+strconv.Quote(attrs.tags[k]))
		}
	}
	return url.Values{
		"q":     {"{ " + strings.Join(terms, " && ") + " }"},
		"start": {strconv.FormatInt(in.From.Seconds, 10)},
		"end":   {strconv.FormatInt(in.To.Seconds, 10)},
		"limit": {strconv.Itoa(int(in.Limit))},
	}, nil
}

func serviceTerm(service string) string {
	return "resource.service.name = " + strconv.Quote(service)
}

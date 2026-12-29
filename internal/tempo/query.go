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

// Use bare identifiers where possible. Quote other attribute names as one TraceQL token.
var keyPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9-]*(\.[a-zA-Z_0-9-]+)*$`)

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
		scope       string
		tags, types map[string]string
	}{{"resource.", in.ResourceAttributes, in.ResourceAttributeTypes}, {"span.", in.SpanAttributes, in.SpanAttributeTypes}} {
		for _, k := range slices.Sorted(maps.Keys(attrs.tags)) {
			key := k
			if !keyPattern.MatchString(k) {
				key = strconv.Quote(k)
			}
			value := attrs.tags[k]
			switch attrs.types[k] {
			case "bool":
				if value != "true" && value != "false" {
					return nil, status.Error(codes.InvalidArgument, "invalid boolean filter")
				}
			case "int":
				n, err := strconv.ParseInt(value, 10, 64)
				if err != nil {
					return nil, status.Error(codes.InvalidArgument, "invalid integer filter")
				}
				value = strconv.FormatInt(n, 10)
			case "double":
				n, err := strconv.ParseFloat(value, 64)
				if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
					return nil, status.Error(codes.InvalidArgument, "invalid numeric filter")
				}
				value = strconv.FormatFloat(n, 'f', -1, 64)
				if !strings.Contains(value, ".") {
					value += ".0"
				}
			default:
				value = strconv.Quote(value)
			}
			terms = append(terms, attrs.scope+key+" = "+value)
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

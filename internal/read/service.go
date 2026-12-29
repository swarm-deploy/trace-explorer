// Package read owns the bounded trace operations shared by transports.
package read

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/swarm-deploy/trace-explorer/internal/otlpjson"
	"github.com/swarm-deploy/trace-explorer/pkg/compress"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
)

// MaxResponseBytes is the largest serialized response allowed on gRPC.
const MaxResponseBytes = 16 << 20
const (
	maxJSON = 1 << 20
	timeout = 10 * time.Second
)

// Source accepts validated requests. Its result flag reports known partial data.
// Errors must contain safe status codes and messages, never backend payloads.
type Source interface {
	// Trace reads a single normalized ID.
	Trace(ctx context.Context, id string) (*otlp.TracesData, bool, error)
	// Search returns matching candidates without follow-up requests.
	Search(ctx context.Context, in *pb.SearchTracesRequest) ([]*pb.TraceSummary, bool, error)
	// Services discovers OTel service names.
	Services(ctx context.Context, limit int) ([]string, bool, error)
	// Operations discovers span names for one service.
	Operations(ctx context.Context, service string, limit int) ([]string, bool, error)
}

// Service implements the v1 operations against one source.
type Service struct {
	pb.UnimplementedTraceReadServiceServer
	source Source
}

// New attaches a source to a stateless read service.
func New(src Source) *Service { return &Service{source: src} }

func completeness(partial bool) pb.Completeness {
	if partial {
		return pb.Completeness_PARTIAL
	}
	return pb.Completeness_UNKNOWN
}

func bounded[T proto.Message](ctx context.Context, m T) (T, error) {
	var empty T
	if ctx.Err() != nil {
		return empty, status.FromContextError(ctx.Err()).Err()
	}
	if proto.Size(m) > MaxResponseBytes {
		return empty, status.Error(codes.ResourceExhausted, "response exceeds 16 MiB")
	}
	return m, nil
}

func normalize(id string, n int) (string, error) {
	if len(id) == n && id != strings.Repeat("0", n) {
		if _, err := hex.DecodeString(id); err == nil {
			return strings.ToLower(id), nil
		}
	}
	return "", status.Errorf(codes.InvalidArgument, "expected a nonzero %d-digit hexadecimal ID", n)
}

func validSourceID(id []byte, size int) bool {
	return len(id) == size && len(bytes.Trim(id, "\x00")) > 0
}

func validSpanIDs(sp *otlp.Span, id string) bool {
	if !validSourceID(sp.GetSpanId(), 8) || hex.EncodeToString(sp.GetTraceId()) != id {
		return false
	}
	if p := sp.GetParentSpanId(); len(p) > 0 && !validSourceID(p, 8) {
		return false
	}
	for _, link := range sp.GetLinks() {
		if !validSourceID(link.GetTraceId(), 16) || !validSourceID(link.GetSpanId(), 8) {
			return false
		}
	}
	return true
}

func (s *Service) load(ctx context.Context, id string) (*pb.GetTraceResponse, error) {
	id, err := normalize(id, 32)
	if err != nil {
		return nil, err
	}
	data, partial, err := s.source.Trace(ctx, id)
	if err != nil {
		return nil, err
	}
	count := 0
	for _, rs := range data.GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			count += len(ss.GetSpans())
			if count > otlpjson.MaxSpans {
				return nil, status.Error(codes.ResourceExhausted, "trace exceeds 10000 spans")
			}
			for _, sp := range ss.GetSpans() {
				if !validSpanIDs(sp, id) {
					return nil, status.Error(codes.Unavailable, "invalid or unexpected source identifier")
				}
			}
		}
	}
	if count == 0 {
		if partial {
			return nil, status.Error(codes.Unavailable, "partial response contained no usable spans")
		}
		return nil, status.Error(codes.NotFound, "trace not found")
	}
	if ctx.Err() != nil {
		return nil, status.FromContextError(ctx.Err()).Err()
	}
	return &pb.GetTraceResponse{Data: data, Completeness: completeness(partial)}, nil
}

// GetTrace returns the full source trace for trusted clients only.
func (s *Service) GetTrace(ctx context.Context, in *pb.GetTraceRequest) (*pb.GetTraceResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := s.load(ctx, in.GetTraceId())
	if err != nil {
		return nil, err
	}
	return bounded(ctx, result)
}

// GetCompressedTrace produces valid diagnostic JSON within the requested budget.
func (s *Service) GetCompressedTrace(ctx context.Context, in *pb.GetCompressedTraceRequest) (*pb.GetCompressedTraceResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	profile := in.GetProfile()
	switch profile {
	case pb.Profile_PROFILE_UNSPECIFIED:
		profile = pb.Profile_COMPACT
	case pb.Profile_COMPACT, pb.Profile_SUMMARY, pb.Profile_ERRORS:
	default:
		return nil, status.Error(codes.InvalidArgument, "invalid trace profile")
	}
	if in.GetMaxBytes() > maxJSON {
		return nil, status.Error(codes.ResourceExhausted, "max_bytes exceeds 1 MiB")
	}
	result, err := s.load(ctx, in.GetTraceId())
	if err != nil {
		return nil, err
	}
	out, err := compress.Compress(result.Data, compress.Options{Profile: strings.ToLower(profile.String()), MaxBytes: int(in.MaxBytes), Completeness: strings.ToLower(result.Completeness.String())})
	if err != nil {
		return nil, transformError(err)
	}
	return bounded(ctx, &pb.GetCompressedTraceResponse{Json: out.JSON, SpanIds: out.SpanIDs, Truncated: out.Stats.Truncated, Completeness: result.Completeness})
}

func transformError(err error) error {
	switch {
	case errors.Is(err, compress.ErrBudget):
		return status.Error(codes.ResourceExhausted, "insufficient JSON budget")
	case errors.Is(err, compress.ErrLimit):
		return status.Error(codes.ResourceExhausted, "trace exceeds compression limits")
	default:
		return status.Error(codes.Unavailable, "invalid source trace")
	}
}

// GetSpanDetails selects only original span IDs belonging to the requested trace.
func (s *Service) GetSpanDetails(ctx context.Context, in *pb.GetSpanDetailsRequest) (*pb.GetSpanDetailsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if len(in.GetSpanIds()) == 0 {
		return nil, status.Error(codes.InvalidArgument, "span_ids required")
	}
	if len(in.SpanIds) > 16 {
		return nil, status.Error(codes.ResourceExhausted, "at most 16 span IDs")
	}
	ids := make([]string, 0, len(in.SpanIds))
	for _, value := range in.SpanIds {
		id, err := normalize(value, 16)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	result, err := s.load(ctx, in.TraceId)
	if err != nil {
		return nil, err
	}
	data, missing, err := compress.Details(result.Data, ids)
	if err != nil {
		return nil, transformError(err)
	}
	if len(data) > maxJSON {
		return nil, status.Error(codes.ResourceExhausted, "details exceed 1 MiB")
	}
	return bounded(ctx, &pb.GetSpanDetailsResponse{Json: data, MissingSpanIds: missing, Completeness: result.Completeness})
}

// Request only the prefix needed for this discovery page. Backends expose
// a limit but no common cursor. The byte limit also bounds the page depth.
func pageSize(limit, offset uint32) (int, error) {
	if limit == 0 {
		limit = 20
	}
	end := uint64(offset) + uint64(limit)
	if end > MaxResponseBytes {
		return 0, status.Error(codes.ResourceExhausted, "page exceeds response capacity")
	}
	return int(end), nil
}

func validateSearch(in *pb.SearchTracesRequest) error {
	if strings.TrimSpace(in.GetServiceName()) == "" {
		return status.Error(codes.InvalidArgument, "service_name required")
	}
	if !in.From.IsValid() || !in.To.IsValid() || !in.From.AsTime().Before(in.To.AsTime()) {
		return status.Error(codes.InvalidArgument, "expected valid from < to timestamps")
	}
	if d := in.MinDuration; d != nil && (!d.IsValid() || d.AsDuration() < 0 || !proto.Equal(d, durationpb.New(d.AsDuration()))) {
		return status.Error(codes.InvalidArgument, "invalid min_duration")
	}
	if err := validateFilters(in.ResourceAttributes, in.ResourceAttributeTypes); err != nil {
		return err
	}
	return validateFilters(in.SpanAttributes, in.SpanAttributeTypes)
}

func validateFilters(values, types map[string]string) error {
	if _, ok := values[""]; ok {
		return status.Error(codes.InvalidArgument, "attribute key required")
	}
	for key, kind := range types {
		value, ok := values[key]
		if !ok {
			return status.Error(codes.InvalidArgument, "attribute type without a value")
		}
		switch kind {
		case "int":
			if _, err := strconv.ParseInt(value, 10, 64); err == nil {
				continue
			}
		case "double":
			if n, err := strconv.ParseFloat(value, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
				continue
			}
		case "bool":
			if value == "true" || value == "false" {
				continue
			}
		case "string":
			continue
		}
		return status.Error(codes.InvalidArgument, "invalid attribute value or type (string, bool, int, double)")
	}
	return nil
}

// SearchTraces returns bounded candidates, without promising completeness or order.
func (s *Service) SearchTraces(ctx context.Context, in *pb.SearchTracesRequest) (*pb.SearchTracesResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := validateSearch(in); err != nil {
		return nil, err
	}
	n, err := pageSize(in.Limit, 0)
	if err != nil {
		return nil, err
	}
	query := proto.CloneOf(in)
	query.Limit = uint32(n)
	traces, partial, err := s.source.Search(ctx, query)
	if err != nil {
		return nil, err
	}
	if len(traces) > n {
		traces, partial = traces[:n], true
	}
	for _, tr := range traces {
		id, err := normalize(tr.GetTraceId(), 32)
		if err != nil {
			return nil, status.Error(codes.Unavailable, "source returned invalid candidate ID")
		}
		tr.TraceId = id
	}
	return bounded(ctx, &pb.SearchTracesResponse{Traces: traces, Completeness: completeness(partial)})
}

func page(names []string, end int, offset uint32, partial bool) ([]string, pb.Completeness) {
	if len(names) > end {
		names, partial = names[:end], true
	}
	return names[min(int(offset), len(names)):], completeness(partial)
}

// ListServices returns bounded service names.
func (s *Service) ListServices(ctx context.Context, in *pb.ListServicesRequest) (*pb.ListServicesResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	n, err := pageSize(in.GetLimit(), in.GetOffset())
	if err != nil {
		return nil, err
	}
	names, partial, err := s.source.Services(ctx, n)
	if err != nil {
		return nil, err
	}
	services, c := page(names, n, in.GetOffset(), partial)
	return bounded(ctx, &pb.ListServicesResponse{Services: services, Completeness: c})
}

// ListOperations returns bounded operation names for one OTel service.
func (s *Service) ListOperations(ctx context.Context, in *pb.ListOperationsRequest) (*pb.ListOperationsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if strings.TrimSpace(in.GetServiceName()) == "" {
		return nil, status.Error(codes.InvalidArgument, "valid service_name required")
	}
	n, err := pageSize(in.Limit, in.Offset)
	if err != nil {
		return nil, err
	}
	names, partial, err := s.source.Operations(ctx, in.ServiceName, n)
	if err != nil {
		return nil, err
	}
	operations, c := page(names, n, in.GetOffset(), partial)
	return bounded(ctx, &pb.ListOperationsResponse{Operations: operations, Completeness: c})
}

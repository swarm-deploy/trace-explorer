// Package read owns the bounded trace operations shared by transports.
package read

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/swarm-deploy/trace-explorer/internal/otlpjson"
	"github.com/swarm-deploy/trace-explorer/pkg/compress"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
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

func limit(n uint32) (int, error) {
	if n > 100 {
		return 0, status.Error(codes.ResourceExhausted, "limit exceeds 100")
	}
	if n == 0 {
		return 20, nil
	}
	return int(n), nil
}

// Filters may appear in source request URLs and tool results. Restrict them
// before any transport can forward a credential, query or endpoint.
var (
	keySyntax     = regexp.MustCompile(`^[\pL\pN_][\pL\pN_./-]*$`)
	camelBoundary = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	sensitiveKey  = regexp.MustCompile(`(?i)(^|[_.\-/])(auth|headers?|session|dsn|connection[._-]?string|endpoint|query|traceql|statement|sql|q)([_.\-/]|$)|(^|[_.\-/])(url|uri)([_.-]full)?$`)
	valueSyntax   = regexp.MustCompile(`^[\pL\pN_./:*-][\pL\pN_./:*{} -]*$`)
	credential    = regexp.MustCompile(`(?i)(^|[.:_ /-])(authorization|credentials?|password|passwd|secret|cookie|token|(?:api|access|private)[._ -]?key)([.:_ /-]|$)|\b(?:bearer|basic) +|^(?:sk-|gh[pousr]_|github_pat_|eyJ[A-Za-z0-9_-]+\.)`)
	rawQuery      = regexp.MustCompile(`(?i)\b(select|exec|drop|alter|truncate|grant|revoke|insert +into|delete +from|create +table|update +.+ +set) +`)
	address       = regexp.MustCompile(`(?i)//|^(?:https?|file|ftp|postgres(?:ql)?|mysql|redis|grpc):|^[a-z0-9_.-]+:[0-9]+(?:/|$)`)
)

func validName(s string) bool {
	return len(s) <= 256 && valueSyntax.MatchString(s) && !credential.MatchString(s) && !rawQuery.MatchString(s) && !address.MatchString(s)
}

// ValidAttributeKey reports whether a key may appear in a filter or browser view.
func ValidAttributeKey(key string) bool {
	if len(key) > 256 || !keySyntax.MatchString(key) || strings.Contains(key, "//") {
		return false
	}
	// Check complete components, including accessToken and clientSecret.
	// Preserve the original spelling when issuing an exact filter.
	parts := camelBoundary.ReplaceAllString(key, "$1.$2")
	return !sensitiveKey.MatchString(parts) && !credential.MatchString(parts)
}

// CanFilterAttribute reports whether a scalar may be submitted as an exact
// filter. Individual backends may impose additional restrictions.
func CanFilterAttribute(key, value string) bool {
	return ValidAttributeKey(key) && validName(value)
}

func validateSearch(in *pb.SearchTracesRequest) error {
	if !validName(in.GetServiceName()) || (in.OperationName != "" && !validName(in.OperationName)) {
		return status.Error(codes.InvalidArgument, "service_name required and names must be safe identifiers or operation labels of up to 256 bytes")
	}
	if !in.From.IsValid() || !in.To.IsValid() || !in.From.AsTime().Before(in.To.AsTime()) {
		return status.Error(codes.InvalidArgument, "expected valid from < to timestamps")
	}
	if in.To.AsTime().Sub(in.From.AsTime()) > 24*time.Hour {
		return status.Error(codes.ResourceExhausted, "window exceeds 24h")
	}
	if d := in.MinDuration; d != nil && (!d.IsValid() || d.AsDuration() < 0 || d.AsDuration() > 24*time.Hour) {
		return status.Error(codes.InvalidArgument, "min_duration must be between zero and 24h")
	}
	if len(in.SpanAttributes)+len(in.ResourceAttributes) > 16 {
		return status.Error(codes.ResourceExhausted, "at most 16 attribute filters")
	}
	for _, attrs := range []map[string]string{in.SpanAttributes, in.ResourceAttributes} {
		for k, v := range attrs {
			if !CanFilterAttribute(k, v) {
				return status.Error(codes.InvalidArgument, "invalid attribute filter")
			}
		}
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
	n, err := limit(in.Limit)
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
		tr.RootService = compress.SafeName(tr.RootService)
		tr.RootOperation = compress.SafeName(tr.RootOperation)
	}
	return bounded(ctx, &pb.SearchTracesResponse{Traces: traces, Completeness: completeness(partial)})
}

func safeNames(names []string, n int, partial bool) ([]string, pb.Completeness) {
	if len(names) > n {
		names, partial = names[:n], true
	}
	for i, s := range names {
		names[i] = compress.SafeName(s)
	}
	return names, completeness(partial)
}

// ListServices returns bounded service names.
func (s *Service) ListServices(ctx context.Context, in *pb.ListServicesRequest) (*pb.ListServicesResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	n, err := limit(in.GetLimit())
	if err != nil {
		return nil, err
	}
	names, partial, err := s.source.Services(ctx, n)
	if err != nil {
		return nil, err
	}
	services, c := safeNames(names, n, partial)
	return bounded(ctx, &pb.ListServicesResponse{Services: services, Completeness: c})
}

// ListOperations returns bounded operation names for one OTel service.
func (s *Service) ListOperations(ctx context.Context, in *pb.ListOperationsRequest) (*pb.ListOperationsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if !validName(in.GetServiceName()) {
		return nil, status.Error(codes.InvalidArgument, "valid service_name required")
	}
	n, err := limit(in.Limit)
	if err != nil {
		return nil, err
	}
	names, partial, err := s.source.Operations(ctx, in.ServiceName, n)
	if err != nil {
		return nil, err
	}
	operations, c := safeNames(names, n, partial)
	return bounded(ctx, &pb.ListOperationsResponse{Operations: operations, Completeness: c})
}

// Package webui serves the browser application and its private read-only API.
package webui

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"strconv"

	"github.com/swarm-deploy/trace-explorer/internal/read"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

//go:embed all:static
var files embed.FS

// Handler mounts the compiled UI and only the four browser read operations.
// Plain go builds without the frontend still support gRPC and MCP.
func Handler(service *read.Service) (http.Handler, error) {
	assets, err := fs.Sub(files, "static/app")
	if err != nil {
		return nil, err
	}
	if _, err := fs.Stat(assets, "index.html"); err != nil {
		return nil, fmt.Errorf("missing browser assets (run make build): %w", err)
	}
	return routes(service, assets), nil
}

func routes(service *read.Service, assets fs.FS) http.Handler {
	mux := http.NewServeMux()
	static := http.FileServerFS(assets)
	mux.Handle("GET /{$}", static)
	mux.Handle("GET /assets/{file}", static)
	mux.HandleFunc("GET /api/services", func(w http.ResponseWriter, r *http.Request) {
		offset, err := pageOffset(r)
		if err != nil {
			http.Error(w, "Invalid offset", http.StatusBadRequest)
			return
		}
		out, err := service.ListServices(r.Context(), &pb.ListServicesRequest{Limit: 100, Offset: offset})
		if err != nil {
			failure(w, err)
			return
		}
		respond(w, out)
	})
	mux.HandleFunc("GET /api/operations", func(w http.ResponseWriter, r *http.Request) {
		offset, err := pageOffset(r)
		if err != nil {
			http.Error(w, "Invalid offset", http.StatusBadRequest)
			return
		}
		out, err := service.ListOperations(r.Context(), &pb.ListOperationsRequest{ServiceName: r.URL.Query().Get("service"), Limit: 100, Offset: offset})
		if err != nil {
			failure(w, err)
			return
		}
		respond(w, out)
	})
	mux.HandleFunc("POST /api/search", func(w http.ResponseWriter, r *http.Request) {
		if typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); typ != "application/json" {
			http.Error(w, "Expected JSON", http.StatusUnsupportedMediaType)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "Request too large", http.StatusRequestEntityTooLarge)
			return
		}
		var in pb.SearchTracesRequest
		if err != nil || protojson.Unmarshal(body, &in) != nil {
			http.Error(w, "Invalid search", http.StatusBadRequest)
			return
		}
		out, err := service.SearchTraces(r.Context(), &in)
		if err != nil {
			failure(w, err)
			return
		}
		respond(w, out)
	})
	mux.HandleFunc("GET /api/traces/{id}", func(w http.ResponseWriter, r *http.Request) {
		out, err := service.GetTrace(r.Context(), &pb.GetTraceRequest{TraceId: r.PathValue("id")})
		if err != nil {
			failure(w, err)
			return
		}
		trace, err := project(r.Context(), out)
		if err != nil {
			failure(w, err)
			return
		}
		respond(w, trace)
	})

	sameOrigin := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		sameOrigin.ServeHTTP(w, r)
	})
}

func pageOffset(r *http.Request) (uint32, error) {
	raw := r.URL.Query().Get("offset")
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(raw, 10, 32)
	return uint32(n), err
}

func respond(w http.ResponseWriter, out any) {
	var body []byte
	var err error
	if msg, ok := out.(proto.Message); ok {
		body, err = protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(msg)
	} else {
		body, err = json.Marshal(out)
	}
	if err != nil {
		http.Error(w, "Invalid result", http.StatusBadGateway)
		return
	}
	if len(body) > read.MaxResponseBytes {
		http.Error(w, "Response too large", http.StatusRequestEntityTooLarge)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

// No backend payload, query or input fragment belongs in an error response.
func failure(w http.ResponseWriter, err error) {
	code := status.Code(err)
	n := http.StatusBadGateway
	switch code {
	case codes.NotFound:
		n = http.StatusNotFound
	case codes.InvalidArgument:
		n = http.StatusBadRequest
	case codes.ResourceExhausted:
		n = http.StatusRequestEntityTooLarge
	case codes.Unimplemented:
		n = http.StatusUnprocessableEntity
	case codes.DeadlineExceeded:
		n = http.StatusGatewayTimeout
	case codes.Canceled:
		n = http.StatusRequestTimeout
	}
	http.Error(w, code.String(), n)
}

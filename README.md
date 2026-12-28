# Trace Explorer

Trace Explorer is a Go project for reading distributed traces from multiple
backends and preparing compact views for tools such as the swarm-deploy assistant.

## Read one OTLP trace in Go

Install `github.com/swarm-deploy/trace-explorer/pkg/compress` from this module.
Pass a single `*tracev1.TracesData` from `go.opentelemetry.io/proto/otlp/trace/v1`.
See the [runnable example](pkg/compress/example_test.go) and run
`go test ./pkg/compress -run ExampleCompress -v`. No client or server is needed.

```go
result, err := compress.Compress(data, compress.Options{Profile: "compact", MaxBytes: 8192})
if err != nil {
    return err
}
_, err = w.Write(result.JSON)
return err
```

- **compact** (default) reports time-ordered rows with integer nanosecond
  offsets from `start_unix_ns`. A group describes at least five consecutive
  matching leaves with one parent in one resource and scope. The row represents
  the first member. Its group includes the observed interval and the sum of
  durations. Overlap can make the sum larger than the interval.
- **summary** lists services, up to five slowest operations and diagnostics.
- **errors** includes failed operations, exception evidence, diagnostic signals
  and their ancestors. An observed exception alone does not increment `errors`.
  Parent references describe recorded links, including cycles. An absent parent
  appears by original ID. Duplicate IDs, mixed traces and negative durations fail.

`source_spans` equals `individual_spans + grouped_source_spans + omitted_spans`.
`group_rows` counts aggregates. `hidden_errors` counts unseen ERROR spans.
`completeness` describes the source independently of `truncated`, which
indicates budget loss. Profiles can deliberately omit spans. The budget covers
the whole UTF-8 object, including these fields. Zero selects 32 KiB. Above
1 MiB or 10,000 spans the library returns ErrLimit. A budget too small for
the envelope returns ErrBudget. Oversized rows are skipped so smaller
errors can still fit. Failed spans take priority, followed by diagnostic
signals, ancestors, slow spans and secondary branches. HTTP 4xx/5xx and
nonzero gRPC codes remain visible even without an explicit ERROR status.

Keep `result.SpanIDs` with that result to resolve numeric references to the
original hex IDs, including parents omitted from the rows. Never reuse
numbers across reads. Error, slow and group
rows include an original ID directly. Pass up to 16 original IDs to
`compress.Details`. Diagnostics keep a small attribute allowlist and up to
eight events and links each per span. Free-form messages are reduced to known
diagnoses. Names use conservative syntax and credential checks. Treat all
telemetry as untrusted data and keep private values out of instrumentation.

## Read API

[TraceReadService v1](api/traceexplorer/v1/read.proto) has a standalone Go
client at `github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1`.
Use `NewTraceReadServiceClient(conn)` and set a deadline. Use
`grpc.MaxCallRecvMsgSize(16 << 20)` for large reads. GetTrace returns potentially
sensitive OTLP and is for trusted programmatic clients only. GetCompressedTrace
and GetSpanDetails return JSON bytes to embed as an object, without quoting.

Use nonzero hex IDs (32 digits for traces, 16 for spans). Search requires
service and both UTC timestamps. Operation, ERROR status and exact attribute
filters must match the same span and resource. Minimum duration applies to
the trace. Root fields can be absent or differ from the matching service.
Treat results as candidates with no recency or exhaustiveness guarantee.

## Development

Use Go 1.27.5 or later, GNU Make and a C compiler for the race detector.

```sh
make build
./bin/trace-explorer --version
make check
```

| Command | Result |
| --- | --- |
| `make build` | Build `bin/trace-explorer`. Set `VERSION` to override the default `dev`. |
| `make lint` | Check module metadata, run Go vet, golangci-lint and formatting checks. |
| `make test` | Run all Go tests with the race detector. |
| `make check` | Run the same build, lint and test targets as CI. |

The first lint run installs the pinned golangci-lint version into `.tools/`
and needs access to a Go module proxy or a populated module cache.

See [AGENTS.md](AGENTS.md) for the development workflow and [project rules](.ai/rules/).

Use `make generate` on Linux amd64 with curl, unzip, tar and sha256sum to
regenerate the v1 client. The script pins protoc, OTLP and the Go generators.
CI runs `make verify-api` to detect drift and tests and vets both modules.
Run `go test ./pkg/compress -run TestSize -bench=. -benchmem -v` for compact
OTLP JSON comparisons and CPU and allocation benchmarks.

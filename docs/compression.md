# Choose a trace view

Use `profile` on `trace_get` or `GetCompressedTrace` to control which
parts of one trace you receive. The original trace stays in the backend.

| Profile | When to use it | What you get |
| --- | --- | --- |
| `summary` | Start an investigation | Services, up to five slowest operations and diagnostics |
| `compact` (default) | Follow the request across services | Time-ordered rows with repeated leaf spans grouped together |
| `errors` | Investigate a failure | Failed operations, exceptions, other diagnostic signals and their ancestors |

Only spans with OpenTelemetry ERROR status increment `errors`. An exception,
HTTP 4xx/5xx or nonzero gRPC status can provide evidence even when the span
has no explicit ERROR status.

## Read the result

Use `columns` to interpret `rows`. Time offsets are in nanoseconds from
`start_unix_ns`. A group represents at least five consecutive matching leaf
spans under the same parent, resource and scope. The row represents the first
member. Overlapping spans can make `sum_ns` larger than `interval_ns`.

Check three independent reasons a span may be missing.

- **Source.** `completeness` describes what the backend returned. It may
  be unknown or partial even when every available span fits.
- **Profile.** A summary intentionally omits spans. `omitted_spans` includes
  both profile and budget omissions. `hidden_errors` counts unseen ERROR spans.
- **Budget.** `truncated` signals loss due to `max_bytes`. Increase the budget
  or request details for individual spans. The default is 32 KiB and the
  maximum is 1 MiB for the whole UTF-8 object.

Each source span counts once. Add `individual_spans`, `grouped_source_spans`
and `omitted_spans` to obtain `source_spans`. `group_rows` counts aggregates.
Failed spans take priority, then diagnostic signals, ancestors, slow spans
and secondary branches. A large row can be skipped so smaller rows still fit.

Every row includes the original `span_id` in its details. Groups identify
the first member. Numeric references belong to one result only. Parent links
reflect the recording, including cycles. A missing parent retains its original ID.

Compressed rows preview up to eight events and eight links, prioritizing
exceptions. Check `omitted_events` and `omitted_links`. Request
[span details](mcp.md#from-a-service-to-a-span) with up to 16 original IDs
for the recorded events and valid links in source order, resource, scope,
span kind, flags, trace state and dropped counts. If the combined details
exceed 1 MiB, request fewer spans at a time.

## Attribute values

The UI, compressed views and span details preserve recorded names, status
messages and attribute values, including SQL, headers, URLs, exception text
and model payloads. Nested values use OTLP JSON and bytes use base64.
These values may contain credentials or personal data. MCP clients and
assistants can send them to a model and store them in conversation history.

## Compress OTLP directly in Go

Use `github.com/swarm-deploy/trace-explorer/pkg/compress` without running
a server. Pass a single trace as `*tracev1.TracesData` from
`go.opentelemetry.io/proto/otlp/trace/v1`. Run the
[complete example](../pkg/compress/example_test.go) from the repository root.

```sh
go test ./pkg/compress -run '^ExampleCompress$' -v
```

In a handler with an OTLP trace `data` and an `io.Writer` named `w`,
write the JSON directly.

```go
result, err := compress.Compress(data, compress.Options{Profile: "compact", MaxBytes: 8192})
if err != nil {
    return err
}
_, err = w.Write(result.JSON)
return err
```

Keep `result.SpanIDs` to resolve references for `compress.Details`.
Zero `MaxBytes` selects the default. Duplicate span IDs, mixed traces and
negative durations are invalid. More than 10,000 spans or a budget above
1 MiB returns `ErrLimit`. A budget too small for the envelope returns `ErrBudget`.

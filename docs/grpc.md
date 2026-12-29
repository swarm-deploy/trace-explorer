# Read traces over gRPC

Connect to `trace-explorer:9090` from the demo's private Docker network.
The [Jaeger demo](backends.md#try-a-different-backend) also accepts local
connections at `127.0.0.1:19090`. **Anyone with access can call `GetTrace`
and read raw, potentially sensitive OTLP.** Keep the listener private.

Use the [v1 service definition](../api/traceexplorer/v1/read.proto)
or the Go client at `github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1`.
In Go, call `NewTraceReadServiceClient(conn)` with an existing gRPC connection.
Set a deadline and use `grpc.MaxCallRecvMsgSize(16 << 20)` for large reads.

| RPC | Input | Result |
| --- | --- | --- |
| `ListServices` | Optional limit and offset | Service names |
| `ListOperations` | Service name, optional limit and offset | Operations in that service |
| `SearchTraces` | Service, UTC interval and optional filters | Candidates with trace IDs |
| `GetCompressedTrace` | Trace ID, optional profile and byte limit | [JSON view](compression.md), row reference map and truncation flag |
| `GetSpanDetails` | Trace ID and 1–16 original span IDs | JSON details and missing IDs |
| `GetTrace` | Trace ID | Raw OTLP for trusted clients |

Use nonzero hexadecimal IDs with 32 digits for a trace and 16 for a span.
Decode the JSON bytes in compressed and detail responses as an object.
Embedding them as a string adds an extra layer of quoting.

## Search filters

Use [the same time window and matching rules](backends.md#understand-search-results)
as MCP. List and search RPCs default to 20 results when `limit` is zero.
For service and operation discovery, set `offset` to the number of names
already read. A partial page can also indicate incomplete source data.
Discovery is a fresh query on each request. Names can change between pages.

Use exact values in `span_attributes` and `resource_attributes`. Each map
contains text. For a numeric HTTP status, send `"http.response.status_code": "500"`
and set that key to `"int"` in `span_attribute_types`. The corresponding
resource field is `resource_attribute_types`. Supported types are `string`
(default), `bool`, `int` and `double`. Go tools can use `AttributeFilters`
to convert JSON scalars while preserving integer precision.

Names and filters pass through without content filtering. Values can appear
in backend request URLs and tool results. The backend determines which
attribute keys and intervals it supports.

## Errors

An operation has 10 seconds or the client's earlier deadline. gRPC accepts
requests up to 64 KiB and responses up to 16 MiB. Source reads are limited
to 16 MiB after decompression and 10,000 spans. Oversized reads fail as a
whole. A smaller output budget only affects the compressed view.

| Status | What to check |
| --- | --- |
| `InvalidArgument` | IDs, required fields, timestamps or malformed filters |
| `ResourceExhausted` | Count or size limit, or a JSON budget too small for the result envelope |
| `Unimplemented` | A [backend restriction](backends.md), such as a minimum trace duration on Jaeger |
| `NotFound` | No trace with this ID. An empty search succeeds with zero candidates. |
| `Unavailable` | Backend connectivity, query path or malformed source data |
| `DeadlineExceeded` | The client or backend deadline expired |
| `Canceled` | The caller canceled the request |

# Choose a trace backend

All three backends support service and operation discovery, search, lookup
by trace ID and span details. Use the [query endpoints](../README.md#use-your-own-backend)
to connect an existing installation.

## Try a different backend

Run one demo at a time. They share loopback ports 8080 (MCP) and 8081
([web UI](ui.md)). Run
`docker compose down` in the active demo directory to remove it and its traces.

From the repository root, choose the directory for your backend.

| Backend | Directory | Other host ports on loopback |
| --- | --- | --- |
| VictoriaTraces 0.13.0 | Repository root | None |
| Grafana Tempo 3.1.2 | `examples/tempo` | None |
| Jaeger 2.23.0 | `examples/jaeger` | OTLP HTTP on 4318 and raw gRPC reads on 19090 for local testing |

Run these commands in that directory, then use the
[service list request](../README.md#quick-start) to find `checkout`.

```sh
docker compose up -d --build
docker compose run --rm seed
```

## Understand search results

Search requires a service and a UTC interval of at most 24 hours. Use
whole seconds, for example `2026-01-02T03:04:05Z`. The start is inclusive
and the end exclusive. Results are candidates and may arrive in any order.
A new trace can be readable by ID before it appears in search.

**Filters apply to the same span and its resource.** If `checkout` calls
`orders` and only the database span in `orders` fails, search for `orders`
with `errors_only`. Searching for an error in `checkout` can miss that trace.
The result can still show `checkout` as the root service. Root fields can
also be absent.

| Filter | Jaeger Query v3 | Tempo and VictoriaTraces |
| --- | --- | --- |
| Operation and error status | Exact operation and OpenTelemetry ERROR | Same |
| Resource and span attributes | Exact scalar values as strings. Conflicting values for the same key across scopes are unsupported. | Scoped string equality. Numeric attributes match only when stored as strings. |
| Minimum duration of the entire trace | Unsupported. Jaeger filters span duration. | Supported via `traceDuration`. Summaries show millisecond precision. |
| Time bounds | UTC timestamps | Whole Unix seconds from 1 through 4294967295 |

For [Jaeger](https://www.jaegertracing.io/docs/2.23/architecture/apis/),
Trace Explorer checks candidate spans after a bounded search. A page may
contain fewer matches than requested even if more exist.

For [Tempo](https://grafana.com/docs/tempo/latest/api_docs/) and
[VictoriaTraces](https://docs.victoriametrics.com/victoriatraces/querying/),
use attribute keys matching `[A-Za-z_][A-Za-z_0-9]*(\.[A-Za-z_0-9]+)*`.
Operation discovery accepts service names containing ASCII letters, digits,
dots, underscores, colons, slashes and hyphens. Discovery uses the backend's
default time range.

## Missing or incomplete results

- An empty search means no candidates matched this request. Check the
  service, time range and filters. Use a known trace ID if available.
- `PARTIAL` signals known gaps, such as unfinished backend work or a
  result cutoff. Narrow the interval or filters. `UNKNOWN` means the
  source did not establish completeness.
- A failure to reach the backend produces an error. Check the query URL,
  including `/select/tempo` on VictoriaTraces. See [error codes](grpc.md#errors).
- A [truncated view](compression.md) has a separate output budget.
  Increasing it cannot recover data missing from the source.

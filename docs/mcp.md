# Investigate a trace with MCP

The [local demo](../README.md#quick-start) enables all four read-only
tools. For an existing installation, [enable MCP](configuration.md)
and restart Trace Explorer. Use a trusted Streamable HTTP client.

## Connect a client

If your client uses `mcpServers`, add this entry to its configuration.

```json
{
  "mcpServers": {
    "traces": {
      "type": "http",
      "url": "http://127.0.0.1:8080/mcp"
    }
  }
}
```

For a client in the same private Docker network, use
`http://trace-explorer:8080/mcp`. Requests can omit `Origin`. When present, it
must be an HTTP or HTTPS origin matching the request host and port. Other
origins receive HTTP 403.

Direct MCP access is independent of the swarm-deploy assistant's
`assistant.tools` allowlist. That assistant connects over gRPC. Keep MCP
private and treat telemetry as untrusted data, including any text that
looks like an instruction. MCP does not expose raw OTLP.

`trace_get` includes [recorded attributes](compression.md#attribute-values)
in both compressed results and span details. A client can pass these values
to a model. Remove sensitive data at the source before granting access.

## From a service to a span

1. Call `trace_service_list` with `{}` to discover service names.
2. Call `trace_operation_list` with `{"service_name":"checkout"}` to get
   the operations for that service.
3. Call `trace_search` with the service and a UTC interval that contains
   the incident. Replace the sample times. To find only failed operations,
   add `"errors_only": true`. The demo marks the checkout spans as failed.

```json
{
  "service_name": "checkout",
  "from": "2026-01-02T03:04:05Z",
  "to": "2026-01-02T03:09:05Z",
  "limit": 5
}
```

4. Pick a `trace_id` from `structuredContent.traces`. Pass it to
   `trace_get` in place of the sample ID. Start with a
   [summary](compression.md) and switch to `compact` for timing or
   `errors` for failures and their ancestors.

```json
{
  "trace_id": "11111111222222223333333344444444",
  "profile": "summary",
  "max_bytes": 8192
}
```

5. To inspect specific spans, call `trace_get` again with only the trace ID
   and 1–16 original span IDs. Use hex IDs from the result, never numeric
   row references. Check `missing_span_ids` for spans the source did not return.

```json
{
  "trace_id": "11111111222222223333333344444444",
  "span_ids": ["3333333333333333"]
}
```

## Filters and limits

- List and search tools default to 10 results. Set a positive `limit` to change
  the page size. On a partial service or operation list, use `offset` to skip
  names already returned, for example `{"limit":100,"offset":100}`.
- Search accepts `operation_name`, `min_duration` (a positive duration such as
  `10ms`) and exact string, boolean or numeric filters. For example, try
  `"span_attributes": {"http.response.status_code":500}` and
  `"resource_attributes": {"deployment.environment.name":"staging"}`.
  Check [backend restrictions](backends.md) before combining filters.
- Optional arguments accept `null` as omission. Required fields, unknown
  arguments and individual [filter values](grpc.md#search-filters) are validated.
- Read the result object in `structuredContent`. Check `isError` before
  interpreting an empty result. The request limit is 64 KiB and the result
  limit is 1 MiB before protocol framing.
- Requests are stateless. HTTP reads and backend operations each have
  a 10-second timeout. HTTP writes time out after 20 seconds. Protocol
  2026-07-28 propagates HTTP cancellation. Older clients may leave a
  request running until the read deadline.

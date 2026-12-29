# Trace Explorer

Trace Explorer lets AI assistants and applications search distributed traces
in **Jaeger, Grafana Tempo and VictoriaTraces**. It reads from your existing
backend and returns a compact view, a summary or just the errors and their
parent spans.

For example, an assistant can find a failed checkout, follow the request to
a database call and inspect that span without loading the entire trace into
the conversation. Use the **web UI** to inspect the trace yourself,
**MCP** for an assistant or **gRPC** for an application.

## Quick start

With Git, Docker Compose 2.23.1+ and curl, try a local
[VictoriaTraces demo](docker-compose.yml). Docker builds Trace Explorer
from the checkout. The last command sends five synthetic checkout traces
with error status to VictoriaTraces.

```sh
git clone https://github.com/swarm-deploy/trace-explorer.git
cd trace-explorer
docker compose up -d --build
docker compose run --rm seed
```

Open [Trace Explorer](http://127.0.0.1:8081/), select `checkout` and open
a result. The [web UI](docs/ui.md) shows the span waterfall and groups
attributes by OpenTelemetry semantic convention. The demo enables the UI
explicitly. It is off by default in your own configuration.

To check the MCP connection from a terminal, ask which services are visible.

```sh
curl -fsS http://127.0.0.1:8080/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -H 'MCP-Protocol-Version: 2025-11-25' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"trace_service_list","arguments":{}}}'
```

Look for `checkout` in `result.structuredContent.services`. If the list
is empty, wait a few seconds and repeat the request. If the generator
couldn't connect during startup, rerun `docker compose run --rm seed`.

## Connect an assistant

Add `http://127.0.0.1:8080/mcp` as a Streamable HTTP server in your
[MCP client](docs/mcp.md). Try asking it to investigate the demo data.

> Find a failed checkout trace from the last hour. Show me the slowest operation,
> how long it took and the trace ID.

The demo publishes MCP and the UI on loopback. Keep all listeners private.
They have no built-in authentication, and gRPC clients can read raw traces.
Run `docker compose down` to remove the demo and its traces.

## Use your own backend

Choose one query endpoint per instance. Replace the example hostname with
one that Trace Explorer can reach. See [configuration](docs/configuration.md)
for a complete YAML file and [backend differences](docs/backends.md) for search limits.

| Backend | `datasource.provider` | `datasource.endpoint` | Local demo |
| --- | --- | --- | --- |
| VictoriaTraces | `tempo` | `http://victoria-traces:10428/select/tempo` | [Compose](docker-compose.yml) |
| Grafana Tempo | `tempo` | `http://tempo:3200` | [Compose](examples/tempo/docker-compose.yml) |
| Jaeger | `jaeger` | `http://jaeger:16686` | [Compose](examples/jaeger/docker-compose.yml) |

## Guides

- [Explore a trace in the browser](docs/ui.md)
- [Find traces and inspect spans with MCP](docs/mcp.md)
- [Query traces from an application with gRPC](docs/grpc.md)
- [Choose a trace view or compress OTLP in Go](docs/compression.md)
- [Build, test and contribute](CONTRIBUTING.md)

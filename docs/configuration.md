# Connect Trace Explorer to a backend

Send your application's OTLP data to your tracing backend. Point Trace
Explorer at that backend's **query endpoint**. Each instance reads from
one source. To query two sources, run a separate instance for each.

## Run with an existing backend

Save this as `trace.yaml` for a local binary that reads from VictoriaTraces
on the same host. For other sources, change both fields under `datasource`
using the [endpoint table](../README.md#use-your-own-backend).

```yaml
grpc:
  address: "127.0.0.1:9090"
mcp:
  enabled: true
  address: "127.0.0.1:8080"
ui:
  enabled: true
  address: "127.0.0.1:8081"
datasource:
  provider: tempo
  endpoint: http://127.0.0.1:10428/select/tempo
```

Start the [built binary](../CONTRIBUTING.md) with
`./bin/trace-explorer --config trace.yaml`. Run the
[service list request](../README.md#quick-start) to check connectivity.
A successful request can return an empty list if no services are visible.
Starting the process alone does not test the backend connection.

| Setting | Behavior |
| --- | --- |
| `grpc.address` | Required TCP listener. gRPC is always enabled. |
| `mcp.enabled` | Defaults to `false`. Enables the MCP HTTP server. |
| `mcp.address` | Defaults to `127.0.0.1:8080` when enabled. The HTTP path is always `/mcp`. |
| `ui.enabled` | Defaults to `false`. Enables the [web UI](ui.md) independently of MCP. |
| `ui.address` | Defaults to `127.0.0.1:8081` when enabled. Open `/` on this listener. An address alone does not enable it. |
| `datasource.provider` | Required. Use `jaeger` or `tempo`. VictoriaTraces uses `tempo`. |
| `datasource.endpoint` | Required HTTP(S) base URL. Keep any path prefix. Credentials, query strings and fragments are rejected. Redirects are not followed. |

Omit both `mcp` and `ui` for gRPC alone. Use a separate TCP address for
each enabled listener. A bind failure stops startup. Use one YAML document.
Unknown keys fail startup. Restart after editing.
On SIGINT or SIGTERM the service allows up to five seconds for active requests.

## Run in Docker

To use a release, replace `build: .` in the Compose example with
`image: swarmdeployorg/trace-explorer:1.2.3` for release `v1.2.3`.
Substitute an available version from [Docker Hub](https://hub.docker.com/r/swarmdeployorg/trace-explorer/tags).
Images support Linux on AMD64 and ARM64. Omit the leading `v` or `V` and
keep any prerelease suffix. There is no automatic `latest` tag.

In the [Compose example](../docker-compose.yml), change the inline
`configs.explorer.content` to use your backend's address. When connecting
to an existing backend, remove the demo storage service, its `depends_on`
entry and `seed`. Join the backend's network if you use its service name.

- Inside a container, `127.0.0.1` means the container itself. Use `:9090`
  for gRPC, `:8080` for MCP and `:8081` for the UI on a private Docker
  network. Publish `127.0.0.1:8081:8081` to reach the UI from the host.
  Remove the port mapping and the `ui` block to turn off the demo UI.
- For a file mount, make the file readable by UID 65532 and mount it
  read-only at the path passed to `--config`. See the [gRPC-only Jaeger
  configuration](../jaeger.example.yaml).
- No listener implements TLS or client authentication. Any gRPC
  client can read raw OTLP. Limit access to trusted clients. For remote
  use, enforce authentication and TLS at a proxy and prevent direct access
  to the listeners. Trace Explorer needs no Docker socket.

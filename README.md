# Trace Explorer

Trace Explorer is a Go project for reading distributed traces from multiple
backends and preparing compact views for tools such as the swarm-deploy assistant.

The initial binary supports `--version` and `--help`. Trace retrieval, compression
and the gRPC API are planned.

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

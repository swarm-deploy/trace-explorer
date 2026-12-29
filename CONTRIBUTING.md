# Contributing to Trace Explorer

Use Go 1.27.5 or later, Node.js 24 with npm, GNU Make and a C compiler
for the race detector.
Read [AGENTS.md](AGENTS.md) for the development and review workflow.

## Build and test

```sh
make build
./bin/trace-explorer --version
make check
```

`make build` writes `bin/trace-explorer`. Pass `VERSION` to override `dev`.
It runs `make ui` first to install locked dependencies (including the
published `@swarm-deploy/uikit` archive from GitHub), type-check the Vue
app and build the assets embedded by Go. Rebuild the binary after UI edits.
A plain `go build` from a fresh checkout supports gRPC and MCP alone.
Enabling the UI in that binary fails at startup. The Docker build includes
the assets and needs no Node.js runtime in the final image.

`make check` runs build, lint and race-enabled tests. The first lint run
installs the pinned golangci-lint in `.tools/` and needs access to a Go
module proxy or a populated cache. Normal tests use local fixtures.

| Task | Command |
| --- | --- |
| Test grouping and timeline logic, then both Go modules with the race detector | `make test` |
| Check module metadata, vet, lint and formatting | `make lint` |
| Compare trace view sizes and benchmark compression | `go test ./pkg/compress -run TestSize -bench=. -benchmem -v` |
| Check MCP configuration and transport without an LLM | `go test ./cmd/trace-explorer -run '^TestMCP(Config\|Transport)$' -count=1` |

After editing [the v1 contract](api/traceexplorer/v1/read.proto), run
`make generate` on Linux amd64 with curl, unzip, tar and sha256sum. The
script pins protoc, OTLP and Go generators. Commit the regenerated client
with its inputs. CI also runs `make verify-api` to detect drift.

## Publish a Docker image

The [release workflow](.github/workflows/release.yaml) needs the Actions
secrets `DOCKERHUB_LOGIN` and `DOCKERHUB_PASSWORD`. Use a Docker Hub access
token with push access to `swarmdeployorg/trace-explorer` for the password.

Publish a GitHub Release or prerelease with a version tag such as `v1.2.3`
or `v1.2.3-rc.1`. Pushing the tag alone does not publish an image.
The workflow listens for `released` and `prereleased`. Publish prereleases
directly because [GitHub skips `prereleased` for saved drafts](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#release).

After the workflow succeeds, run `docker buildx imagetools inspect` on the
[versioned image](docs/configuration.md#run-in-docker) to check both platforms.

## Live tests

Run from the repository root against **fresh, disposable backends only**.
These tests write synthetic data. Stop any running demo first. Cleanup
removes its traces. Ensure mounted YAML files are readable by container users.

### Jaeger, gRPC and MCP

Use the [Jaeger stack](examples/jaeger/docker-compose.yml) without running
`seed`. Once Jaeger is ready, run the gRPC test first. It writes one successful
and one failed checkout and checks all six RPCs. The MCP test reads those
traces and checks all four tools, including the HTTP 500 and database error.

```sh
docker compose -f examples/jaeger/docker-compose.yml up -d --build
TRACE_LIVE_GRPC=127.0.0.1:19090 TRACE_LIVE_OTLP=http://127.0.0.1:4318 \
  go test ./cmd/trace-explorer -run '^TestJaegerLive$' -count=1 -v
TRACE_LIVE_MCP=http://127.0.0.1:8080/mcp \
  go test ./cmd/trace-explorer -run '^TestMCPLive$' -count=1 -v
docker compose -f examples/jaeger/docker-compose.yml down
```

If you repeat the tests without cleanup, the fixture is reused to avoid
duplicate span IDs. Recreate the stack after the one-hour search window expires.

### Tempo and VictoriaTraces

Run just the storage services with loopback ports for the adapter tests.
The checkout succeeds while a downstream database span fails. The test
checks that the error matches the database service alone.

```sh
docker compose -f examples/tempo/docker-compose.yml run -d --rm --name explorer-tempo \
  -p 127.0.0.1:13200:3200 -p 127.0.0.1:14318:4318 tempo
docker compose run -d --rm --name explorer-vt -p 127.0.0.1:20428:10428 victoria-traces

curl --retry 30 --retry-connrefused --retry-delay 1 -fsS http://127.0.0.1:13200/ready
curl --retry 30 --retry-connrefused --retry-delay 1 -fsS http://127.0.0.1:20428/health
TEMPO_TEST_QUERY=http://127.0.0.1:13200 TEMPO_TEST_OTLP=http://127.0.0.1:14318 \
  go test -count=1 -run '^TestLive$' -v ./internal/tempo
TEMPO_TEST_QUERY=http://127.0.0.1:20428/select/tempo \
  TEMPO_TEST_OTLP=http://127.0.0.1:20428/insert/opentelemetry \
  go test -count=1 -run '^TestLive$' -v ./internal/tempo
docker stop explorer-tempo explorer-vt
```

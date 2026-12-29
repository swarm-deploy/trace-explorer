FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS ui
WORKDIR /src/ui
COPY ui/package*.json ./
RUN npm ci --no-fund --no-audit
COPY ui/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY pkg/grpc-api/go.mod pkg/grpc-api/go.sum ./pkg/grpc-api/
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY --from=ui /src/internal/webui/static/app ./internal/webui/static/app
COPY pkg ./pkg
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-X main.version=${VERSION}" -o /trace-explorer ./cmd/trace-explorer

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /trace-explorer /trace-explorer
USER 65532:65532
ENTRYPOINT ["/trace-explorer"]

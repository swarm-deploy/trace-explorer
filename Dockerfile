FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY pkg/grpc-api/go.mod pkg/grpc-api/go.sum ./pkg/grpc-api/
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY pkg ./pkg
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${VERSION}" -o /trace-explorer ./cmd/trace-explorer

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /trace-explorer /trace-explorer
USER 65532:65532
ENTRYPOINT ["/trace-explorer"]

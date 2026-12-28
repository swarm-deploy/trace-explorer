#!/bin/sh
# Run from the repository root on Linux amd64.
set -eu
mkdir -p .tools/bin
export GOBIN="$PWD/.tools/bin"
export PATH="$GOBIN:$PATH"
fetch() {
    if ! echo "$1  $2" | sha256sum --check --status 2>/dev/null; then
        curl -fsSL "$3" -o "$2"
        echo "$1  $2" | sha256sum --check
    fi
}
fetch b24b53f87c151bfd48b112fe4c3a6e6574e5198874f38036aff41df3456b8caf .tools/protoc.zip https://github.com/protocolbuffers/protobuf/releases/download/v33.2/protoc-33.2-linux-x86_64.zip
fetch cefb4cf0dee432bdd0eb25af73ed4c996b16e80baea7f98285c413184c1b92ad .tools/proto.tgz https://github.com/open-telemetry/opentelemetry-proto/archive/refs/tags/v1.11.0.tar.gz
unzip -qo .tools/protoc.zip -d .tools
tar -xzf .tools/proto.tgz -C .tools
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.1
protoc -Iapi -I.tools/include -I.tools/opentelemetry-proto-1.11.0 \
    --go_out=paths=source_relative:pkg/grpc-api \
    --go-grpc_out=paths=source_relative:pkg/grpc-api traceexplorer/v1/read.proto

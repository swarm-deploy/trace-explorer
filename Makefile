VERSION ?= dev
LINT_VERSION := v2.14.0
GOLANGCI_LINT := $(CURDIR)/.tools/$(LINT_VERSION)/golangci-lint

.PHONY: build test lint check

build:
	CGO_ENABLED=0 go build -trimpath -ldflags '-X main.version=$(VERSION)' -o bin/trace-explorer ./cmd/trace-explorer

test:
	go test -race ./...
	go -C pkg/grpc-api test -race ./...

$(GOLANGCI_LINT):
	GOBIN="$(dir $@)" go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(LINT_VERSION)

lint: $(GOLANGCI_LINT)
	go mod tidy -diff
	go vet ./...
	go -C pkg/grpc-api mod tidy -diff
	go -C pkg/grpc-api vet ./...
	$(GOLANGCI_LINT) run
	$(GOLANGCI_LINT) fmt --diff

check: build lint test

.PHONY: generate verify-api
generate:
	sh scripts/generate.sh

verify-api: generate
	test -z "$$(git status --porcelain -- pkg/grpc-api)"

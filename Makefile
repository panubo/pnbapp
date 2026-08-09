export GOPATH := $(shell pwd)/.gopath
export GOMODCACHE := $(shell pwd)/.gomodcache
export GOCACHE := $(shell pwd)/.gocache
export GOLANGCI_LINT_CACHE := $(shell pwd)/.golangci-lint-cache

.PHONY: all build test lint snapshot clean schema

all: lint test build schema

build:
	go build -ldflags "-X main.version=dev-make -X main.commit=$$(git rev-parse --short HEAD 2>/dev/null || echo 'none') -X main.date=$$(date -u +%Y-%m-%dT%H:%M:%SZ) -X main.builtBy=make" -o pnbapp main.go

test:
	go test -v ./...

lint:
	golangci-lint fmt
	golangci-lint run

schema: build
	./pnbapp schema > schema.json

snapshot:
	goreleaser build --snapshot --clean

clean:
	rm -f pnbapp schema.json
	rm -rf bin/
	rm -rf dist/
	-chmod -R +w .gopath/ .gomodcache/ .gocache/ .golangci-lint-cache/ 2>/dev/null || true
	-rm -rf .gopath/ .gomodcache/ .gocache/ .golangci-lint-cache/ 2>/dev/null || true

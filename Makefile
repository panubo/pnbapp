export GOPATH := $(shell pwd)/.gopath
export GOMODCACHE := $(shell pwd)/.gomodcache
export GOCACHE := $(shell pwd)/.gocache
export GOLANGCI_LINT_CACHE := $(shell pwd)/.golangci-lint-cache
export GOTOOLCHAIN := go1.26.7+auto

.PHONY: all build test test-e2e lint snapshot release completions clean schema install-dev-deps

all: lint test build schema

build:
	go build -ldflags "-X main.version=dev-make -X main.commit=$$(git rev-parse --short HEAD 2>/dev/null || echo 'none') -X main.date=$$(date -u +%Y-%m-%dT%H:%M:%SZ) -X main.builtBy=make" -o pnbapp main.go

test:
	go test -race -count=1 ./...

# End-to-end tests: build the real binary and exercise it with fake
# helm/kubeconform shims (requires git).
test-e2e:
	go test -tags integration -count=1 -v ./cmd/

lint:
	golangci-lint fmt
	golangci-lint run

schema: build
	./pnbapp schema > schema.json

snapshot:
	goreleaser build --snapshot --clean

# Generate shell completions into completions/ (also run by GoReleaser
# before-hooks when packaging release archives).
completions:
	./scripts/generate-completions.sh

# Cut and publish a release (GitHub release + checksums + Homebrew cask).
# Requires GITHUB_TOKEN with write access to panubo/pnbapp AND
# panubo/homebrew-tap. See DEVELOPMENT.md.
release:
	@git describe --exact-match --tags HEAD >/dev/null 2>&1 || \
		(echo "Error: HEAD is not tagged. Create and push a tag first, e.g.:" && \
		 echo "  git tag -a v0.1.0 -m 'v0.1.0' && git push origin v0.1.0" && exit 1)
	goreleaser release --clean

clean:
	rm -f pnbapp schema.json pnbapp-gen
	rm -rf completions/
	rm -rf bin/
	rm -rf dist/
	-chmod -R +w .gopath/ .gomodcache/ .gocache/ .golangci-lint-cache/ 2>/dev/null || true
	-rm -rf .gopath/ .gomodcache/ .gocache/ .golangci-lint-cache/ 2>/dev/null || true

install-dev-deps:
	@which brew > /dev/null || (echo "Error: Homebrew is required. Install from https://brew.sh" && exit 1)
	@echo "Installing dev dependencies via Homebrew..."
	brew install go golangci-lint goreleaser helm@3 kubeconform kubernetes-cli sops
	@echo "Linking helm@3 (keg-only, so helm v4 can coexist)..."
	-brew link --overwrite helm@3
	@echo "Installing required Helm plugins..."
	helm plugin list | grep -q "diff" || helm plugin install --verify=false https://github.com/databus23/helm-diff
	helm plugin list | grep -q "secrets" || helm plugin install --verify=false https://github.com/jkroepke/helm-secrets
	@echo "All dev dependencies installed."

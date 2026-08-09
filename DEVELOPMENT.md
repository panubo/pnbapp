# Development Guide

This guide outlines standard operating procedures, code style, tooling workflows, and testing processes for the `pnbapp` repository.

## Local Environment

To limit system impact and ensure reproducible environments, always use a local Go path and cache directories.

Set the following environment variables:

```bash
export GOPATH=$(pwd)/.gopath
export GOMODCACHE=$(pwd)/.gomodcache
export GOCACHE=$(pwd)/.gocache
export GOLANGCI_LINT_CACHE=$(pwd)/.golangci-lint-cache
```

These directories are ignored by Git in `.gitignore`.

## Layout & Directory Conventions

- `cmd/pnbapp/`: Main executable entrypoint and command definition using `alecthomas/kong`.
- `pkg/`: Reusable packages and core domain logic, avoiding tight coupling with the CLI command structure.

## Code Formatting & Quality

Code must be formatted and linted before being committed or reviewed.

Run:
```bash
golangci-lint fmt
golangci-lint run
```

## Unit Testing

Tests must be added or updated with any functional changes. Use standard Go testing framework and ensure high test coverage.

Run tests:
```bash
go test -v ./...
```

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

- `main.go`: Main executable entrypoint at the repository root.
- `cmd/`: CLI command definition structs and subcommands using `alecthomas/kong`.
- `pkg/`: Reusable packages and core domain logic, avoiding tight coupling with the CLI command structure.

## Logging, Verbosity, and Stdout vs. Stderr

When implementing or modifying subcommands that produce raw stdout streams (like `template` which outputs Kubernetes manifests), we **MUST** print all debugging, verbose traces, or logs strictly to `os.Stderr`.

This is critical because users frequently pipe the output of these commands to downstream tools:
```bash
pnbapp template apps/prod/mychart | kubectl apply -f -
```
Any unstructured log output on `stdout` will contaminate the stream and break down-stream parsing.

## Environment Variables and Struct-based Configuration

To maintain code testability, clarity, and loose coupling, **DO NOT** bury environment variables (such as `os.Getenv`) inside utility packages or core domain packages under `pkg/`. 

Instead, environmental parameters must be defined as flags/arguments on the CLI structure inside `cmd/` (e.g. within `Globals` in `cmd/root.go`) using Kong's native `env` tag support. These settings should then be explicitly passed into functions under `pkg/` as standard function parameters or configuration structs.

This ensures all configuration is transparent, self-documenting in `--help`, and trivial to mock or test.

## Designing Boolean CLI Flags

When implementing boolean flags in your CLI commands (especially inside `cmd/root.go` or individual subcommand structs):

1. **Defaulting to `false`**: Standard boolean flags default to `false` (e.g. `--verbose` or `--dryrun`). The user passes `--verbose` to set it to `true`.
2. **Defaulting to `true` (Negatable Flags)**: If a boolean flag must be enabled by default (such as `--sops`), **always specify the `negatable:""` struct tag**.
   - This automatically enables dual-flag support: `--sops` (sets to `true`) and `--no-sops` (sets to `false`).
   - It guarantees that the default value is explicitly documented, and the help menu automatically formats it cleanly as:
     ```text
     --[no-]sops     Enable SOPS decryption of secrets. (default: true)
     ```
   - This provides excellent, self-documenting discoverability for your users.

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

# AGENTS.md — pnbapp

Project instructions for AI coding agents (e.g. pi). This repository is the Panubo Application Tool (`pnbapp`), a Go CLI for managing Kubernetes applications with Helm and ArgoCD. Only Helm v3 is supported.

## Documentation References

Consult and update these files as appropriate; keep their boundaries intact (do not cross-contaminate):

- **README.md** — User-facing manual: project overview, installation, subcommand usage, global options, `config.yaml` reference.
- **CLI_REFERENCE.md** — Auto-generated CLI reference (commands, options, env vars, defaults, extended help).
- **GODOC.md** — Auto-generated Go API package reference.
- **DEVELOPMENT.md** — Developer SOPs: local Go environment, directory conventions, code style, linting, testing.
- **SPEC.md** — Architectural blueprints and pending feature specs. Once a feature is implemented, the codebase is the source of truth — update, check off, or archive the spec.

## Build Tooling — Prefer the Makefile

Prefer the `Makefile` targets over running `go build`, `go test`, or `golangci-lint` directly. The Makefile exports the local Go environment itself (see below), pins `GOTOOLCHAIN`, and injects version ldflags into builds:

- `make lint` — format + lint (`golangci-lint fmt` + `golangci-lint run`)
- `make test` — `go test -v ./...`
- `make build` — build the `pnbapp` binary with version ldflags
- `make schema` — build, then regenerate `schema.json` (run whenever the config schema changes)
- `make all` — lint, test, build, and schema in one go

Only invoke `go`/`golangci-lint` directly when a specific Make target doesn't cover the need (e.g. `go run`, `go vet` on a single package).

## Local Go Environment

When running Go tooling outside the Makefile, always use local Go paths and cache (all git-ignored) to keep the system clean and environments reproducible:

```bash
export GOPATH=$(pwd)/.gopath
export GOMODCACHE=$(pwd)/.gomodcache
export GOCACHE=$(pwd)/.gocache
export GOLANGCI_LINT_CACHE=$(pwd)/.golangci-lint-cache
```

## Layout

- `main.go` — executable entrypoint at the repo root.
- `cmd/` — CLI command definition structs and subcommands using `alecthomas/kong`.
- `pkg/` — reusable packages and core domain logic; keep loosely coupled from the CLI.

## Key Rules

1. **Keep stdout clean.** Commands that emit raw streams (e.g. `template` outputting Kubernetes manifests) MUST print all debug/verbose/log output to `os.Stderr` — users pipe stdout into tools like `kubectl apply -f -`, and any log contamination breaks downstream parsing.
2. **No `os.Getenv` in `pkg/`.** Define environment-backed settings as CLI flags on the `cmd/` structs (e.g. in `Globals` in `cmd/root.go`) using Kong's `env` tag, then pass them into `pkg/` functions as parameters or config structs. This keeps configuration visible in `--help` and trivially testable.
3. **Boolean flags.** Standard booleans default to `false`. If a boolean must default to `true`, always add the `negatable:""` kong tag so both `--flag` and `--no-flag` work and the default is documented (e.g. `--[no-]sops`).
4. **Lint and format after every Go change** with `make lint` (or `golangci-lint fmt` / `golangci-lint run` with the local Go env exported).
5. **Tests.** Add or update tests with any functional change; use the standard Go testing framework and aim for high coverage. Run with `make test` (`go test -v ./...`).
6. **Regenerate `schema.json`** with `make schema` whenever the `config.yaml` schema changes.
7. **Docs boundaries.** User manuals → `README.md`; developer setup/style → `DEVELOPMENT.md`; unimplemented specs/backlog → `SPEC.md`. Keep `CLI_REFERENCE.md` and `GODOC.md` in sync via their auto-generation.

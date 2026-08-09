# Project Instructions (pnbapp)

Welcome to the Panubo Application Tool (`pnbapp`) repository. This file defines the layout, standards, and references for all subsequent AI agent sessions working on this project.

## Documentation Reference Directory

To ensure consistent context and maintain clean boundaries, always consult and update the following files:

*   **[README.md](README.md)**:
    *   **Purpose:** High-level project definition, installation instructions, and general user guide.
    *   **Contents:** Core tool philosophy, Homebrew tap instructions, platform/subcommand syntax (`pnbapp XXX`), global options (`--dryrun`), and pointers to reference manuals.
*   **[CLI_REFERENCE.md](CLI_REFERENCE.md)**:
    *   **Purpose:** Comprehensive command-line interface reference.
    *   **Contents:** Auto-generated listing of all available commands, options, environment variables, default values, and embedded extended help manuals.
*   **[GODOC.md](GODOC.md)**:
    *   **Purpose:** Developer Go API package references.
    *   **Contents:** Auto-generated module structures, functions, interfaces, and code documentation.
*   **[DEVELOPMENT.md](DEVELOPMENT.md)**:
    *   **Purpose:** Standard operating procedures, code style, tooling workflows, and testing processes.
    *   **Contents:** Language specifics (Go, local GOPATH/cache environment overrides, static analysis/formatting using `golangci-lint`), directory conventions (`cmd/` and `pkg/`), unit testing rules (API mocking, coverage target), and `Makefile`/GoReleaser configuration.
*   **[SPEC.md](SPEC.md)**:
    *   **Purpose:** Architectural blueprints and pending feature specifications.
    *   **Contents:** Detailed design patterns, individual command specifications, and upcoming feature ideas. Once a feature is implemented, the codebase becomes the source of truth, and its spec here should be updated, checked off, or archived.

## Key Rules for Contributors & AI Agents

1.  **Maintain Documentation Boundaries:** Do not cross-contaminate files. Keep user manuals in `README.md`, developer setups in `DEVELOPMENT.md`, and unimplemented specifications/backlog in `SPEC.md`.
2.  **Lint and Format Often:** After making Go changes, always format and lint using `golangci-lint fmt` and `golangci-lint run`.

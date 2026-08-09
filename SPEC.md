# Specifications & Architectural Blueprints

This document holds architectural designs and specifications for implemented and upcoming commands.

## Architecture

`pnbapp` is a Go CLI designed to replace shell-based deployment and templating operations for Panubo applications (ArgoCD and Helm based).

It uses:
- `alecthomas/kong` for command line parameter parsing and routing.
- Standard libraries and structured modules under `pkg/` for template rendering and validations.

## Commands Specification

### 1. `pnbapp template` (Placeholder Implemented)

Performs a helm template on a pnbapp directory and outputs the templated Kubernetes manifests.

**Status:** Scaffolding & CLI Placeholder Implemented.

#### Future Design details:
- Parse `config.yaml` from the targeted path.
- Support rendering Helm releases and outputting raw manifests combined.

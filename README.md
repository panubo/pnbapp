# Panubo Application

CLI tool for managing Kubernetes applications with Helm v3 and ArgoCD.

> **ArgoCD compatibility:** `pnbapp template` and the `diff` commands are intended to
> approximate the manifests ArgoCD renders for a Helm chart, but they are not identical.
> Output may differ from what ArgoCD renders or stores in the cluster; see
> [ArgoCD Compatibility and Known Differences](#argocd-compatibility-and-known-differences).

## Installation

### Homebrew (recommended)

`pnbapp` is published as a Homebrew cask in the [panubo/tap](https://github.com/panubo/homebrew-tap) tap:

```bash
brew install --cask panubo/tap/pnbapp
```

Upgrade an existing installation with:

```bash
brew upgrade --cask pnbapp
```

Bash, zsh and fish completions are installed automatically by the cask.

The release binaries are not code-signed or notarised. The cask removes the macOS
quarantine attribute after installation; if you download and install a release
archive manually on macOS, remove it yourself:

```bash
xattr -d com.apple.quarantine /path/to/pnbapp
```

### Release binaries

Pre-built `linux` and `darwin` binaries (amd64/arm64) are attached to every
[GitHub release](https://github.com/panubo/pnbapp/releases). Each archive is
listed in `checksums.txt`; verify it before installing:

```bash
sha256sum -c --ignore-missing checksums.txt
```

### From source

With a Go toolchain installed:

```bash
go install github.com/panubo/pnbapp@latest
```

Or clone the repository and build with the `Makefile`:

```bash
make build
```

## System Dependencies

- **Helm v3** (Required)
- **Kubeconform** (Required, used to validate generated Kubernetes manifests using `-strict -ignore-missing-schemas` validation, with the bundled schemas plus the [Datree CRDs catalog](https://github.com/datreeio/CRDs-catalog))
- **SOPS** (Optional, required when encrypted values or secrets inside `extras/` are decrypted with `--sops`)
- **helm-secrets plugin** (Optional, required together with SOPS; encrypted values are passed to Helm as `secrets://` references)
- **oras** (Optional, required by the `bundle` subcommands to push/pull OCI artifacts and list repository tags)

**IMPORTANT:** Only Helm v3 is supported. **Helm v4 is NOT supported.**

On macOS the Homebrew cask does not install the system dependencies; install them
separately:

```bash
brew install helm@3 kubeconform
# helm@3 is keg-only so it can coexist with helm v4; link it so `helm` is v3
brew link --overwrite helm@3
```

Install `oras` to use the `bundle` subcommands; it is validated lazily at command start with clear error messages.

The `sops` binary and the helm-secrets plugin are checked together, and only when SOPS processing is actually needed. For example, `pnbapp template --no-sops` and apps with plaintext values do not require either.

## Global Flags

These options are supported across all subcommands:
- **`--dryrun`**: Show what would be done without actually doing it.
- **`--verbose` / `-v`**: Enable verbose output (prints executed shell commands prefixed with their duration, e.g. `[ran in 678ms]`).
- **`--kube-version`**: Target Kubernetes version (default: `1.34`, env: `TARGET_K8S_VERSION`).
- **`--[no-]sops`**: Enable or disable SOPS decryption of secrets (default: enabled, env: `SOPS`).
- **`--[no-]kubeconform-crds`**: Also validate third-party resources using the Datree CRDs catalog (default: enabled). Disable it to use only kubeconform's bundled schemas; this is equivalent to `--kubeconform-schema-location default`.
- **`--kubeconform-schema-location`**: Kubeconform schema location (repeatable). When set, it overrides the built-in locations entirely, so pass `default` explicitly if you still want kubeconform's bundled schemas. For example:
  ```bash
  # Bundled schemas only (equivalent to --no-kubeconform-crds)
  pnbapp template --kubeconform-schema-location default

  # Bundled schemas plus a custom catalog
  pnbapp template \
    --kubeconform-schema-location default \
    --kubeconform-schema-location 'https://example.com/schemas/{{.ResourceKind}}.json'
  ```
- **`--[no-]kubeconform-cache`**: Cache remotely downloaded kubeconform schemas on disk (default: enabled).
- **`--kubeconform-cache-dir`**: Directory for the schema cache (default: `~/.cache/kubeconform`; created automatically when caching is enabled). Used when schema caching is enabled.

## ArgoCD Compatibility and Known Differences

The goal of `pnbapp template` and the `diff` commands is to render the same manifests that
ArgoCD generates for a Helm chart, so changes can be reviewed locally and compared before
syncing. The implementation follows ArgoCD's Helm rendering behaviour closely, but it is
**not a byte-for-byte reimplementation of ArgoCD's manifest generation**. Template output and
diff output may therefore be inconsistent with what ArgoCD renders or with the live objects
ArgoCD tracks in the cluster. Treat the output as a close representation, not an
authoritative source.

Known areas of inconsistency:

### Resource tracking metadata

ArgoCD injects its resource-tracking metadata into managed resources during sync. Depending
on the configured resource tracking method, this is either the
`app.kubernetes.io/instance` label (the default label-based tracking) or the
`argocd.argoproj.io/tracking-id` annotation (annotation-based tracking). `pnbapp template`
and `pnbapp diff` do not add this metadata to their rendered output, so it can appear as a
difference when comparing against objects that ArgoCD has already synced. This is expected;
if it causes a perma-diff, handle it with the application's `ignoreDifferences` configuration.

### Helm test hooks

`pnbapp` always renders charts with `helm template --skip-tests` (in both pnbapp and chart
mode). ArgoCD does **not** pass `--skip-tests` by default; instead, it ignores the Helm hook
types it does not support, which includes test hooks (`helm.sh/hook: test` and
`test-success`). Test resources are therefore usually absent from both outputs, but hook
handling is not identical and charts that use hooks can produce different results. The
`additionalHelmOptions.skipTests` config key does not change this: `template` and `diff`
currently always skip tests.

### Diffs are not live cluster comparisons

`pnbapp diff git` and `pnbapp diff dir` compare rendered manifests from two local or git
sources. They do not query the target cluster and do not compare desired state against live
objects, unlike ArgoCD's diff. Their output therefore cannot show cluster-side changes such as
drift, admission-webhook mutations, defaulted fields, or server-side status. To compare
against the live cluster, use ArgoCD's own diff (for example `argocd app diff`) or
`kubectl diff`.

## Commands

**Note:** Commands tagged as "LEGACY" support older configurations during migration and have a `(LEGACY)` prefix in their short description, so they are clearly marked in `pnbapp --help`. See [Bundle Commands](#bundle-commands) and [Legacy Commands](#legacy-commands) for those groups.

| Command | Description |
| --- | --- |
| [`pnbapp template`](#pnbapp-template) | Performs a helm template on a pnbapp directory and outputs the templated Kubernetes manifests. |
| [`pnbapp app`](#pnbapp-app) | Inspects a pnbapp's resolved Helm chart and container images. |
| [`pnbapp app chart`](#pnbapp-app-chart) | Prints the Chart.yaml of a pnbapp's resolved chart. |
| [`pnbapp app images`](#pnbapp-app-images) | Lists the container images used by a pnbapp and where they are defined. |
| [`pnbapp diff git`](#pnbapp-diff-git) | Compares a pnbapp directory or raw manifest file against a git ref. |
| [`pnbapp diff dir`](#pnbapp-diff-dir) | Compares two pnbapp directories or raw manifest files. |
| [`pnbapp validate`](#pnbapp-validate) | Validates a pnbapp config.yaml. |
| [`pnbapp update`](#pnbapp-update) | Updates a pnbapp's config.yaml and values-base.yaml from a reference source. |
| [`pnbapp schema`](#pnbapp-schema) | Prints the JSON Schema of the pnbapp config.yaml. |
| [`pnbapp version`](#pnbapp-version) | Prints version information. |
| [`pnbapp completion`](#pnbapp-completion) | Outputs shell code for initialising tab completions. |
| [`pnbapp bundle`](#pnbapp-bundle) | Bundles pnbapps into an OCI artifact and manages pulling and applying them. |
| [`pnbapp bundle push`](#pnbapp-bundle-push) | Bundles a directory of pnbapps and pushes it to the configured OCI repo. |
| [`pnbapp bundle pull`](#pnbapp-bundle-pull) | Pulls the latest bundle from the configured OCI repo and applies it. |
| [`pnbapp bundle watch`](#pnbapp-bundle-watch) | Pulls in a loop, watching the repo for new bundle versions. |
| [`pnbapp bundle info`](#pnbapp-bundle-info) | Shows bundle config and current version information. |
| [`pnbapp install`](#pnbapp-install-legacy) | (LEGACY) Performs a helm upgrade --install on a pnbapp directory. |
| [`pnbapp migrate`](#pnbapp-migrate-legacy) | (LEGACY) Migrates a legacy config.sh to a modern config.yaml. |

### `pnbapp template`

Performs a helm template on a pnbapp directory and outputs the templated Kubernetes manifests.

#### Config Keys affecting Helm Template Arguments:
- **`chart`**: Maps to the target Helm chart name or local charts directory path.
- **`repoURL`**: Maps to the remote Helm repository URL. If specified, triggers remote multi-source chart templating; if omitted, un-prefixed charts are assumed to be local.
- **`targetRevision`**: Maps to the Helm `--version` argument (defaults to HEAD).
- **`releaseName`**: Maps to the core Helm release name argument (falls back to an automatically generated name based on the directory path relative to repository root).
- **`destNamespace`**: Maps to the Helm `--namespace` argument (falls back to an automatically generated namespace based on the directory path relative to repository root).
- **`createNamespace`**: If not explicitly set to `false`, a `Namespace` object for the target namespace is prepended to the rendered output via the post-renderer (default: enabled, matching the ArgoCD `CreateNamespace=true` sync option default). Only meaningful when the output is applied directly (e.g. `pnbapp template | kubectl apply -f -`); when deployed via ArgoCD the sync option handles it. `pnbapp template` flags `--[no-]create-namespace` override this key for a single run without editing `config.yaml`.
- **`extraValues`**: Maps to additional `-f <file>` values files passed to Helm.
- **`extrasDir`**: If set to `true`, includes raw Kubernetes manifests inside the `extras/` folder, appending them to the Helm stream via the post-renderer.
- **`x-sops-extras`**: Transition extension. If set to `true` (and global `--sops` is active), enables decryption of encrypted manifests inside the `extras/` folder by appending `--sops-extras` to the post-renderer.

#### Command Flags:
- **`--[no-]colour` / `--[no-]color`**: Enable or disable colorized output using Chroma. Override default terminal and pipe detection.
- **`--debug`**: Enable debug output for the underlying helm template execution.
- **`--[no-]kubeconform`**: Enable or disable validation of the generated YAML output with `kubeconform -strict -ignore-missing-schemas` (default: enabled). By default the bundled schemas and the Datree CRDs catalog are used; see the global `--[no-]kubeconform-crds`, `--kubeconform-schema-location`, and cache flags. When `--filter` is used, validation runs against the filtered output.
- **`--[no-]create-namespace`**: Force namespace creation on (`--create-namespace`) or off (`--no-create-namespace`), overriding the `createNamespace` config key for this run. When neither is given, the config key decides (absent or `true` ⇒ enabled). Use `--no-create-namespace` to drop the generated `Namespace` object for a single run. For `pnbapp install`, use install's own `--[no-]create-namespace` flag.
- **`--filter`**: Render only a subset of generated manifests (see Manifest Filtering below). Filtering runs after the full helm template + post-renderer pipeline, so `extrasDir` manifests are filtered too; matching documents are emitted exactly as helm rendered them (key order, quoting, comments, and indentation are preserved).

#### Manifest Filtering (Conjunctive Normal Form AND/OR)

The `template` subcommand supports a highly composable filtering engine to render only a subset of generated Kubernetes manifests:

- **Comma-separated constraints within a single `--filter` flag act as logical `AND` boundaries**:
  ```bash
  pnbapp template --filter kind=Deployment,label:tier=backend
  ```
  *(Renders manifests that are Deployments **AND** have the label `tier=backend`)*

- **Specifying multiple `--filter` flags acts as a logical `OR` boundary**:
  ```bash
  pnbapp template --filter kind=Deployment,label:tier=backend --filter kind=Service
  ```
  *(Renders manifests that are [Deployments **AND** `tier=backend`] **OR** are [Services])*

- **Constraint Query Syntax**:
  - `kind=<value>`: Filters by resource kind (case-insensitive, e.g. `kind=deployment`).
  - `name=<value>`: Filters by resource metadata name (case-insensitive, e.g. `name=httpbin`).
  - `label:<key>=<value>`: Filters by label key/value pair (e.g. `label:app=backend`).
  - `label:<key>`: Checks for label key existence (e.g. `label:monitoring.coreos.com/scrape`).
  - `annotation:<key>=<value>`: Filters by annotation key/value pair (e.g. `annotation:env=prod`).
  - `annotation:<key>`: Checks for annotation key existence (e.g. `annotation:vault.hashicorp.com/agent-inject`).

  If no manifests match, the output is empty.

#### Examples:

```bash
# All Services rendered by the chart
pnbapp template examples/argocd --filter kind=service
# => 5 x Service

# A single resource by kind AND name
pnbapp template examples/argocd --filter kind=service,name=argocd-server
# => the argocd-server Service only

# All resources carrying a specific label (Deployment, Service, ServiceAccount, RBAC)
pnbapp template examples/argocd --filter label:app.kubernetes.io/name=argocd-dex-server

# All Helm hook resources (key-existence check on the helm.sh/hook annotation)
pnbapp template examples/argocd --filter annotation:helm.sh/hook
# => 4 resources: ServiceAccount, Role, RoleBinding, Job (pre-install hook set)
```

The filtered stream remains plain YAML on stdout, so it can be piped directly, e.g.:

```bash
pnbapp template examples/argocd --filter kind=service | kubectl apply -f -
```

#### Chart Mode (chart development, no pnbapp config required)

```bash
pnbapp template chart PATH -- [HELM ARGS...]
```

Runs a plain `helm template` against a raw chart path — no `config.yaml`/`config.sh` needed. Intended for developing charts while keeping pnbapp's colourized output, `--filter` manifest filtering, and `--kubeconform` validation. The release name defaults to the chart directory's base name.

- **`PATH`** must be a directory containing a `Chart.yaml`.
- **Additional helm arguments must follow the `--` separator** (the `--` is mandatory whenever extra helm args are given). They are appended after pnbapp's defaults, so they can override them (e.g. `--namespace`, `--set`, `-f`, `--name`).
- All pnbapp flags (`--[no-]colour`, `--[no-]kubeconform`, `--filter`, `--debug`) work as usual and belong **before** the `--`.
- stdout carries only the rendered manifests; all diagnostics go to stderr — pipe-safe: `pnbapp template chart ./mychart -- -n dev | kubectl apply -f -`.

```bash
# Render a raw chart with colour + kubeconform validation (defaults)
pnbapp template chart ./mychart

# Pass extra helm args after --
pnbapp template chart ./mychart -- -f values-prod.yaml --set image.tag=dev

# Combine pnbapp flags (before --) with helm args (after --)
pnbapp template chart ./mychart --filter kind=deployment -- -n dev
```

> Note: a pnbapp directory literally named `chart` is ambiguous — refer to it as `./chart` instead.

### `pnbapp app`

Commands that inspect a single pnbapp. Each subcommand takes `PATH`, the path to a pnbapp directory containing `config.yaml` or legacy `config.sh`; `PATH` defaults to the current directory and uses the same directory/config discovery as `pnbapp template`. When a legacy `config.sh` is used, these two commands print a deprecation warning: support for `config.sh` will be dropped in a future release.

| Command | Description |
| --- | --- |
| [`pnbapp app chart`](#pnbapp-app-chart) | Prints the Chart.yaml of a pnbapp's resolved chart. |
| [`pnbapp app images`](#pnbapp-app-images) | Lists the container images used by a pnbapp and where they are defined. |

#### `pnbapp app chart`

```bash
pnbapp app chart PATH
```

Resolves the chart configured by the app's `config.yaml` (or legacy `config.sh`) and prints its original `Chart.yaml` verbatim to stdout. The file is not parsed, reformatted, or validated, so comments, key ordering, and whitespace are preserved exactly. Using `config.sh` prints a deprecation warning; legacy remote chart references such as `repo/chart` and `oci://` references are supported.

Local charts (no `repoURL`) are read directly from the repository's `charts/` directory. Remote charts (HTTP(S) or OCI) are downloaded with `helm pull` and the top-level `Chart.yaml` is extracted verbatim from the chart archive.

```bash
# Print the Chart.yaml of the chart configured by the app in this directory
pnbapp app chart

# Print the Chart.yaml of a specific app
pnbapp app chart apps/prod/myapp

# Save the original Chart.yaml elsewhere
pnbapp app chart apps/prod/myapp > /tmp/Chart.yaml
```

#### `pnbapp app images`

```bash
pnbapp app images PATH
```

Resolves the app's chart from `config.yaml` or legacy `config.sh`, renders it through the same pnbapp template pipeline as `pnbapp template` (values files, SOPS handling, extras/post-renderer, namespace handling, and optional kubeconform validation), and prints a table of every container image used and where it is defined. Use `--no-kubeconform` to skip validation. Using `config.sh` prints a deprecation warning. Images are collected from two places:

1. The chart's `artifacthub.io/images` annotation in `Chart.yaml`.
2. The rendered output: every YAML document is walked recursively for `image: <string>` values.

The default table has `IMAGE` and `SOURCE` columns. `SOURCE` identifies the `Chart.yaml` annotation entry or the rendered Kubernetes resource (kind/name) where the image was found.

`--output` / `-o` selects the output format: `table` (default), `json`, or `yaml`. Structured output uses schema version 1 and includes:

- `app`: app path, absolute path, git repo root, config file path, and config type (`yaml` or `shell`). Paths are relative to the repo root where applicable.
- `chart`: chart name/version from `Chart.yaml`, source type (`http`, `oci`, `local`, or `helm-repo`), repository/reference, and resolved release name/namespace.
- `images`: images grouped by reference, each with structured sources (`chart.yaml` annotation entries or rendered manifest resources, field paths, and container details).
- `warnings` / `errors`: currently empty arrays for successful runs; warnings and errors are still printed to stderr.

```bash
# List images used by the app in the current directory
pnbapp app images

# List images for a specific app
pnbapp app images apps/prod/myapp

# Emit a structured JSON or YAML report
pnbapp app images apps/prod/myapp --output json
pnbapp app images apps/prod/myapp -o yaml
```

### `pnbapp diff git`

Performs a helm template on a pnbapp directory in the current working tree and a helm template on another git branch and diffs the manifests. If a **file** is given instead of a directory, its contents are used verbatim as raw Kubernetes manifests (no helm templating), so large pre-rendered manifests can be helmdiffed just like helm charts/releases — both the working-tree version and the base-ref version of the file.

This is a source-to-source diff: it does not compare against the live cluster (see [Diffs are not live cluster comparisons](#diffs-are-not-live-cluster-comparisons)).

#### Command Flags:
- **`--base`**: Git ref/branch to compare against (default: `main`).
- **`--image-tag`**: Docker image tag to inject when rendering a pnbapp directory.
- **`--[no-]kubeconform`**: Enable or disable validation of the generated YAML outputs with `kubeconform -strict -ignore-missing-schemas` (default: enabled; applies to raw manifest files too). The global schema-location and cache flags apply here as well.
- **`--diff-mode`**: Diff mode to use (`helm-diff` or `diff`, default: `helm-diff`).
- **`--compact`** (`-c`, repeatable): Compact helm-diff output. Repeat the flag (`--compact --compact`, `-c -c`, or `-cc`) for extra compact output.

The output format of both `--diff-mode` options, including compact output, is documented in [Diff output format](#diff-output-format) under `pnbapp diff dir`.

### `pnbapp diff dir`

Performs a helm template on two pnbapp directories and diffs the manifests. Each side may also be a **file** containing raw Kubernetes manifests, in which case its contents are diffed verbatim with no helm templating (directory vs file mixes are allowed).

This is a source-to-source diff: it does not compare against the live cluster (see [Diffs are not live cluster comparisons](#diffs-are-not-live-cluster-comparisons)).

#### Command Flags:
- **`--image-tag`**: Docker image tag to inject when rendering a pnbapp directory.
- **`--[no-]kubeconform`**: Enable or disable validation of the generated YAML outputs with `kubeconform -strict -ignore-missing-schemas` (default: enabled; applies to raw manifest files too). The global schema-location and cache flags apply here as well.
- **`--diff-mode`**: Diff mode to use (`helm-diff` or `diff`, default: `helm-diff`).
- **`--compact`** (`-c`, repeatable): Compact helm-diff output. Repeat the flag (`--compact --compact`, `-c -c`, or `-cc`) for extra compact output.

#### Diff output format

**`--diff-mode helm-diff`** (default) uses pnbapp's built-in helm-diff engine and prints one section per changed resource. Each section starts with a header line of the form:

```
<namespace>, <name>, <Kind> (<apiGroup>) has changed:
```

where the message is `has changed:` (yellow), `has been added:` (green), or `has been removed:` (red) when printed to a terminal. The body is the resource's YAML with unified-diff-style prefixes — lines removed relative to the base start with `-` (red), lines present only in the new version start with `+` (green), and all unchanged lines are shown as-is for context. Example:

```console
default, web, Deployment (apps) has changed:
  apiVersion: apps/v1
  kind: Deployment
  metadata:
    name: web
    namespace: default
  spec:
-   replicas: 2
+   replicas: 3
    template:
      spec:
        containers:
        - env:
-         - name: GREETING
-           value: hello
+         - name: FAREWELL
+           value: goodbye
-         image: panubo/web:1.0.0
+         image: panubo/web:2.0.0
          name: web

default, web-config, ConfigMap (v1) has been removed:
- apiVersion: v1
- data:
-   a: "1"
- kind: ConfigMap
- metadata:
-   name: web-config
-   namespace: default

default, web-svc, Service (v1) has been added:
+ apiVersion: v1
+ kind: Service
+ metadata:
+   name: web-svc
+   namespace: default
+ spec:
+   ports:
+   - port: 8080
```

Secret values are always redacted in helm-diff output (e.g. `password: '-------- # (11 bytes)'`).

**Compact output (`--compact`)** prints only the changed resources, using three lines of context around each change (like `diff -u`). Each hunk is preceded by a `@@ <yaml path> @@` line so changes deep in the object remain understandable. Added objects are printed in full because their body is new. Removed objects keep their full body in compact mode. For example:

```console
default, web, Deployment (apps) has changed:
@@ spec.template.spec.containers[0].env[0].value @@
        containers:
        - env:
          - name: GREETING
-           value: hello
+           value: goodbye
          image: panubo/web:2.0.0
          name: web
```

Pass the flag twice (or use `-cc`) for **extra compact** output: the YAML path and context lines are omitted, so only changed lines are printed, and removed objects are reduced to their `apiVersion`, `kind`, and `metadata` block. Added objects are still printed in full. Extra compact output is intended for embedding diffs in pull-request comments where every line counts.

If the two rendered outputs are identical, nothing is printed.

**`--diff-mode diff`** shells out to `diff -u --color` on the two full rendered outputs, so you get a plain unified diff of the entire manifest files (with hunk headers) instead of per-resource sections.

### `pnbapp validate`

Validates a pnbapp directory. By default it performs three lightweight checks:

1. `config.yaml` has valid structure and required fields.
2. The configured chart exists: `repoURL` + `chart` + `targetRevision` is resolved with `helm show chart`, or `<repo>/charts/<chart>` exists for local charts.
3. The values files (`values-base.yaml`, `values.yaml`, `secrets.yaml`, `extraValues`) and `extras/*.yaml` files (when `extrasDir` is enabled) are syntactically valid YAML.

For full render-time validation, including a chart's `values.schema.json`, use `pnbapp template`.

#### Command Flags:
- **`--config-only`**: Only validate `config.yaml`; skip the chart existence check and YAML file checks. This is fast, offline, and requires no external binaries.

### `pnbapp update`

Updates a pnbapp from a reference source. The reference app is located via the
`x-pnb-ref` extension in the target pnbapp's `config.yaml`: `<ref>/<x-pnb-ref>`
must be a directory containing the upstream copy of the app.

#### Command Flags:
- **`--ref`**: **Required**. Reference source: either a local path to a checked-out reference repository (e.g. `reference-kubernetes`), or a git repository URL (`git@`, `git://`, `ssh://`, `http://`, `https://`). A git URL is cloned into the reference cache (`<user cache dir>/pnbapp/<repo>`; see `--ref-cache`) and that checkout is used as the reference source; an existing cached clone is reused and refreshed (`git fetch` + `git pull --ff-only`) instead of re-cloned. Git authentication uses the host's credentials (SSH keys, credential helpers, ...).
- **`--ref-cache`**: Cache directory for git reference sources. Defaults to the OS user cache directory with a `pnbapp` subdirectory. The user cache dir is OS dependent: on Unix, `$XDG_CACHE_HOME` if non-empty, else `$HOME/.cache` (so `~/.cache/pnbapp`); on macOS, `$HOME/Library/Caches` (so `~/Library/Caches/pnbapp`); on Windows, `%LocalAppData%` (so `%LocalAppData%/pnbapp`). Can also be set via the `PNBAPP_REF_CACHE` environment variable.
- **`<path>`** (positional): Path to a pnbapp directory to update, or its `config.yaml` file. Multiple paths may be given.
- **`-r`** / **`--recursive`**: Treat each `<path>` as a search root and update every pnbapp found beneath it. The search stops descending once a directory containing a `config.yaml` is found, so pnbapp-internal subdirectories (e.g. `extras/`) are never scanned.

Multiple pnbapps are processed independently: an error in one (e.g. an invalid merged `config.yaml`) is reported and the remaining pnbapps are still processed, but the command exits non-zero if any pnbapp fails. Single-pnbapp invocations fail immediately with the detailed error.

Output is one aligned line per pnbapp, with paths relative to the enclosing git repository root (falling back to the current directory outside a repository), followed by a summary line when more than one pnbapp is processed. Example:

```text
apps/cluster1/argocd      ok      up to date
apps/cluster1/prometheus  ok      config.yaml updated, values-base.yaml replaced
apps/cluster1/local-only  skipped no x-pnb-ref found in config.yaml
apps/cluster1/legacy      FAILED  reference app "apps/legacy" not found in reference
```

Pnbapps without an `x-pnb-ref` extension are `skipped` — they are not counted as failures. A summary line is always printed, prefixed with the run outcome:

```text
Success: 4 app(s) — 1 updated, 1 up to date, 1 skipped, 0 failed
FAILED: 4 app(s) — 0 updated, 1 up to date, 0 skipped, 3 failed
```

A failed run exits non-zero.

Two files are updated:
- **`config.yaml`** — deep-merged with `<ref>/<x-pnb-ref>/config.yaml`; on any conflict the reference value takes priority. The merged result is validated (the same config checks as `pnbapp validate --config-only`) before it is written; if it fails validation nothing is written.
- **`values-base.yaml`** — replaced with the reference copy when the reference app has one; otherwise the local copy is kept.

Only files that actually differ are written; per-file outcomes (`updated`, `replaced`, `unchanged`, or `skipped (not in reference)` for `values-base.yaml`) appear in the per-app status line.

#### Examples:

```bash
# Update the pnbapp in the current directory
pnbapp update . --ref ~/panubo/reference-kubernetes

# Update multiple pnbapps
pnbapp update apps/cert-manager apps/prometheus --ref ~/panubo/reference-kubernetes

# Recursively find and update all pnbapps under cluster directories
pnbapp update -r apps/cluster1 apps/cluster2 --ref ~/panubo/reference-kubernetes

# Preview the merged config.yaml without writing anything
pnbapp update . --dryrun --ref ~/panubo/reference-kubernetes

# Use a git repository as the reference source; it is cloned into the
# reference cache (e.g. ~/.cache/pnbapp/reference-kubernetes on Linux,
# or --ref-cache) and refreshed on subsequent runs
pnbapp update -r apps --ref git@github.com:panubo/reference-kubernetes.git
```

### `pnbapp schema`

Prints the JSON Schema for a `config.yaml` to stdout. The schema permits custom `x-*` extension keys and is useful for editor and linter autocomplete and validation.

```bash
pnbapp schema
pnbapp schema | jq .properties.chart
pnbapp schema > config.schema.json
```

### `pnbapp version`

Prints pnbapp build information: version, commit, build date, builder, and the Go runtime version.

```bash
pnbapp version
```

### `pnbapp completion`

Outputs shell code for initialising tab completions. Pass a shell name, or omit it to detect the current login shell. Use `-c` to print the initialisation code itself (without it, the command prints instructions on how to enable completions).

```bash
source <(pnbapp completion bash -c)
source <(pnbapp completion zsh -c)
```

Completions are dynamic: the installed `pnbapp` binary on `PATH` is invoked to generate candidates, so they keep working after upgrades. The Homebrew cask installs bash, zsh and fish completions for you.

## Bundle Commands

### `pnbapp bundle`

Packages a directory of pnbapp directories (plus any raw first-level Kubernetes manifests) into an OCI artifact, optionally encrypting embedded secrets with SOPS, and manages pulling and applying those bundles on an appliance. Uses a `.pnbapp-bundle.yaml` config file (see [Bundle config files](#bundle-config-files) below).

The bundle subcommands additionally require **`oras`** on PATH (validated lazily with clear error messages). **`sops`** and the **helm-secrets plugin** are required together when `encryption` is configured, and are validated only when SOPS processing is needed.

**Tagging:** bundles are tagged with auto-incrementing **integer** tags. On push, the highest existing integer tag is found (ignoring non-integer tags such as `v1.0`/`latest`) and incremented by one. Non-integer tags in the repo are left alone.

### `pnbapp bundle push`

Bundles the pnbapps and raw manifests under `<path>` into an OCI artifact and pushes it to the repo from `.pnbapp-bundle.yaml`.

`<path>` must contain the `.pnbapp-bundle.yaml` config. Every first-level **subdirectory that contains a `config.yaml` or `config.sh`** is treated as a pnbapp and rendered through the full `template` pipeline (SOPS values, extrasDir, post-renderer namespace injection, kubeconform validation); other subdirectories (e.g. a local `charts/` dir) are skipped with a note on stderr. Every first-level `*.yaml`/`*.yml` file is copied verbatim. Hidden entries (including the config file itself) are ignored.

When `encryption.sops` is configured, any `kind: Secret` document in the gathered manifests is encrypted with SOPS (only the `data`/`stringData` fields). `kind: List` objects are rejected.

#### Command Flags:
- **`--config`**: Path to the bundle config file (defaults to `<path>/.pnbapp-bundle.yaml`).
- **`--[no-]kubeconform`**: Validate rendered YAML with `kubeconform` (default: enabled). The global schema-location and cache flags apply here as well.
- **`--allow-unencrypted-secrets`**: Allow pushing a bundle that contains `kind: Secret` manifests while `encryption` is **not** configured. By default this is a hard error to avoid shipping plaintext secrets.

The global **`--dryrun`** flag is supported: instead of pushing, it runs the full render + encrypt pipeline and writes a local `manifests-<tag>.tar.gz` (or untagged `manifests.tar.gz` if the repo is unreachable). Only the push itself is skipped, matching the bash reference.

### `pnbapp bundle pull`

Pulls the latest bundle from the repo and applies it to a destination directory.

Downloads the highest integer tag, decrypts `kind: Secret` documents (when the bundle was encrypted), writes the pulled tag to the version file, and copies the manifests into the destination. Files that were present in the *previous* applied bundle but are absent from this one are **truncated to zero bytes** (rather than deleted) so a Kubernetes manifests directory does not interpret their removal as a resource deletion. The applied file list is recorded in `<dest>/pnbapp-bundle-list.txt`.

#### Command Flags:
- **`--config`**: Path to the bundle config file (defaults to `./.pnbapp-bundle.yaml`).
- **`--dest`**: Destination directory for the manifests (overrides `pull.destDir`).
- **`--version-file`**: File to write the pulled version to (overrides `pull.versionFile`).

### `pnbapp bundle watch`

Pulls once at startup unless the version file already records the latest published tag (in which case the initial pull is skipped, so restarting on an already-current appliance does not re-unbundle), then polls the repository on an interval and pulls whenever a newer integer tag appears. Individual pull failures are logged and retried on the next interval.

#### Command Flags:
- **`--config`**: Path to the bundle config file (defaults to `./.pnbapp-bundle.yaml`).
- **`--dest`**: Destination directory for the manifests (overrides `pull.destDir`).
- **`--version-file`**: File to write the pulled version to (overrides `pull.versionFile`).
- **`--interval`**: Poll interval, e.g. `10s` (overrides `pull.watchInterval`, default `60s`).

### `pnbapp bundle info`

Prints bundle status: the config file path, repo, latest remote tag, current version (from the version file), destination directory, and whether encryption is configured. Warnings for missing paths go to stderr. The **`--config`** flag selects the config file; `<path>` (default `.`) locates the default config file.

## Legacy Commands

### `pnbapp install` (LEGACY)

Performs a `helm upgrade --install` on a pnbapp directory (supporting both legacy and modern config formats).

#### Command Flags:
- **`--image-tag`**: Docker image tag to inject.
- **`--[no-]create-namespace`**: Create the target namespace if it does not exist (default: enabled). Use `--no-create-namespace` to opt out for a single run. `pnbapp template` has its own `--[no-]create-namespace` flag driven by the `createNamespace` config key.
- **`--diff`**: Runs `helm diff upgrade --install` instead of applying the changes.
- **`--reinstall`**: Looks up the currently installed image tag in-cluster using the configured `IMAGE_TAG_PATH` / `x-image-tag-path` and redeploys using that same tag.
- **`--additional-args`**: Custom additional arguments to pass directly to `helm upgrade` (e.g., `--timeout 300s --no-hooks`).
- **`--[no-]server-check`**: Enable or disable target Kubernetes cluster name (`K8S_CONTEXT` / `x-k8s-server`) verification checks (default: enabled).

### `pnbapp migrate` (LEGACY)

Converts a legacy `config.sh` file into a modern, declarative `config.yaml` file within the same directory.

#### Automated Migration Logic:
1. **Chart Extraction**: Splits legacy `<repo>/<chart>` values, extracting the clean chart name. If `CHART_NAME` is empty or omitted, it automatically defaults the chart to the application directory name.
2. **Auto-RepoURL Discovery**: Automatically runs `helm repo list` locally to resolve and map the `<repo>` prefix to its correct remote repository `repoURL` dynamically!
3. **Transition Extensions**: Safely maps legacy environment settings to our standardized `x-` custom migration extension properties:
   - `NAMESPACE_INJECT` $\rightarrow$ `x-inject-namespace`
   - `CONTEXT` / `K8S_CONTEXT` $\rightarrow$ `x-k8s-server`
   - `DOCKER_REGISTRY` $\rightarrow$ `x-docker-registry`
   - `IMAGE_TAG_PATH` $\rightarrow$ `x-image-tag-path`
   - `IMAGE_REPO_NAME` $\rightarrow$ `x-image-repo-name`
4. **Extras & SOPS Analysis**: Inspects local paths: if an `extras/` directory exists, sets `extrasDir: true`. If any YAML files inside `extras/` are SOPS-encrypted, automatically appends `x-sops-extras: true` to preserve decryption during migration!

#### Legacy to Modern Configuration Mapping:

| Legacy `config.sh` Variable | Modern `config.yaml` Property | Notes & Automated Migration Logic |
| :--- | :--- | :--- |
| **`CHART_NAME`** | **`chart`** | **Required**. Splits `<repo>/<chart>` to extract the clean chart name. If empty, defaults to the directory name. |
| **`CHART_VERSION`** | **`targetRevision`** | **Optional**. Transferred directly. |
| **`NAMESPACE`** | **`destNamespace`** | **Optional**. Transferred directly. |
| **`DEPLOYMENT_NAME`** | **`releaseName`** | **Optional**. Transferred directly. |
| **`NAMESPACE_CREATE`** | **`createNamespace`** | **Optional**. `createNamespace` defaults to `true`, so `NAMESPACE_CREATE="true"` (or absent) is dropped during migration; only `NAMESPACE_CREATE="false"` is carried over as `createNamespace: false`. |
| **`NAMESPACE_INJECT`** | **`x-inject-namespace`** | **Extension**. Mapped directly as a boolean flag. |
| **`CONTEXT`** / **`K8S_CONTEXT`** | **`x-k8s-server`** | **Extension**. Transferred directly as a string. |
| **`DOCKER_REGISTRY`** | **`x-docker-registry`** | **Extension**. Transferred directly as a string. |
| **`IMAGE_TAG_PATH`** | **`x-image-tag-path`** | **Extension**. Transferred directly as a string. |
| **`IMAGE_REPO_NAME`** | **`x-image-repo-name`** | **Extension**. Transferred directly as a string. |
| *(Presence of `extras/`)* | **`extrasDir`** | **Automated**. Sets to `true` if an `extras/` directory exists. |
| *(Presence of SOPS)* | **`x-sops-extras`** | **Automated**. Sets to `true` if `extrasDir` is true and any `.yaml` files inside `extras/` are SOPS-encrypted. |

## pnbapp config files

Every pnbapp directory MUST have a config.yaml (or legacy format config.sh) in order to be used. Below is an example config file with all supported options.

```yaml
---
# Required. Name of the chart to deploy
# Either the name of a local chart in the charts/ directory or the chart name in a remote registry
chart: mychart

# Optional. URL of the chart repository
# If the repoURL isn't set we assume the chart is in the git repo in the charts/ directory
# If set the Application will become a multi source Application
repoURL: https://panubo-charts.storage.googleapis.com

# Optional. The target version of the chart
# Defaults to HEAD if not set
targetRevision: 3.29.4

# Optional. Extra values files to pass to helm
# The following files are automatically passed
# values-base.yaml, values.yaml, secrets.yaml
# Extra values take priority over the default ones
# The default and extra values files will be silently ignored if they are missing.
extraValues:
  - values-serviceaccount.yaml

# Optional. If set include the extras/ dir for raw k8s manifests
# It is recommended that extraObjects or extraManifests variables are used if the target helm chart supports them
extrasDir: true

# Optional. The Helm release name
# If unset one will be generated based off the path to the config.yaml file
# eg. mychart-prod (apps/prod/mychart/config.yaml), subdir-mychart-prod (apps/prod/subdir/mychart/config.yaml)
releaseName: myrelease

# Optional. Defaults to true. Disables the `CreateNamespace=true` SyncOption and unsets
# the destination.namespace in the ArgoCD appset, and stops `pnbapp template` from
# prepending a Namespace object to its rendered output.
# `pnbapp template --no-create-namespace` overrides this per run; `pnbapp install`
# ignores it (its own --[no-]create-namespace flag governs helm install).
createNamespace: false

# Optional. Destination namespace name
# If unset one will be generated based off the path to the config.yaml file
# eg. mychart-prod (apps/prod/mychart/config.yaml), subdir-mychart-prod (apps/prod/subdir/mychart/config.yaml)
destNamespace: mynamespace

# Optional. Argo application name (recommend this is left unset)
# If unset one will be generated based off the path to the config.yaml file
appName: my-argocd-app

# Optional. Set to preserve resources if the app is deleted
# This is desirable for charts that create CRDs
preserveResourcesOnDeletion: true

# Optional. List of additional SyncOptions
additionalSyncOptions:
  - ServerSideApply=true # Useful when adding CRDs which can often be very large

# Optional. Disable autoSync
autoSync: false

# Optional. ArgoCD Application ignoreDifferences yaml
# Useful to ignore a perma-diff when when a Helm chart is using a template function such as uuidv4, which generates
# different data every time helm template is invoked.
# See https://argo-cd.readthedocs.io/en/stable/user-guide/diffing/ for more configuration options.
ignoreDifferences:
  - group: core
    kind: ConfigMap
    name: myrelease-configmap
    namespace: mynamespace
    jsonPointers:
      - /data/uuidv4-field
      - /data/unixTimestamp-field

# Optional. Change the destination server
# Should not be used. The destination server is auto discovered via the path to config.yaml file.
destServer: my-other-server

# Optional. Map of labels to apply to the ArgoCD Application
labels:
  argocd.argoproj.io/team: team-a

# Optional. Map of annotations to apply to the ArgoCD Application
annotations:
  argocd.argoproj.io/provision-date: "2025-12-15"

# Optional.
managedNamespaceMetadata:
  labels:
    elbv2.k8s.aws/pod-readiness-gate-inject: enabled
  annotations: {}

# Optional.
additionalHelmOptions:
  skipCrds: true
  # skipTests: true # not currently consumed by template/diff (they always pass --skip-tests)
  # passCredentials: true
  # skipSchemaValidation: true
  # version: v3

# Custom Transition/Migration Extensions
# These are unmapped declarative properties prefixed with x- used during the migration phase
# to support older config configurations.
x-sops-extras: true            # Optional. If set to true, enables SOPS decryption of raw manifests inside the extras/ folder during template operations.
x-inject-namespace: true       # Optional. If set to true, unsets namespace-inject warning and triggers post-renderer namespace injection.
x-k8s-server: "prod-cluster"   # Optional. Target Kubernetes context or server context.
x-docker-registry: "ecr"       # Optional. Target Docker registry (typically "none", "ecr", or "gcr").
x-image-tag-path: "image.tag"  # Optional. Target Docker image tag path (typically "image.tag").
x-image-repo-name: "img-repo"  # Optional. Target Docker image repository name.
```

### Config Schema Validation (IDE Integration)

The repository provides a pre-generated JSON Schema (`schema.json` at the root) matching our modern `config.yaml` layout. You can integrate this schema directly inside your editor to get real-time tooltips, validation, and auto-completion as you type. 

All modern editors **fully support remote schema files over HTTPS** (e.g., from your GitHub raw URL), which is highly recommended as it remains portable and completely avoids relative path calculations regardless of directory depth.

#### 1. Native YAML Language Server (VS Code / Neovim / Helix)
If you are using VS Code (with the Red Hat YAML extension) or any editor configured with the standard YAML Language Server (`yaml-language-server`), simply add one of the following comments to the **very top line** of your local `config.yaml`:

##### Using a Remote HTTPS URL (Recommended)
```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/panubo/pnbapp/main/schema.json
```

##### Using a Local Relative Path
```yaml
# yaml-language-server: $schema=../../../schema.json
```
*(Ensure the relative path points correctly to `schema.json` in your repository root relative to your application folder).*

#### 2. VS Code Workspace Settings
Alternatively, if you prefer not to add comments to every file, you can map the schema globally inside your `.vscode/settings.json`:

```json
{
  "yaml.schemas": {
    "https://raw.githubusercontent.com/panubo/pnbapp/main/schema.json": "**/config.yaml"
  }
}
```
*(You can replace the remote URL with a local path `./schema.json` if preferred).*

#### 3. JetBrains IDEs (IntelliJ / WebStorm / PyCharm)
1. Go to **Settings/Preferences** $\rightarrow$ **Languages & Frameworks** $\rightarrow$ **Schemas and DTDs** $\rightarrow$ **JSON Schema Mappings**.
2. Click **+** (Add new mapping) and name it `pnbapp config`.
3. In **Schema file or URL**, paste either your remote URL (`https://raw.githubusercontent.com/panubo/pnbapp/main/schema.json`) or select the local path to `schema.json` in your project root.
4. Set the **Schema version** to `JSON Schema version draft/2020-12`.
5. Under **File path patterns**, click **+** and add `**/config.yaml`.

### Automatic Naming Generation (`releaseName` & `destNamespace`)

If `releaseName` or `destNamespace` are omitted from `config.yaml`, `pnbapp` automatically generates them based on the directory path of the application relative to the Git repository root using a structured **three-tier system**:

#### Tier 1: Apps-prefixed Layouts
If the application path starts with `apps/` and is at least 3 directories deep:
- Structure: `apps/<cluster>/<appProject>/<optional subdir>/<service>/`
- Generated Name: `<optional subdir>-<service>-<appProject>`

**Examples:**
- `apps/prod/myproject/myservice/` $\rightarrow$ `myservice-myproject` (no subdirectory)
- `apps/prod/myproject/subdir/myservice/` $\rightarrow$ `subdir-myservice-myproject` (with subdirectory)

#### Tier 2: General Layered Layouts
If the path does **not** start with `apps/` but is at least 2 directories deep inside the Git repository (e.g., `values/<cluster>/<service>/`):
- Generated Name: `<service>-<parentdir>`

**Example:**
- `values/mycluster/mytestapp/` $\rightarrow$ `mytestapp-mycluster`

#### Tier 3: Flat Layouts
If the path is only 1 directory deep within the Git repository:
- Generated Name: `<service>` (the directory name itself)

**Example:**
- `mytestapp/` $\rightarrow$ `mytestapp`

This generated name is dynamically registered as the default `releaseName` and `destNamespace`.

### Legacy config files

**Note:** This file format should not be used anymore

The following are the supported variables that can be in a config.sh

```bash
ADDITIONAL_ARGS="" # Additional args to be passed to helm install|template
CHART_NAME="" # The name of the chart to be installed eg panubo/staticsite
CHART_VERSION="" # The Helm chart version to install|template
CONTEXT="" # The Kubernetes context to check before executing a helm install
DEPLOYMENT_NAME="" # The Helm release name
DOCKER_REGISTRY="" # Which docker registry to check when checking the existance of the main image before install
IMAGE_REPO_NAME="" # ??
IMAGE_TAG_PATH="" # The value path to inject the target tag to ie image.tag would result in `--set image.tag=$2`
K8S_CONTEXT="" # The Kubernetes context to check before executing a helm install
NAMESPACE="" # The target namespace for the helm install
NAMESPACE_CREATE="" # Triggers a namespace object to be injected into the helm install|template via a post render hook
NAMESPACE_INJECT="" # Triggers metabase.namespace be added to helm install|template via a post render hook
```

`CHART_REPO` is ignored; legacy remote charts are selected with the `<repo>/<chart>` form of `CHART_NAME` (using a local Helm repository alias). `${CHARTS_ROOT}` and `$CHARTS_ROOT` are expanded in legacy values, including `CHART_NAME`. Local relative chart paths in `CHART_NAME` are resolved from the app directory (the directory containing `config.sh`), not the current working directory.

### Bundle config files

The bundle config file is named `.pnbapp-bundle.yaml`. `bundle push` reads it from the source directory (or `--config`); `bundle pull`/`watch`/`info` read it from the current directory or `--config`. CLI flags override the `pull.*` values.

```yaml
---
repo: 012345678912.dkr.ecr.ap-southeast-2.amazonaws.com/acme/control-bundle

# Omit the whole encryption block to push an unencrypted bundle.
encryption:
  sops:
    kms_key: arn:aws:kms:ap-southeast-2:012345678912:alias/SOPS
    age_keys: []                       # optional age recipients
    encryption_context: Appliance:true,ApplianceName:control

# Optional pull-side defaults (CLI flags override these).
pull:
  destDir: /var/lib/rancher/k3s/server/manifests
  versionFile: /etc/appliance-conf/version
  watchInterval: 60s
```

Notes:
- At least one of `kms_key` or `age_keys` is required when `encryption` is present.
- We use the `encryption` top level key so the file doesn't look like an encrypted sops file (and so `sops.IsSopsFile` won't false-positive on it).
- `pull.watchInterval` is a Go duration string (e.g. `10s`, `1m`).

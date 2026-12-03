# Specifications & Architectural Blueprints

This document holds architectural designs and specifications for implemented and upcoming commands.
Once a feature is implemented, the codebase is the source of truth — specs here are updated or archived.

## Architecture

`pnbapp` is a Go CLI designed to replace shell-based deployment and templating operations for Panubo applications (ArgoCD and Helm based).

It uses:
- `alecthomas/kong` for command line parameter parsing and routing.
- Standard libraries and structured modules under `pkg/` for template rendering and validations.
- A `sys.CommandRunner` interface for all external process execution (helm, sops, kubeconform, git, oras), which makes every command mockable in tests.

## Commands Specification

### 1. `pnbapp template` (IMPLEMENTED — code is source of truth)

Fully implemented: modern + legacy config, SOPS values handling, extrasDir post-renderer
injection, kubeconform validation, chroma colour, CNF manifest filtering.

**Chart Mode (IMPLEMENTED):**
Added `pnbapp template chart PATH -- [HELM ARGS...]` for raw chart development.
- No config.yaml/config.sh required.
- Reuses existing colour, filter, and kubeconform pipeline.
- `--` separator mandatory for extra helm args (enforced by main.go arg-splitting due to kong v1.16 `--` handling limitation).
- Release name defaults to chart directory base name.
- No SOPS or post-renderer logic applied.
See `cmd/template_chart.go` and `cmd/template.go`.

#### Future improvements (NOT IMPLEMENTED — backlog)

- Add a `--recursive` option.
- Add an `--output-dir` option.
- Consider masking secrets in template output without breaking the ability to pipe the
  output directly to `kubectl apply -f -`.

### 2. `pnbapp bundle` (IMPLEMENTED — code is source of truth)

Packages a directory of pnbapp directories (plus any raw first-level Kubernetes manifests)
into an OCI artifact and pushes it to a configured repository, and pulls/extracts it back on
an appliance. Replaces the bash reference implementation in `scripts/applconf`.

**Status:** Implemented 2026-10. See `cmd/bundle.go`, `pkg/bundle/`, and `README.md`.
The detailed design below is retained as reference; the code is authoritative.

#### Config file

`.pnbapp-bundle.yaml` (YAML, not a sops file — the `encryption` top-level key deliberately
keeps it from looking like an encrypted sops file and avoids `sops.IsSopsFile` false positives).

```yaml
repo: 012345678912.dkr.ecr.ap-southeast-2.amazonaws.com/acme/control-bundle

encryption:                      # omit the whole block => unencrypted bundle
  sops:
    kms_key: arn:aws:kms:ap-southeast-2:012345678912:alias/SOPS
    age_keys: []                 # optional age recipients
    encryption_context: Appliance:true,ApplianceName:control

pull:                            # optional; CLI flags override these
  destDir: /var/lib/rancher/k3s/server/manifests
  versionFile: /etc/appliance-conf/version
  watchInterval: 60s
```

- `push` reads `<source-dir>/.pnbapp-bundle.yaml`; `pull`/`watch`/`info` read `.pnbapp-bundle.yaml`
  in CWD or the path given via `--config`.
- **CLI flags always override config values.** `--config <path>` must be supported on all
  four subcommands.
- No `os.Getenv` in `pkg/` — everything via config file or flags (AGENTS rule 2).

#### CLI surface

```
pnbapp bundle push <source-dir> [--no-kubeconform] [--allow-unencrypted-secrets]
pnbapp bundle pull   [--config PATH] [--dest DIR] [--version-file PATH]
pnbapp bundle watch  [--config PATH] [--dest DIR] [--version-file PATH] [--interval DUR]
pnbapp bundle info   [--config PATH] [path]
```

- Global `--dryrun` on `push`: no network; writes `bundle-<tag>.tar.gz` to CWD instead.
- stdout/stderr discipline: all progress/warnings to stderr; only `info` prints structured
  data on stdout (rule 1: clean stdout).

#### Push pipeline

1. **Gather** into a scratch dir with a `manifests/` subdir (temp dir, removed on exit):
   - First-level `*.yaml`/`*.yml` files copied verbatim into `manifests/`.
   - Every first-level **subdirectory that contains a `config.yaml` or `config.sh`** is a pnbapp:
     rendered **in-process** by (other subdirs, e.g. a local `charts/`, are skipped)
     instantiating `TemplateCmd{Path: subDir, Kubeconform: ...}` and calling
     `Run(&Globals{Sops, KubeVersion, Stdout: &buf, Stderr: &errBuf})` — the same pattern the
     `diff` subsystem uses (NOT self-invocation via the binary). Output captured to
     `manifests/<dirname>.yaml`. Kubeconform runs by default (fail fast before pushing);
     `--no-kubeconform` skips it. The helm post-renderer (`_post_renderer`) keeps working
     unchanged since it is a helm subprocess via `os.Executable()`.
2. **Security guard**: if `encryption` is absent/disabled but any gathered manifest contains
   `kind: Secret` → hard error listing affected files, unless `--allow-unencrypted-secrets`.
3. **Encrypt** (only when `encryption.sops` is configured), per file (sorted):
   - If `sops filestatus` reports the file already encrypted → `sops -d -i` first
     (normalises already-encrypted extras).
   - Multi-document files: split into single-doc temp files (padded indices to preserve
     order), process each, re-join in original order (done natively in Go, not via yq).
   - Single docs: `kind: Secret` → `sops --config /dev/null --kms <kms_key>
     [--age <age_keys>] [--encryption-context <ctx>] --encrypted-regex '^(data|stringData)$'
     -e -i <file>` (only `data`/`stringData` are encrypted).
   - `kind: List` → hard error (unsupported, matches bash).
   - Other kinds → skipped.
   - All sops invocations are shelled out via `sys.Runner`.
4. **Push** to OCI registry (shelled out via `sys.Runner`):
   - Latest tag: `oras repo tags <repo>` (one tag per line, unsorted) filtered to
     integer-only tags, max (0 if none).
   - New tag = latest + 1. `oras push --image-spec v1.0 --artifact-type=application/vnd.panubo.pnbapp.bundle <repo>:<tag> .` from the scratch dir.

#### Pull pipeline

1. Latest integer tag via oras; **no tags → error "No tag found"** (version file is
   written only after a tag is resolved).
2. Write tag to `versionFile` (default from config, else required via `--version-file`).
3. `oras pull <repo>:<tag>` into the scratch dir.
4. **Decrypt** each file (mirror of encrypt: multi-doc split, `kind: Secret` →
   `sops --config /dev/null <sops-args> -d -i`, `kind: List` → error, else skip).
5. **Apply** to `destDir` (config `pull.destDir` or `--dest`):
   - Read the previous manifest list from `<dest>/pnbapp-bundle-list.txt`
     (renamed from the bash `applconf-list.txt`; safe to rename, confirmed 2026-10).
   - Files in the old list but not the new bundle → **truncate to 0 bytes** in dest
     (deliberate: an empty file is inert in a k8s manifests dir, whereas a deletion may be
     interpreted as a resource deletion by the controller).
   - Write the new file list to `pnbapp-bundle-list.txt`, then copy all files over.

#### Watch

Pull once at start unless the version file already records the latest tag (skip the initial
pull so restarting on a current appliance does not re-unbundle; failures logged to stderr,
not fatal), then loop: sleep `interval` (config `pull.watchInterval` or `--interval`,
default 60s), re-resolve latest tag, pull if newer than the recorded version. Individual
pull failures are logged and retried next interval (matches bash `|| true` semantics).

#### Info

Prints (to stdout): config file path, repo, latest remote tag, current version (from version
file), dest dir — with warnings to stderr for missing/misconfigured paths.

#### Code layout

```
cmd/bundle.go            — thin kong wiring (BundleCmd group + push/pull/watch/info)
pkg/bundle/config.go     — BundleConfig parse/validate, SOPS arg assembly
pkg/bundle/gather.go     — scratch mgmt, first-level *.yaml copy, per-subdir in-process render
pkg/bundle/sopsx.go      — doc split/join, Secret/List detection, sops CLI encrypt/decrypt
pkg/bundle/oci.go        — ListTags (oras repo tags), Push, Pull via sys.Runner
pkg/bundle/apply.go      — list reconciliation, truncate, copy
pkg/bundle/watch.go      — poll loop (injectable clock/sleeper for tests)
```

All external processes (`sops`, `oras`) run through `sys.Runner`.

#### System dependencies (conditional)

`bundle` additionally requires: **oras** ≥ 1.0.0 (push, pull, and tag listing), and
**sops** plus the helm 'secrets' plugin when `encryption` is configured. Validated together
lazily when SOPS processing is needed, with clear error messages.

#### Testing

- Unit (mock runner + `t.TempDir`): config validation & SOPS arg assembly; gather (file copy,
  per-subdir render assertions); sopsx (multi-doc round-trip ordering, Secret encrypt args,
  List error, unencrypted-secrets guard + bypass); oci (oras tag listing, tag 0, increment);
  apply (truncate only removed, list rewrite); watch (newer/equal/older tag, fake clock).
- E2E (`//go:build integration`, `cmd/e2e_test.go`): push→pull roundtrip using a fake
  `oras` shell shim on PATH simulating a repo with tag files (deterministic, CI-safe).

#### Phasing

1. `pkg/bundle` core (config, gather, sopsx, oci, apply) + unit tests.
2. `cmd/bundle.go`: push/pull/info wiring + `--dryrun`.
3. `watch` + integration e2e shims.
4. Docs: README (replace the three "NOT YET IMPLEMENTED" stubs, finalise
   `.pnbapp-bundle.yaml` example, document conditional system deps, drop the old
   encryption TODO), regenerate `CLI_REFERENCE.md`.

#### Future improvements (explicitly out of scope for v1)

- `tagPrefix` config (e.g. `dev-42` tags) to avoid integer-tag collisions between bundles
  sharing a registry.
- Multiple source dirs / `--exclude` patterns on push.
- Native Go OCI client (oras-go / go-containerregistry) to drop the oras system dep.

### 3. `pnbapp app` command group (PARTIALLY IMPLEMENTED)

A top-level group, `pnbapp app <subcommand> [path]`, for commands that inspect or modify a
single pnbapp. Each command takes the path to a pnbapp directory containing `config.yaml` or
legacy `config.sh` (default: the current directory), using the same path/config discovery as
`pnbapp template`, and resolves the chart configured by that app. When `config.sh` is used,
the implemented app commands print a deprecation warning that support for `config.sh` will be
dropped in a future release.

Currently implemented commands:

- `pnbapp app chart PATH` (IMPLEMENTED) — prints the resolved chart's original `Chart.yaml`
  verbatim. Local charts are read directly from disk; remote charts are downloaded with
  `helm pull` and the top-level `Chart.yaml` is extracted verbatim from the archive. Legacy
  `config.sh` apps are supported, including remote chart references such as `repo/chart`
  (using a local Helm repository alias) and `oci://` references.
- `pnbapp app images PATH` (IMPLEMENTED) — prints a table of the container images used by the
  app and where they are defined. Images are collected from the chart's
  `artifacthub.io/images` annotation and by rendering the app through the same pnbapp
  template pipeline as `pnbapp template` (values files, SOPS, extras/post-renderer,
  namespace handling, and optional kubeconform validation), then recursively walking every
  YAML document for `image: <string>` values. Legacy `config.sh` apps are supported.
  `--output table|json|yaml` selects the output format. Structured output uses schema
  version 1 and reports app/repo/config metadata, chart metadata and source details,
  release name/namespace, images grouped by reference with structured sources, and empty
  warnings/errors arrays for successful runs.

See `cmd/app.go`, `cmd/app_images_output.go`, `pkg/chart/`, and
`ChartSource.ReadChartYAML`; the code is the source of truth.

Planned subcommands (config.yaml-oriented):
- `pnbapp app autosync <enable|disable> PATH` — adds or removes `autosync: false` from the
  target pnbapp's `config.yaml` (replaces the earlier standalone `pnbapp autosync` idea), e.g.:

  ```bash
  pnbapp app autosync disable apps/mycluster/myapps/myapp
  ```

TODO: Consider moving `pnbapp validate` under this group as well, since it also operates on a
single pnbapp's `config.yaml` — i.e. `pnbapp app validate PATH`. Any future single-app commands
that inspect or mutate `config.yaml` should land under this group.

### 4. `pnbapp config` (NOT IMPLEMENTED — design placeholder)

A new `pnbapp config` subcommand to modify the local (per-user) configuration of pnbapp —
tool-level settings that are separate from any pnbapp's `config.yaml`.

Motivation: `pnbapp update` (IMPLEMENTED) needs a reference source to update pnbapps
against; that reference source will live in this local config and be configured via
`pnbapp config`.

NOTE: the initial `pnbapp update` implementation takes the reference source as an explicit
`--ref` flag instead. Moving that setting into the local config (so users can stop passing
`--ref` every time) is the outstanding motivation for this subcommand.

### 5. `pnbapp update` git reference source — future improvements (NOT IMPLEMENTED)

Current state (feature branch `feat/update-git-ref`): `--ref` accepts a local path or a git
URL. Git URLs are cloned (or refreshed: `git fetch --prune` + `git pull --ff-only`) into a
cached checkout at `<user cache dir>/pnbapp/<repo>` (override: `--ref-cache` /
`PNBAPP_REF_CACHE`) and the cached working tree is read directly as the reference source.
Git authentication uses the host's credentials. See `pkg/gitref/` and `cmd/update.go`.

Planned improvements, in rough order of interest:

1. **Process-independent working tree.** Read the reference source from a checkout that is
   independent of the cached clone's HEAD/working tree, e.g. use the cached clone as a bare
   (or shared) source and materialise the reference via `git worktree add`
   (`--detach <resolved ref>`). This decouples `update` runs from the state of the cached
   clone (dirty tree, checked-out branch, concurrent use) and is the natural building block
   for the git-ref selection below.
2. **Git ref selection.** Support updating against a specific ref instead of always the
   default branch: an explicit branch/tag/SHA, and pattern-based resolution such as "the
   latest tag or branch matching a pattern" (e.g. update to the latest `release-*` tag).
   Likely a `--git-ref`-style flag on `pnbapp update` (naming TBD) plus config in step 3.
3. **Host-local config file.** Persist `ref`, the cache directory, and the git branch/ref
   selection in a per-user config file (`~/.config/pnbapp/config.yaml`, or the OS-dependent
   app config location), settable via `pnbapp config` (see section 4). CLI flags must keep
   overriding config values.
4. **Operator-specific markers.** `x-pnb-ref` is Panubo-specific; operators who maintain
   their own reference repository should be able to use their own marker, e.g. `x-acme-ref`
   when Acme maintains the reference. So instead of a fixed extension, allow configuring
   the marker (default `x-pnb-ref`) — e.g. a flag on `pnbapp update` and/or the host-local
   config from step 3 — and have the update logic resolve the reference app via whatever
   marker is configured.
5. **Multiple update sources / update channels (TBD).** Consider supporting several named
   reference sources per host ("update channels") that a pnbapp can be pinned to. This may
   not be needed — revisit only if a real use case appears.

### 6. `pnbapp extract crds` (NOT IMPLEMENTED — design placeholder)

Fetch and output the CRDs found in a Helm release. The command name and exact output format
are still to be defined; capture the use case before implementing.

### 7. `pnbapp diff` improvements (PARTIALLY IMPLEMENTED — backlog)

#### Secret handling

- Consider adding a `--[no-]show-secrets` option to the diff commands.
- Consider how to mask secrets in non-helm-diff diff modes.

#### Compact helm-diff output (IMPLEMENTED — code is source of truth)

The `diff git` and `diff dir` commands now accept a repeatable `--compact`/`-c` flag:

- One occurrence (`--compact`, `-c`) prints three lines of context around each change
  and a `@@ <yaml path> @@` header per hunk, so deeply nested changes remain
  understandable without printing the whole object. Added objects are printed in full;
  removed objects keep their body in this mode.
- Two occurrences (`--compact --compact`, `-c -c`, `-cc`) select extra compact output:
  only changed lines are printed, without hierarchy paths or context, and removed
  objects are reduced to `apiVersion`, `kind`, and `metadata` because the deleted body
  is usually not useful in a PR comment. Added objects are still printed in full.
- Kong supports the repeated and bundled forms natively via `type:"counter"`; no custom
  argument parsing is needed.

Further possible refinements (not implemented):

- Decide whether extra compact additions should also be reduced to identity metadata.
- Consider an explicit flag for the context line count instead of the fixed three lines.
- Consider rendering YAML ancestor lines (rather than a dotted path) for hierarchy
  context, if the inline path syntax proves unclear in practice.

### 8. `config.yaml` documentation notes (TODO)

- Document that most `config.yaml` items relate to the ArgoCD install.
- Document that options which do not directly affect the ArgoCD install should be prefixed
  with `x-`.

### 9. ArgoCD rendering differences (KNOWN — documented in README)

`pnbapp template` and the `diff` commands aim to reproduce ArgoCD's Helm rendering, but they
are not byte-for-byte identical to ArgoCD's manifest generation. The user-facing behaviour is
documented under "ArgoCD Compatibility and Known Differences" in `README.md`; keep that
section in sync when the rendering pipeline changes. Known inconsistencies:

- **Resource tracking metadata.** ArgoCD adds tracking metadata during sync — the
  `app.kubernetes.io/instance` label (default label-based tracking) or the
  `argocd.argoproj.io/tracking-id` annotation (annotation-based tracking), depending on the
  ArgoCD resource tracking method. pnbapp's template and diff output does not include it.
  Possible future work: an opt-in flag to inject tracking metadata into rendered output.
- **Helm tests and hooks.** pnbapp always passes `--skip-tests` when building `helm template`
  arguments (`pkg/helm/helm.go`, `cmd/template_chart.go`). ArgoCD does not pass it by default,
  but ignores unsupported Helm hooks, including test hooks. The `additionalHelmOptions.skipTests`
  config key exists in the schema but is not consumed by template argument building, and the
  helm-diff parser (`cmd/diff.go` calls `manifest.Parse` without excluded hooks) does not filter
  hooks. Possible future work: honour `skipTests` and/or explicitly exclude ArgoCD-unsupported
  hooks from template/diff output.
- **Diffs are source-to-source, not live cluster comparisons.** `pnbapp diff git` and
  `pnbapp diff dir` compare rendered manifests from local/git sources; they do not query the
  target cluster or compare desired state against live objects as ArgoCD does. Cluster-side
  drift, admission mutations, defaulted fields, and status are therefore out of scope.
  Possible future work: an optional live-cluster diff mode (or documented guidance to use
  `argocd app diff` / `kubectl diff`).

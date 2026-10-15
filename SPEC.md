# Specifications & Architectural Blueprints

This document holds architectural designs and specifications for implemented and upcoming commands.
Once a feature is implemented, the codebase is the source of truth — specs here are updated or archived.

## Architecture

`pnbapp` is a Go CLI designed to replace shell-based deployment and templating operations for Panubo applications (ArgoCD and Helm based).

It uses:
- `alecthomas/kong` for command line parameter parsing and routing.
- Standard libraries and structured modules under `pkg/` for template rendering and validations.
- A `sys.CommandRunner` interface for all external process execution (helm, sops, kubeconform, git, oras, crane/skopeo), which makes every command mockable in tests.

## Commands Specification

### 1. `pnbapp template` (IMPLEMENTED — code is source of truth)

Fully implemented: modern + legacy config, SOPS values handling, extrasDir post-renderer
injection, kubeconform validation, chroma colour, CNF manifest filtering.
See `cmd/template.go`, `pkg/helm`, `pkg/filter`, and `README.md`.

### 2. `pnbapp bundle` (IMPLEMENTED — code is source of truth)

Packages a directory of pnbapp directories (plus any raw first-level Kubernetes manifests)
into an OCI artifact and pushes it to a configured repository, and pulls/extracts it back on
an appliance. Replaces the bash reference implementation in `scripts/applconf`.

**Status:** Implemented 2026-10. See `cmd/bundle.go`, `pkg/bundle/`, and `README.md`.
The detailed design below is retained as reference; the code is authoritative. Skopeo tag
listing is parsed natively in Go (no `jq`).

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
  watchInterval: 10s
```

- `push` reads `<source-dir>/.pnbapp-bundle.yaml`; `pull`/`watch`/`info` read `.pnbapp-bundle.yaml`
  in CWD or the path given via `--config`.
- **CLI flags always override config values.** `--config <path>` must be supported on all
  four subcommands.
- No `os.Getenv` in `pkg/` — everything via config file or flags (AGENTS rule 2).

#### CLI surface

```
pnbapp bundle push <source-dir> [--image-tag TAG] [--no-kubeconform] [--allow-unencrypted-secrets]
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
     instantiating `TemplateCmd{Path: subDir, ImageTag: ..., Kubeconform: ...}` and calling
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
   - Latest tag: `crane ls <repo>` (plain one-tag-per-line output) filtered to integer-only
     tags, natural-sorted, max (0 if none). Fallback: `skopeo list-tags --json docker://<repo>`
     whose `"Tags"` array is parsed natively in Go with `encoding/json` — **no `jq`**.
     Neither present → error instructing to install `crane` or `skopeo`.
   - New tag = latest + 1. `oras push --image-spec v1.0 --artifact-type=application/vnd.panubo.pnbapp.bundle <repo>:<tag> .` from the scratch dir.

#### Pull pipeline

1. Latest integer tag via crane/skopeo; **no tags → error "No tag found"** (version file is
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

Pull once at start (failures logged to stderr, not fatal), then loop: sleep `interval`
(config `pull.watchInterval` or `--interval`, default 10s), re-resolve latest tag, pull if
newer than the version file. Individual pull failures are logged and retried next interval
(matches bash `|| true` semantics).

#### Info

Prints (to stdout): config file path, repo, latest remote tag, current version (from version
file), dest dir — with warnings to stderr for missing/misconfigured paths.

#### Code layout

```
cmd/bundle.go            — thin kong wiring (BundleCmd group + push/pull/watch/info)
pkg/bundle/config.go     — BundleConfig parse/validate, SOPS arg assembly
pkg/bundle/gather.go     — scratch mgmt, first-level *.yaml copy, per-subdir in-process render
pkg/bundle/sopsx.go      — doc split/join, Secret/List detection, sops CLI encrypt/decrypt
pkg/bundle/oci.go        — ListTags (crane→skopeo fallback), Push, Pull via sys.Runner
pkg/bundle/apply.go      — list reconciliation, truncate, copy
pkg/bundle/watch.go      — poll loop (injectable clock/sleeper for tests)
```

All external processes (`sops`, `oras`, `crane`, `skopeo`) run through `sys.Runner`.

#### System dependencies (conditional)

`bundle` additionally requires: **oras** ≥ 1.0.0, and either **crane** or **skopeo**
(skopeo output is parsed in Go, no `jq` needed), and **sops** when `encryption` is
configured. Validated
lazily at command start with clear error messages.

#### Testing

- Unit (mock runner + `t.TempDir`): config validation & SOPS arg assembly; gather (file copy,
  per-subdir render assertions); sopsx (multi-doc round-trip ordering, Secret encrypt args,
  List error, unencrypted-secrets guard + bypass); oci (crane/skopeo/none, tag 0, increment);
  apply (truncate only removed, list rewrite); watch (newer/equal/older tag, fake clock).
- E2E (`//go:build integration`, `cmd/e2e_test.go`): push→pull roundtrip using fake
  `oras`/`crane` shell shims on PATH simulating a repo with tag files (deterministic, CI-safe).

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
- Native Go OCI client (oras-go / go-containerregistry) to drop the oras/crane system deps.

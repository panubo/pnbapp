# Panubo Application

CLI tool for managing Kubernetes applications with Helm and ArgoCD.

### System Dependencies
- **Helm v3** (Required)
- **Kubeconform** (Required, used to validate generated Kubernetes manifests using `-strict -skip-missing-schemas` validation)
- **SOPS** (Optional, required if decrypting raw secrets inside `extras/` using `x-sops-extras: true` and `--sops`)

**IMPORTANT:** Only Helm v3 is supported. Additional work will be required to support post render hooks under Helm v4.

## Global Flags

These options are supported across all subcommands:
- **`--dryrun`**: Show what would be done without actually doing it.
- **`--verbose` / `-v`**: Enable verbose output (prints executed shell commands prefixed with their duration, e.g. `[ran in 678ms]`).
- **`--kube-version`**: Target Kubernetes version (default: `1.34`, env: `TARGET_K8S_VERSION`).
- **`--[no-]sops`**: Enable or disable SOPS decryption of secrets (default: enabled, env: `SOPS`).

## Commands

**Note:** Commands tagged as "LEGACY" are expected to be removed in a future version. They are intended to support old functionality until systems are fully migrated

### `pnbapp template`

Performs a helm template on a pnbapp directory and outputs the templated Kubernetes manifests.

#### Config Keys affecting Helm Template Arguments:
- **`chart`**: Maps to the target Helm chart name or local charts directory path.
- **`repoURL`**: Maps to the remote Helm repository URL. If specified, triggers remote multi-source chart templating; if omitted, un-prefixed charts are assumed to be local.
- **`targetRevision`**: Maps to the Helm `--version` argument (defaults to HEAD).
- **`releaseName`**: Maps to the core Helm release name argument (falls back to an automatically generated name based on the directory path relative to repository root).
- **`destNamespace`**: Maps to the Helm `--namespace` argument (falls back to an automatically generated namespace based on the directory path relative to repository root).
- **`extraValues`**: Maps to additional `-f <file>` values files passed to Helm.
- **`extrasDir`**: If set to `true`, includes raw Kubernetes manifests inside the `extras/` folder, appending them to the Helm stream via the post-renderer.
- **`x-sops-extras`**: Transition extension. If set to `true` (and global `--sops` is active), enables decryption of encrypted manifests inside the `extras/` folder by appending `--sops-extras` to the post-renderer.

#### Command Flags:
- **`--[no-]colour` / `--[no-]color`**: Enable or disable colorized output using Chroma. Override default terminal and pipe detection.
- **`--debug`**: Enable debug output for the underlying helm template execution.
- **`--[no-]kubeconform`**: Enable or disable validation of the generated YAML output with `kubeconform -strict -skip-missing-schemas` (default: enabled). When `--filter` is used, validation runs against the filtered output.
- **`--filter`**: Render only a subset of generated manifests (see Manifest Filtering below). Filtering runs after the full helm template + post-renderer pipeline, so `extrasDir` manifests are filtered too; matching documents are emitted exactly as helm rendered them (key order, quoting, comments, and indentation are preserved).

TODO: Add --recursive
TODO: Add --output-dir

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

### `pnbapp diff git`

Perform a helm template on a pnbapp directory in the current working tree and a helm template on another git branch and diffs the manifests.

#### Command Flags:
- **`--base`**: Git ref/branch to compare against (default: `main`).
- **`--image-tag`**: Docker image tag to inject.
- **`--[no-]kubeconform`**: Enable or disable validation of the generated YAML outputs with `kubeconform -strict -skip-missing-schemas` (default: enabled).
- **`--diff-mode`**: Diff mode to use (`helm-diff` or `diff`, default: `helm-diff`).

TODO: add helm-diff diff output format
TODO: support diffing raw Kubernetes manifest files as well as helm templates in both the diff commands (so we can helmdiff large kubernetes manifests in a similar way to how we diff helm charts/releases)
TODO: consider adding a `--[no-]show-secrets` option to the diff commands
TODO: consider how to mask secrets in non-helmdiff diff modes
TODO: consider masking secrets in template output (without breaking the ability to pipe the template output directly to `kubectl apply -f -`)

### `pnbapp diff dir`

Performs a helm template on two pnbapp directories and diffs the manifests.

#### Command Flags:
- **`--image-tag`**: Docker image tag to inject.
- **`--[no-]kubeconform`**: Enable or disable validation of the generated YAML outputs with `kubeconform -strict -skip-missing-schemas` (default: enabled).
- **`--diff-mode`**: Diff mode to use (`helm-diff` or `diff`, default: `helm-diff`).

### `pnbapp install`

Performs a `helm upgrade --install` on a pnbapp directory (supporting both legacy and modern config formats).

#### Command Flags:
- **`--image-tag`**: Docker image tag to inject.
- **`--[no-]create-namespace`**: Create the target namespace if it does not exist (default: enabled). Disabled during `--diff`.
- **`--diff`**: Runs `helm diff upgrade --install` instead of applying the changes.
- **`--reinstall`**: Looks up the currently installed image tag in-cluster using the configured `IMAGE_TAG_PATH` / `x-image-tag-path` and redeploys using that same tag.
- **`--additional-args`**: Custom additional arguments to pass directly to `helm upgrade` (e.g., `--timeout 300s --no-hooks`). Ignored during `--diff`.
- **`--[no-]server-check`**: Enable or disable target Kubernetes cluster name (`K8S_CONTEXT` / `x-k8s-server`) verification checks (default: enabled).

### `pnbapp validate`

Validates a pnbapp config.yaml against the json schema.

### `pnbapp autosync enabled|disabled` (NOT YET IMPLEMENTED)

Adds or removes `autosync: false` from a pnbapp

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
| **`CHART_REPO`** | **`repoURL`** | **Optional**. Used directly if specified; otherwise, automatically looked up locally via `helm repo list` using the `<repo>` prefix of `CHART_NAME`. |
| **`CHART_VERSION`** | **`targetRevision`** | **Optional**. Transferred directly. |
| **`NAMESPACE`** | **`destNamespace`** | **Optional**. Transferred directly. |
| **`DEPLOYMENT_NAME`** | **`releaseName`** | **Optional**. Transferred directly. |
| **`NAMESPACE_CREATE`** | **`createNamespace`** | **Optional**. Mapped directly as a boolean (`true`/`false`). |
| **`NAMESPACE_INJECT`** | **`x-inject-namespace`** | **Extension**. Mapped directly as a boolean flag. |
| **`CONTEXT`** / **`K8S_CONTEXT`** | **`x-k8s-server`** | **Extension**. Transferred directly as a string. |
| **`DOCKER_REGISTRY`** | **`x-docker-registry`** | **Extension**. Transferred directly as a string. |
| **`IMAGE_TAG_PATH`** | **`x-image-tag-path`** | **Extension**. Transferred directly as a string. |
| **`IMAGE_REPO_NAME`** | **`x-image-repo-name`** | **Extension**. Transferred directly as a string. |
| *(Presence of `extras/`)* | **`extrasDir`** | **Automated**. Sets to `true` if an `extras/` directory exists. |
| *(Presence of SOPS)* | **`x-sops-extras`** | **Automated**. Sets to `true` if `extrasDir` is true and any `.yaml` files inside `extras/` are SOPS-encrypted. |

### `pnbapp update` (NOT YET IMPLEMENTED)

Compares pnbapps with a reference source and updates the config.yaml and any X-base.yaml files.

### `pnbapp bundle push` (NOT YET IMPLEMENTED)

Bundles a directory of pnbapp directoires (plus any raw kubernetes manifests) into a OCI artifact and pushes to a configured repo.

Uses a `.pnbapp-bundle.yaml` as a config.

### `pnbapp bundle pull` (NOT YET IMPLEMENTED)

Pulls and extracts a pnbapp bundle to a target directory.

TODO: ERROR if encryption is disabled by there are k8s secrets in the bundle (allow bypass with cli arg)

### `pnbapp bundle watch` (NOT YET IMPLEMENTED)

Watches a pnbapp bundle OCI repository for updates and the triggers a bundle pull.

### `pnbapp extract crds` (NOT YET IMPLEMENTED)

Fetches and outputs an CRDs found in a Helm release.

## pnbapp config files

Every pnbapp directory MUST have a config.yaml (or legacy format config.sh) in order to be used. Below is an example config file with all supported options.

TODO: document that most items are related to ArgoCD install, any options that don't directly effect the ArgoCD install should be prefixed with x-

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

# Optional. Disables the `CreateNamespace=true` SyncOption and unsets the destination.namespace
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
  # skipTests: true # or false
  # passCredentials: true
  # skipSchemaValidation: true
  # version: v3

# Custom Transition/Migration Extensions
# These are unmapped declarative properties prefixed with x- used specifically during the migration phase
# to support older config configurations and will be deprecated in the future.
x-sops-extras: true            # Optional. If set to true, enables SOPS decryption of raw manifests inside the extras/ folder during template operations (Not supported by ArgoCD).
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
CHART_REPO="" # The URL of the helm repo (NEVER ACTUALLY IMPLEMENTED)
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

### Bundle config files

(Format not yet finalised)

```yaml
---
repo: 012345678912.dkr.ecr.ap-southeast-2.amazonaws.com/acme/control-bundle

encryption:
  sops:
    kms_key: arn:aws:kms:ap-southeast-2:012345678912:alias/SOPS
    encryption_context: Appliance:true,ApplianceName:control
```

Note: we use the `encryption` top level key so the file doesn't look like an ecnrypted sops file

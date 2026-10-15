//go:build integration

// End-to-end tests for the pnbapp CLI. These build the real binary and run it
// against a temporary git repository with fake helm/kubeconform shell shims,
// exercising the real post-renderer subprocess (the only component that is
// otherwise only ever executed by real helm in production).
//
// Run with: make test-e2e (or: go test -tags integration ./cmd/)

package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const fakeHelmShim = `#!/bin/sh
# Skip global flags that helm accepts before the subcommand, e.g.
#   helm --namespace foo template ...
while [ $# -gt 0 ]; do
  case "$1" in
  --namespace)
    shift 2
    ;;
  -*)
    shift
    ;;
  *)
    break
    ;;
  esac
done
cmd="$1"
shift
case "$cmd" in
version)
  echo 'version.BuildInfo{Version:"v3.19.5"}'
  ;;
plugin)
  printf 'secrets\t4.6.5\n'
  ;;
template)
  post=""
  postargs=""
  while [ $# -gt 0 ]; do
    case "$1" in
    --post-renderer)
      post="$2"
      shift 2
      ;;
    --post-renderer-args)
      # Real helm appends the value of each --post-renderer-args occurrence
      # to the post-renderer command line.
      postargs="$postargs $2"
      shift 2
      ;;
    *)
      shift
      ;;
    esac
  done
  manifest="apiVersion: v1
kind: ConfigMap
metadata:
  name: e2e-config"
  if [ -n "$post" ]; then
    # Mirror real helm behaviour: pipe rendered output into the post-renderer.
    printf '%s\n' "$manifest" | "$post" $postargs
  else
    printf '%s\n' "$manifest"
  fi
  ;;
*)
  echo "fake helm: unhandled command: $cmd" >&2
  exit 1
  ;;
esac
`

const fakeKubeconformShim = `#!/bin/sh
cat > /dev/null
printf '{"resources":[],"summary":{"valid":0,"invalid":0,"errors":0,"skipped":0}}\n'
`

func mustRun(t *testing.T, dir string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v failed: %v\n%s", name, args, err, out)
	}
}

// TestE2E_Template_PostRenderer builds the pnbapp binary and runs
// `pnbapp template` against a real (temporary) git repository, with fake
// helm/kubeconform shims on PATH. It asserts that the post-renderer subprocess
// was invoked by helm and injected the namespace into the rendered manifest.
func TestE2E_Template_PostRenderer(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "prod", "e2e-app")
	// Local chart referenced by the config (chartsDir/mychart must exist).
	if err := os.MkdirAll(filepath.Join(repoDir, "charts", "mychart"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appDir, 0700); err != nil {
		t.Fatal(err)
	}
	config := "chart: mychart\ndestNamespace: e2e-ns\nx-inject-namespace: true\n"
	if err := os.WriteFile(filepath.Join(appDir, "config.yaml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}

	// Real git repository (pnbapp shells out to git rev-parse).
	mustRun(t, repoDir, "git", "init", "-q")
	mustRun(t, repoDir, "git", "config", "user.email", "e2e@example.com")
	mustRun(t, repoDir, "git", "config", "user.name", "e2e")
	mustRun(t, repoDir, "git", "add", "-A")
	mustRun(t, repoDir, "git", "commit", "-q", "-m", "init")

	// Fake external tools on PATH.
	binDir := t.TempDir()
	for name, content := range map[string]string{
		"helm":        fakeHelmShim,
		"kubeconform": fakeKubeconformShim,
	} {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}

	// Build the real binary from the module root (one level above cmd/).
	moduleRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(t.TempDir(), "pnbapp")
	build := exec.Command("go", "build", "-o", binPath, ".")
	build.Dir = moduleRoot
	build.Env = os.Environ()
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	// Run the real CLI.
	run := exec.Command(binPath, "template", appDir)
	run.Dir = repoDir
	run.Env = append(os.Environ(), "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var stdout, stderr strings.Builder
	run.Stdout = &stdout
	run.Stderr = &stderr
	if err := run.Run(); err != nil {
		t.Fatalf("pnbapp template failed: %v\nstdout:\n%s\nstderr:\n%s",
			err, stdout.String(), stderr.String())
	}

	output := stdout.String()
	// The helm shim's manifest passed through the post-renderer...
	if !strings.Contains(output, "name: e2e-config") {
		t.Errorf("expected rendered ConfigMap in output, got:\n%s", output)
	}
	// ...with the namespace injected by the REAL post-renderer subprocess.
	if !strings.Contains(output, "namespace: e2e-ns") {
		t.Errorf("expected namespace injection by post-renderer, got:\n%s", output)
	}
	// stdout must stay clean of debug noise (users pipe it to kubectl).
	for _, noise := range []string{"[ran in", "panic", "WARNING"} {
		if strings.Contains(output, noise) {
			t.Errorf("unexpected %q noise on stdout, got:\n%s", noise, output)
		}
	}
}

// --- bundle e2e shims ---------------------------------------------------------
//
// A directory-backed fake OCI registry: `oras push` copies the artifact
// contents into $FAKE_REGISTRY/<ref>/ and `oras pull` copies them back out.
// This makes the push -> pull roundtrip deterministic and CI-safe.

const fakeCraneShim = `#!/bin/sh
# crane ls <repo>
if [ "$1" = "ls" ]; then
  cat "${FAKE_REGISTRY}/tags.txt" 2>/dev/null
fi
exit 0
`

const fakeOrasShim = `#!/bin/sh
cmd="$1"
shift
case "$cmd" in
push)
  # oras push --image-spec v1.0 --artifact-type=<type> <ref> <srcdir>
  ref=""; src=""
  while [ $# -gt 0 ]; do
    case "$1" in
    --image-spec) shift 2 ;;
    --artifact-type=*) shift ;;
    *) if [ -z "$ref" ]; then ref="$1"; else src="$1"; fi; shift ;;
    esac
  done
  regdir="$FAKE_REGISTRY/$(printf '%s' "$ref" | tr '/:' '__')"
  mkdir -p "$regdir"
  cp -R "$src"/. "$regdir"/
  # Record the integer tag (crane ls emits bare tags, not repo:tag refs).
  echo "${ref##*:}" >> "$FAKE_REGISTRY/tags.txt"
  ;;
pull)
  # oras pull <ref> -o <outdir>
  ref="$1"; shift
  out=""
  while [ $# -gt 0 ]; do
    case "$1" in
    -o) out="$2"; shift 2 ;;
    *) shift ;;
    esac
  done
  regdir="$FAKE_REGISTRY/$(printf '%s' "$ref" | tr '/:' '__')"
  mkdir -p "$out"
  cp -R "$regdir"/. "$out"/
  ;;
*)
  echo "fake oras: unhandled command: $cmd" >&2
  exit 1
  ;;
esac
exit 0
`

// TestE2E_Bundle_PushPullRoundtrip builds the real binary and runs
// `pnbapp bundle push` then `pnbapp bundle pull` against a fake
// directory-backed OCI registry (fake oras/crane shims) and a real git
// repository (fake helm/kubeconform shims). It asserts the pushed bundle is
// pulled back and applied to the destination, and that the version file is
// written.
func TestE2E_Bundle_PushPullRoundtrip(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	repoDir := t.TempDir()
	bundleSrc := filepath.Join(repoDir, "bundle-src")
	appDir := filepath.Join(bundleSrc, "e2e-app")

	// Local chart referenced by the app config.
	if err := os.MkdirAll(filepath.Join(repoDir, "charts", "mychart"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(appDir, "config.yaml"),
		[]byte("chart: mychart\ndestNamespace: e2e-ns\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}

	// A first-level raw manifest that must be copied verbatim.
	// #nosec G306 -- test fixture
	_ = os.WriteFile(
		filepath.Join(bundleSrc, "raw.yaml"),
		[]byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: raw-cm\n"), 0o600,
	)

	// Unencrypted bundle config (no secrets in the fixtures).
	// #nosec G306 -- test fixture
	_ = os.WriteFile(
		filepath.Join(bundleSrc, ".pnbapp-bundle.yaml"),
		[]byte("repo: example.local/acme/bundle\n"), 0o600,
	)

	// Real git repository (pnbapp shells out to git rev-parse when rendering).
	mustRun(t, repoDir, "git", "init", "-q")
	mustRun(t, repoDir, "git", "config", "user.email", "e2e@example.com")
	mustRun(t, repoDir, "git", "config", "user.name", "e2e")
	mustRun(t, repoDir, "git", "add", "-A")
	mustRun(t, repoDir, "git", "commit", "-q", "-m", "init")

	// Fake external tools on PATH + a fake registry directory.
	binDir := t.TempDir()
	registry := t.TempDir()
	for name, content := range map[string]string{
		"helm":        fakeHelmShim,
		"kubeconform": fakeKubeconformShim,
		"crane":       fakeCraneShim,
		"oras":        fakeOrasShim,
	} {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Build the real binary from the module root (one level above cmd/).
	moduleRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(t.TempDir(), "pnbapp")
	build := exec.Command("go", "build", "-o", binPath, ".")
	build.Dir = moduleRoot
	build.Env = os.Environ()
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	env := append(
		os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_REGISTRY="+registry,
	)

	// --- push ---
	push := exec.Command(binPath, "bundle", "push", bundleSrc)
	push.Dir = repoDir
	push.Env = env
	var pushStdout, pushStderr strings.Builder
	push.Stdout = &pushStdout
	push.Stderr = &pushStderr
	if err := push.Run(); err != nil {
		t.Fatalf("bundle push failed: %v\nstdout:\n%s\nstderr:\n%s",
			err, pushStdout.String(), pushStderr.String())
	}
	// Push must not leak progress noise to stdout.
	if strings.TrimSpace(pushStdout.String()) != "" {
		t.Errorf("expected clean stdout from push, got:\n%s", pushStdout.String())
	}

	// The fake registry must now hold tag 1 with both manifests.
	regTag1 := filepath.Join(registry, "example.local_acme_bundle_1", "manifests")
	for _, name := range []string{"e2e-app.yaml", "raw.yaml"} {
		if _, err := os.Stat(filepath.Join(regTag1, name)); err != nil {
			t.Fatalf("expected %s in pushed artifact: %v", name, err)
		}
	}

	// --- pull ---
	dest := filepath.Join(t.TempDir(), "dest")
	versionFile := filepath.Join(t.TempDir(), "VERSION")
	pull := exec.Command(
		binPath, "bundle", "pull",
		"--config", filepath.Join(bundleSrc, ".pnbapp-bundle.yaml"),
		"--dest", dest,
		"--version-file", versionFile,
	)
	pull.Dir = repoDir
	pull.Env = env
	var pullStdout, pullStderr strings.Builder
	pull.Stdout = &pullStdout
	pull.Stderr = &pullStderr
	if err := pull.Run(); err != nil {
		t.Fatalf("bundle pull failed: %v\nstdout:\n%s\nstderr:\n%s",
			err, pullStdout.String(), pullStderr.String())
	}

	// The applied bundle must contain both manifests.
	raw, err := os.ReadFile(filepath.Join(dest, "raw.yaml"))
	if err != nil {
		t.Fatalf("applied raw.yaml missing: %v", err)
	}
	if !strings.Contains(string(raw), "name: raw-cm") {
		t.Errorf("applied raw.yaml unexpected: %q", string(raw))
	}
	rendered, err := os.ReadFile(filepath.Join(dest, "e2e-app.yaml"))
	if err != nil {
		t.Fatalf("applied e2e-app.yaml missing: %v", err)
	}
	if !strings.Contains(string(rendered), "name: e2e-config") {
		t.Errorf("applied e2e-app.yaml unexpected: %q", string(rendered))
	}

	// The version file records the pulled tag.
	// #nosec G304 -- test fixture
	vdata, err := os.ReadFile(versionFile)
	if err != nil {
		t.Fatalf("version file missing: %v", err)
	}
	if strings.TrimSpace(string(vdata)) != "1" {
		t.Errorf("version file = %q, want 1", string(vdata))
	}

	// The destination list file records the applied manifest names.
	// #nosec G304 -- test fixture
	list, err := os.ReadFile(filepath.Join(dest, "pnbapp-bundle-list.txt"))
	if err != nil {
		t.Fatalf("bundle list missing: %v", err)
	}
	if !strings.Contains(string(list), "e2e-app.yaml") ||
		!strings.Contains(string(list), "raw.yaml") {
		t.Errorf("bundle list unexpected: %q", string(list))
	}
}

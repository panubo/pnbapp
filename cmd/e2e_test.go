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

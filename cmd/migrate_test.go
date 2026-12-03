package cmd

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

// TestMigrateCmdHelp verifies the long-form help text is present and covers
// the documented prerequisites and usage examples.
func TestMigrateCmdHelp(t *testing.T) {
	help := (&MigrateCmd{}).Help()
	if help == "" {
		t.Fatal("expected non-empty help text")
	}
	for _, want := range []string{
		"Description:",
		"config.sh",
		"config.yaml",
		"Prerequisites:",
		"helm",
		"Examples:",
		"pnbapp migrate",
		"Next steps:",
		"pnbapp validate",
		"pnbapp diff git",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help text missing %q", want)
		}
	}
}

const helmRepoListJSON = `[{"name":"panubo","url":"https://panubo-charts.storage.googleapis.com"}]`

// newMigrateEnv writes a legacy config.sh into a fresh temp dir and
// registers the helm repo list handler.
func newMigrateEnv(t *testing.T, shContent string) string {
	t.Helper()
	tempDir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(tempDir, "config.sh"),
		[]byte(shContent),
		0600,
	); err != nil {
		t.Fatal(err)
	}
	r := testutil.NewStubRunner(t).
		On("helm", func(...string) ([]byte, error) {
			return []byte(helmRepoListJSON), nil
		}, "repo", "list")
	r.On("git", func(...string) ([]byte, error) {
		return []byte(tempDir), nil
	}, "rev-parse", "--show-toplevel")
	return tempDir
}

func TestMigrateCmdRun_Success(t *testing.T) {
	tempDir := newMigrateEnv(t, `
NAMESPACE="my-namespace"
DEPLOYMENT_NAME="my-release"
CHART_VERSION="1.2.3"
CHART_NAME="panubo/staticsite"
NAMESPACE_CREATE="true"
NAMESPACE_INJECT="true"
K8S_CONTEXT="prod-cluster"
DOCKER_REGISTRY="registry.com"
IMAGE_TAG_PATH="some-path"
IMAGE_REPO_NAME="img-repo"
`)

	// Create mock extras directory with a sops file
	extrasDir := filepath.Join(tempDir, "extras")
	if err := os.MkdirAll(extrasDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(extrasDir, "secret.yaml"), []byte("sops:\n  version: 1\n"), 0600,
	); err != nil {
		t.Fatal(err)
	}

	var stderrBuf bytes.Buffer
	cmd := &MigrateCmd{Path: tempDir}
	globals := &Globals{Stderr: &stderrBuf}

	if err := cmd.Run(globals); err != nil {
		t.Fatalf("unexpected migration error: %v", err)
	}

	// Verify the post-migration suggestion points at `pnbapp diff git`
	if !strings.Contains(stderrBuf.String(), "pnbapp diff git "+tempDir) {
		t.Errorf(
			"expected post-migration `pnbapp diff git` suggestion, got: %q",
			stderrBuf.String(),
		)
	}

	// Verify config.yaml was written correctly and contains all mapped values
	yamlPath := filepath.Join(tempDir, "config.yaml")
	if _, err := os.Stat(yamlPath); err != nil {
		t.Fatal("expected config.yaml to be created, but was missing")
	}

	// #nosec G304 -- yamlPath is controlled and cleaned safely inside the test suite
	data, err := os.ReadFile(filepath.Clean(yamlPath))
	if err != nil {
		t.Fatalf("failed to read migrated config.yaml: %v", err)
	}

	yamlStr := string(data)

	expectedProperties := []string{
		"chart: staticsite",
		"repoURL: https://panubo-charts.storage.googleapis.com",
		"targetRevision: 1.2.3",
		"destNamespace: my-namespace",
		"releaseName: my-release",
		"extrasDir: true",
		"x-sops-extras: true",
		"x-inject-namespace: true",
		"x-k8s-server: prod-cluster",
		"x-docker-registry: registry.com",
		"x-image-tag-path: some-path",
		"x-image-repo-name: img-repo",
	}

	for _, expected := range expectedProperties {
		if !strings.Contains(yamlStr, expected) {
			t.Errorf("expected config.yaml to contain %q, got:\n%s", expected, yamlStr)
		}
	}

	// NAMESPACE_CREATE="true" is the modern default and must be dropped
	if strings.Contains(yamlStr, "createNamespace") {
		t.Errorf(
			"expected createNamespace to be omitted (it is true by default), got:\n%s",
			yamlStr,
		)
	}
}

func TestMigrateCmdRun_CreateNamespaceFalse(t *testing.T) {
	tempDir := newMigrateEnv(t, `
NAMESPACE="my-namespace"
CHART_NAME="panubo/staticsite"
NAMESPACE_CREATE="false"
`)

	cmd := &MigrateCmd{Path: tempDir}
	if err := cmd.Run(&Globals{Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected migration error: %v", err)
	}

	// #nosec G304 -- yamlPath is controlled and cleaned safely inside the test suite
	data, err := os.ReadFile(filepath.Clean(filepath.Join(tempDir, "config.yaml")))
	if err != nil {
		t.Fatalf("failed to read migrated config.yaml: %v", err)
	}

	yamlStr := string(data)
	if !strings.Contains(yamlStr, "createNamespace: false") {
		t.Errorf("expected createNamespace: false to be carried over, got:\n%s", yamlStr)
	}
}

func TestMigrateCmdRun_DryRun(t *testing.T) {
	tempDir := newMigrateEnv(t, `
NAMESPACE="my-namespace"
DEPLOYMENT_NAME="my-release"
`)

	var stderrBuf bytes.Buffer
	cmd := &MigrateCmd{Path: tempDir}
	globals := &Globals{DryRun: true, Stderr: &stderrBuf}

	if err := cmd.Run(globals); err != nil {
		t.Fatalf("unexpected migration error in dry-run mode: %v", err)
	}

	// Verify config.yaml was NOT created on disk!
	yamlPath := filepath.Join(tempDir, "config.yaml")
	if _, err := os.Stat(yamlPath); err == nil {
		t.Fatal("expected config.yaml to NOT be created under dry-run mode, but it was found")
	}

	output := stderrBuf.String()

	// Verify dry-run output contains warning trace and correct mapped keys
	if !strings.Contains(output, "+ [Dryrun] Source legacy config.sh") {
		t.Errorf("expected dry-run source config header, got: %q", output)
	}
	if !strings.Contains(output, "DEPLOYMENT_NAME=\"my-release\"") {
		t.Errorf("expected dry-run output to contain legacy config content, got: %q", output)
	}
	if !strings.Contains(output, "+ [Dryrun] Would write modern config.yaml") {
		t.Errorf("expected dry-run logging header, got: %q", output)
	}

	expectedProperties := []string{
		"chart:",
		filepath.Base(tempDir),
		"destNamespace: my-namespace",
		"releaseName: my-release",
	}

	for _, expected := range expectedProperties {
		if !strings.Contains(output, expected) {
			t.Errorf("expected dry-run output to contain %q, got:\n%s", expected, output)
		}
	}

	// Absent NAMESPACE_CREATE must stay absent (createNamespace defaults to true)
	if strings.Contains(output, "createNamespace") {
		t.Errorf(
			"expected createNamespace to be omitted when NAMESPACE_CREATE is absent, got:\n%s",
			output,
		)
	}
}

func TestMigrateCmdRun_MissingConfig(t *testing.T) {
	tempDir := t.TempDir()

	cmd := &MigrateCmd{Path: tempDir}
	err := cmd.Run(&Globals{Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected error when no config.sh exists, got nil")
	}
}

package cmd

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/pkg/sys"
)

func TestMigrateCmdRun_Success(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "helm" && len(args) >= 2 && args[0] == "repo" && args[1] == "list" {
				return []byte(
					`[{"name":"panubo","url":"https://panubo-charts.storage.googleapis.com"}]`,
				), nil
			}
			return nil, nil
		},
	}

	tempDir := t.TempDir()

	// Write config.sh legacy format
	shContent := []byte(`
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
	_ = os.WriteFile(filepath.Join(tempDir, "config.sh"), shContent, 0600)

	// Create mock extras directory with a sops file
	extrasDir := filepath.Join(tempDir, "extras")
	_ = os.MkdirAll(extrasDir, 0700)
	_ = os.WriteFile(filepath.Join(extrasDir, "secret.yaml"), []byte("sops:\n  version: 1\n"), 0600)

	cmd := &MigrateCmd{
		Path: tempDir,
	}
	globals := &Globals{}

	err := cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected migration error: %v", err)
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
		"createNamespace: true",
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
}

func TestMigrateCmdRun_DryRun(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "helm" && len(args) >= 2 && args[0] == "repo" && args[1] == "list" {
				return []byte(
					`[{"name":"panubo","url":"https://panubo-charts.storage.googleapis.com"}]`,
				), nil
			}
			return nil, nil
		},
	}

	tempDir := t.TempDir()

	// Write config.sh legacy format
	shContent := []byte(`
NAMESPACE="my-namespace"
DEPLOYMENT_NAME="my-release"
`)
	_ = os.WriteFile(filepath.Join(tempDir, "config.sh"), shContent, 0600)

	// Redirect stderr to capture the dryrun yaml dump
	old := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w

	cmd := &MigrateCmd{
		Path: tempDir,
	}
	globals := &Globals{
		DryRun: true,
	}

	err := cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected migration error in dry-run mode: %v", err)
	}

	_ = w.Close()
	os.Stderr = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

	// Verify config.yaml was NOT created on disk!
	yamlPath := filepath.Join(tempDir, "config.yaml")
	if _, err := os.Stat(yamlPath); err == nil {
		t.Fatal("expected config.yaml to NOT be created under dry-run mode, but it was found")
	}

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
}

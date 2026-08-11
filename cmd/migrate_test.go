package cmd

import (
	"context"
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
DOCKER_IMAGE="img-name"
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
		"x-docker-image: img-name",
	}

	for _, expected := range expectedProperties {
		if !strings.Contains(yamlStr, expected) {
			t.Errorf("expected config.yaml to contain %q, got:\n%s", expected, yamlStr)
		}
	}
}

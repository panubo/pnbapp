package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/pkg/sys"
)

func TestParseLegacyConfig(t *testing.T) {
	shData := `
# This is a comment
export NAMESPACE="my-namespace"
DEPLOYMENT_NAME='my-deployment'
CHART_VERSION="1.5.0" # Grafana v11.6.1, Note: contains a bug
CHART_NAME="my-chart"
NAMESPACE_CREATE="true"
NAMESPACE_INJECT=false
`

	cfg, err := ParseLegacyConfig(strings.NewReader(shData))
	if err != nil {
		t.Fatalf("failed to parse legacy config: %v", err)
	}

	if cfg.Namespace != "my-namespace" {
		t.Errorf("expected Namespace 'my-namespace', got %q", cfg.Namespace)
	}
	if cfg.DeploymentName != "my-deployment" {
		t.Errorf("expected DeploymentName 'my-deployment', got %q", cfg.DeploymentName)
	}
	if cfg.ChartVersion != "1.5.0" {
		t.Errorf("expected ChartVersion '1.5.0', got %q", cfg.ChartVersion)
	}
	if cfg.ChartName != "my-chart" {
		t.Errorf("expected ChartName 'my-chart', got %q", cfg.ChartName)
	}
	if cfg.NamespaceCreate != "true" {
		t.Errorf("expected NamespaceCreate 'true', got %q", cfg.NamespaceCreate)
	}
	if cfg.NamespaceInject != "false" {
		t.Errorf("expected NamespaceInject 'false', got %q", cfg.NamespaceInject)
	}
}

func TestParseShellValue(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{`"8.14.0" # Grafana v11.6.1, Note: the 8.14.x contains a bug`, `8.14.0`},
		{`'8.14.0' # inline single quote comment`, `8.14.0`},
		{`8.14.0 # plain inline comment`, `8.14.0`},
		{
			`"https://example.com/#anchor" # comment with hash inside quotes`,
			`https://example.com/#anchor`,
		},
		{`'https://example.com/#anchor' # single quotes variant`, `https://example.com/#anchor`},
		{`"plain value"`, `plain value`},
		{`'plain value'`, `plain value`},
		{`plain_value`, `plain value`}, // Note: plain_value trimmed stays plain_value
		{`""`, ``},
		{`# purely a comment line`, ``},
	}

	for _, tt := range tests {
		got := ParseShellValue(tt.input)
		// Special override for "plain_value" due to trim spacing
		if tt.input == "plain_value" {
			tt.expected = "plain_value"
		}
		if got != tt.expected {
			t.Errorf("ParseShellValue(%q) = %q; expected %q", tt.input, got, tt.expected)
		}
	}
}

type MockCommandRunner struct {
	RunFunc func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func (m *MockCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if m.RunFunc != nil {
		return m.RunFunc(ctx, name, args...)
	}
	return nil, nil
}

func (m *MockCommandRunner) RunStream(
	ctx context.Context,
	stdout, stderr io.Writer,
	stdin io.Reader,
	name string,
	args ...string,
) error {
	return nil
}

func TestParseLegacyConfigFile_ChartsRoot(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	tempDir := t.TempDir()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "git" && len(args) >= 4 && args[2] == "rev-parse" &&
				args[3] == "--show-toplevel" {
				return []byte(tempDir), nil
			}
			return nil, nil
		},
	}

	appDir := filepath.Join(tempDir, "apps", "prod", "my-app")
	err := os.MkdirAll(appDir, 0700)
	if err != nil {
		t.Fatalf("failed to create app dir: %v", err)
	}

	shPath := filepath.Join(appDir, "config.sh")
	shContent := []byte(`
CHART_NAME="${CHARTS_ROOT}/my-app-chart"
NAMESPACE="$CHARTS_ROOT/ns"
`)
	err = os.WriteFile(shPath, shContent, 0600)
	if err != nil {
		t.Fatalf("failed to write config.sh: %v", err)
	}

	cfg, err := ParseLegacyConfigFile(shPath)
	if err != nil {
		t.Fatalf("unexpected error parsing legacy config file: %v", err)
	}

	expectedChartsRoot := filepath.Join(tempDir, "charts")
	expectedChartName := filepath.Join(expectedChartsRoot, "my-app-chart")
	expectedNamespace := filepath.Join(expectedChartsRoot, "ns")

	if cfg.ChartName != expectedChartName {
		t.Errorf("expected ChartName %q, got %q", expectedChartName, cfg.ChartName)
	}
	if cfg.Namespace != expectedNamespace {
		t.Errorf("expected Namespace %q, got %q", expectedNamespace, cfg.Namespace)
	}
}

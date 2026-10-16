package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

func TestParseLegacyConfig(t *testing.T) {
	t.Parallel()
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
		{`plain_value`, `plain_value`},
		{`""`, ``},
		{`# purely a comment line`, ``},
	}

	for _, tt := range tests {
		t.Run(strings.ReplaceAll(tt.input, " ", "_"), func(t *testing.T) {
			t.Parallel()
			if got := ParseShellValue(tt.input); got != tt.expected {
				t.Errorf("ParseShellValue(%q) = %q; expected %q", tt.input, got, tt.expected)
			}
		})
	}
}

func TestParseLegacyConfigFile_ChartsRoot(t *testing.T) {
	tempDir := t.TempDir()

	testutil.NewStubRunner(t).
		On("git", func(...string) ([]byte, error) { return []byte(tempDir), nil },
			"rev-parse", "--show-toplevel")

	appDir := filepath.Join(tempDir, "apps", "prod", "my-app")
	if err := os.MkdirAll(appDir, 0700); err != nil {
		t.Fatalf("failed to create app dir: %v", err)
	}

	shPath := filepath.Join(appDir, "config.sh")
	shContent := []byte(`
CHART_NAME="${CHARTS_ROOT}/my-app-chart"
NAMESPACE="$CHARTS_ROOT/ns"
`)
	if err := os.WriteFile(shPath, shContent, 0600); err != nil {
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

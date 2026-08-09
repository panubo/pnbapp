package config

import (
	"strings"
	"testing"
)

func TestParseLegacyConfig(t *testing.T) {
	shData := `
# This is a comment
export NAMESPACE="my-namespace"
DEPLOYMENT_NAME='my-deployment'
CHART_VERSION=1.5.0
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

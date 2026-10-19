package app

import (
	"strings"
	"testing"
)

func TestReadValidConfig(t *testing.T) {
	yamlData := `
chart: mychart
repoURL: https://panubo-charts.storage.googleapis.com
targetRevision: 3.29.4
extraValues:
  - values-serviceaccount.yaml
extrasDir: true
releaseName: myrelease
createNamespace: false
destNamespace: mynamespace
appName: my-argocd-app
preserveResourcesOnDeletion: true
additionalSyncOptions:
  - ServerSideApply=true
autoSync: false
ignoreDifferences:
  - group: core
    kind: ConfigMap
    name: myrelease-configmap
    namespace: mynamespace
    jsonPointers:
      - /data/uuidv4-field
      - /data/unixTimestamp-field
destServer: my-other-server
labels:
  argocd.argoproj.io/team: team-a
annotations:
  argocd.argoproj.io/provision-date: "2025-12-15"
managedNamespaceMetadata:
  labels:
    elbv2.k8s.aws/pod-readiness-gate-inject: enabled
additionalHelmOptions:
  skipCrds: true
`

	cfg, err := Read(strings.NewReader(yamlData))
	if err != nil {
		t.Fatalf("failed to read valid config: %v", err)
	}

	// Validate fields
	if cfg.Chart != "mychart" {
		t.Errorf("expected Chart 'mychart', got %q", cfg.Chart)
	}
	if cfg.RepoURL != "https://panubo-charts.storage.googleapis.com" {
		t.Errorf(
			"expected RepoURL 'https://panubo-charts.storage.googleapis.com', got %q",
			cfg.RepoURL,
		)
	}
	if cfg.TargetRevision != "3.29.4" {
		t.Errorf("expected TargetRevision '3.29.4', got %q", cfg.TargetRevision)
	}
	if len(cfg.ExtraValues) != 1 || cfg.ExtraValues[0] != "values-serviceaccount.yaml" {
		t.Errorf("unexpected ExtraValues: %v", cfg.ExtraValues)
	}
	if cfg.ExtrasDir == nil || !*cfg.ExtrasDir {
		t.Errorf("expected ExtrasDir to be true")
	}
	if cfg.ReleaseName != "myrelease" {
		t.Errorf("expected ReleaseName 'myrelease', got %q", cfg.ReleaseName)
	}
	if cfg.CreateNamespace == nil || *cfg.CreateNamespace {
		t.Errorf("expected CreateNamespace to be false")
	}
	if cfg.DestNamespace != "mynamespace" {
		t.Errorf("expected DestNamespace 'mynamespace', got %q", cfg.DestNamespace)
	}
	if cfg.AppName != "my-argocd-app" {
		t.Errorf("expected AppName 'my-argocd-app', got %q", cfg.AppName)
	}
	if cfg.PreserveResourcesOnDeletion == nil || !*cfg.PreserveResourcesOnDeletion {
		t.Errorf("expected PreserveResourcesOnDeletion to be true")
	}
	if len(cfg.AdditionalSyncOptions) != 1 ||
		cfg.AdditionalSyncOptions[0] != "ServerSideApply=true" {
		t.Errorf("unexpected AdditionalSyncOptions: %v", cfg.AdditionalSyncOptions)
	}
	if cfg.AutoSync == nil || *cfg.AutoSync {
		t.Errorf("expected AutoSync to be false")
	}

	if len(cfg.IgnoreDifferences) != 1 {
		t.Fatalf("expected 1 ignoreDifference, got %d", len(cfg.IgnoreDifferences))
	}
	id := cfg.IgnoreDifferences[0]
	if id.Group != "core" || id.Kind != "ConfigMap" || id.Name != "myrelease-configmap" ||
		id.Namespace != "mynamespace" {
		t.Errorf("unexpected ignoreDifference fields: %+v", id)
	}
	if len(id.JSONPointers) != 2 || id.JSONPointers[0] != "/data/uuidv4-field" {
		t.Errorf("unexpected JSONPointers: %v", id.JSONPointers)
	}

	if cfg.DestServer != "my-other-server" {
		t.Errorf("expected DestServer 'my-other-server', got %q", cfg.DestServer)
	}
	if cfg.Labels["argocd.argoproj.io/team"] != "team-a" {
		t.Errorf("expected label team-a, got %q", cfg.Labels["argocd.argoproj.io/team"])
	}
	if cfg.Annotations["argocd.argoproj.io/provision-date"] != "2025-12-15" {
		t.Errorf(
			"expected annotation provision-date, got %q",
			cfg.Annotations["argocd.argoproj.io/provision-date"],
		)
	}

	if cfg.ManagedNamespaceMetadata == nil ||
		cfg.ManagedNamespaceMetadata.Labels["elbv2.k8s.aws/pod-readiness-gate-inject"] != "enabled" {
		t.Errorf("unexpected ManagedNamespaceMetadata: %+v", cfg.ManagedNamespaceMetadata)
	}

	if cfg.AdditionalHelmOptions == nil || cfg.AdditionalHelmOptions.SkipCrds == nil ||
		!*cfg.AdditionalHelmOptions.SkipCrds {
		t.Errorf("unexpected AdditionalHelmOptions: %+v", cfg.AdditionalHelmOptions)
	}

	// Validate semantics
	if err := cfg.Validate(); err != nil {
		t.Errorf("validation failed: %v", err)
	}
}

func TestReadInvalidConfigMissingChart(t *testing.T) {
	yamlData := `
repoURL: https://panubo-charts.storage.googleapis.com
`
	cfg, err := Read(strings.NewReader(yamlData))
	if err != nil {
		t.Fatalf("reading should succeed even if semantically invalid: %v", err)
	}

	err = cfg.Validate()
	if err == nil {
		t.Fatal("validation should have failed due to missing required 'chart' field")
	}
	if !strings.Contains(err.Error(), "'chart' field is required") {
		t.Errorf("unexpected validation error: %v", err)
	}
}

func TestReadConfigStrictFields(t *testing.T) {
	yamlData := `
chart: mychart
invalidField: true
`
	_, err := Read(strings.NewReader(yamlData))
	if err == nil {
		t.Fatal("expected decoder error due to unknown field 'invalidField'")
	}
}

func TestReadConfigExtensions(t *testing.T) {
	yamlData := `
chart: mychart
x-custom-key: "hello"
x-another: 42
`
	cfg, err := Read(strings.NewReader(yamlData))
	if err != nil {
		t.Fatalf("unexpected error decoding with custom x- extensions: %v", err)
	}

	if cfg.Extensions == nil {
		t.Fatal("expected Extensions map to be populated")
	}

	if cfg.Extensions["x-custom-key"] != "hello" {
		t.Errorf(
			"expected Extensions['x-custom-key'] to be 'hello', got %v",
			cfg.Extensions["x-custom-key"],
		)
	}

	if cfg.Extensions["x-another"] != 42 {
		t.Errorf("expected Extensions['x-another'] to be 42, got %v", cfg.Extensions["x-another"])
	}
}

func TestCreateNamespaceEnabled(t *testing.T) {
	truthy := true
	falsy := false

	cases := []struct {
		name     string
		cfg      *Config
		expected bool
	}{
		{"absent key defaults to enabled", &Config{}, true},
		{"explicit true is enabled", &Config{CreateNamespace: &truthy}, true},
		{"explicit false is disabled", &Config{CreateNamespace: &falsy}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.CreateNamespaceEnabled(); got != tc.expected {
				t.Errorf("CreateNamespaceEnabled() = %v, want %v", got, tc.expected)
			}
		})
	}
}

package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

// TestValidateCmdHelp verifies the long-form help text is present and covers
// the documented prerequisites and usage examples.
func TestValidateCmdHelp(t *testing.T) {
	help := (&ValidateCmd{}).Help()
	if help == "" {
		t.Fatal("expected non-empty help text")
	}
	for _, want := range []string{
		"Description:",
		"Prerequisites:",
		"Examples:",
		"pnbapp validate",
		"--config-only",
		"valid YAML",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help text missing %q", want)
		}
	}
}

// writeValidateConfig writes a config.yaml into dir and returns its path.
func writeValidateConfig(t *testing.T, dir, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("failed to create app dir: %v", err)
	}
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write config.yaml: %v", err)
	}
	return path
}

// helmVersionStub returns a helm version handler reporting a supported v3.
func helmVersionStub(...string) ([]byte, error) {
	return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
}

// helmShowChartStub returns a helm show-chart handler reporting success.
func helmShowChartStub(...string) ([]byte, error) {
	return []byte("name: mychart\nversion: 1.2.3\n"), nil
}

func TestValidateCmdRun_DirWithConfig(t *testing.T) {
	tempDir := t.TempDir()
	writeValidateConfig(t, tempDir, "chart: test-chart\n")

	var stdoutBuf bytes.Buffer
	cmd := &ValidateCmd{Path: tempDir, ConfigOnly: true}
	globals := &Globals{Verbose: true, Stdout: &stdoutBuf}

	if err := cmd.Run(globals); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output := stdoutBuf.String()
	expectedFile := filepath.Join(tempDir, "config.yaml")
	if !strings.Contains(output, "Reading and validating configuration file") ||
		!strings.Contains(output, expectedFile) {
		t.Errorf("expected verbose output, got: %q", output)
	}
	if !strings.Contains(output, "is valid") {
		t.Errorf("expected validation success message, got: %q", output)
	}
}

func TestValidateCmdRun_DirectFile(t *testing.T) {
	tempDir := t.TempDir()

	configPath := filepath.Join(tempDir, "my-custom-config.yaml")
	configContent := []byte("chart: test-chart\n")
	if err := os.WriteFile(configPath, configContent, 0o600); err != nil {
		t.Fatalf("failed to write test config.yaml: %v", err)
	}

	var stdoutBuf bytes.Buffer
	cmd := &ValidateCmd{Path: configPath, ConfigOnly: true}
	globals := &Globals{Stdout: &stdoutBuf}

	if err := cmd.Run(globals); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(stdoutBuf.String(), "is valid") {
		t.Errorf("expected validation success message, got: %q", stdoutBuf.String())
	}
}

func TestValidateCmdRun_ConfigOnlySkipsExternalTools(t *testing.T) {
	runner := testutil.NewStubRunner(t)
	tempDir := t.TempDir()
	writeValidateConfig(t, tempDir, "chart: test-chart\n")

	cmd := &ValidateCmd{Path: tempDir, ConfigOnly: true}
	if err := cmd.Run(&Globals{Stdout: &bytes.Buffer{}}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(runner.Calls) != 0 {
		t.Errorf("expected no external commands, got: %v", runner.Calls)
	}
}

func TestValidateCmdRun_LocalChartWithoutValues(t *testing.T) {
	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "prod", "myapp")
	writeValidateConfig(t, appDir, "chart: mychart\n")
	chartDir := filepath.Join(repoDir, "charts", "mychart")
	if err := os.MkdirAll(chartDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(chartDir, "Chart.yaml"),
		[]byte("apiVersion: v2\nname: mychart\nversion: 0.1.0\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	testutil.NewStubRunner(t).
		On("helm", helmVersionStub, "version").
		On("git", func(...string) ([]byte, error) {
			return []byte(repoDir), nil
		}, "rev-parse", "--show-toplevel")

	var stdoutBuf bytes.Buffer
	cmd := &ValidateCmd{Path: appDir}
	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, KubeVersion: "1.34", Sops: true}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output := stdoutBuf.String()
	if !strings.Contains(output, "Chart "+chartDir+" exists.") {
		t.Errorf("expected local chart message, got: %q", output)
	}
	if !strings.Contains(output, "No values or extras YAML files found") {
		t.Errorf("expected no-YAML message, got: %q", output)
	}
	if !strings.Contains(output, "is valid") {
		t.Errorf("expected config valid message, got: %q", output)
	}
}

func TestValidateCmdRun_RemoteChartWithValidYAML(t *testing.T) {
	tempDir := t.TempDir()
	writeValidateConfig(
		t,
		tempDir,
		"chart: mychart\nrepoURL: https://example.com/charts\ntargetRevision: 1.2.3\n",
	)
	if err := os.WriteFile(
		filepath.Join(tempDir, "values-base.yaml"),
		[]byte("replicas: 2\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	runner := testutil.NewStubRunner(t).
		On("helm", helmVersionStub, "version").
		On("helm", helmShowChartStub, "show", "chart")

	var stdoutBuf bytes.Buffer
	cmd := &ValidateCmd{Path: tempDir}
	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, KubeVersion: "1.34", Sops: true}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output := stdoutBuf.String()
	if !strings.Contains(output, "Chart mychart version 1.2.3 exists.") {
		t.Errorf("expected chart exists message, got: %q", output)
	}
	if !strings.Contains(output, "YAML files are valid (1 checked).") {
		t.Errorf("expected YAML valid message, got: %q", output)
	}

	call, ok := runner.CallMatching("helm", "show", "chart")
	if !ok {
		t.Fatal("expected helm show chart call")
	}
	for _, want := range []string{
		"mychart",
		"--repo",
		"https://example.com/charts",
		"--version",
		"1.2.3",
	} {
		if !containsArg(call.Args, want) {
			t.Errorf("show chart args missing %q: %v", want, call.Args)
		}
	}
}

func TestValidateCmdRun_RemoteChartMissing(t *testing.T) {
	tempDir := t.TempDir()
	writeValidateConfig(
		t,
		tempDir,
		"chart: mychart\nrepoURL: https://example.com/charts\ntargetRevision: 1.2.3\n",
	)

	testutil.NewStubRunner(t).
		On("helm", helmVersionStub, "version").
		On("helm", func(...string) ([]byte, error) {
			return nil, errors.New(`chart "mychart" version "1.2.3" not found`)
		}, "show", "chart")

	err := (&ValidateCmd{Path: tempDir}).Run(&Globals{Stdout: &bytes.Buffer{}})
	if err == nil {
		t.Fatal("expected error for missing chart, got nil")
	}
	if !strings.Contains(err.Error(), "chart validation failed") ||
		!strings.Contains(err.Error(), "does not exist") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidateCmdRun_InvalidValuesYAML(t *testing.T) {
	tempDir := t.TempDir()
	writeValidateConfig(
		t,
		tempDir,
		"chart: mychart\nrepoURL: https://example.com/charts\ntargetRevision: 1.2.3\n",
	)
	if err := os.WriteFile(
		filepath.Join(tempDir, "values.yaml"),
		[]byte("key: [unclosed\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	testutil.NewStubRunner(t).
		On("helm", helmVersionStub, "version").
		On("helm", helmShowChartStub, "show", "chart")

	err := (&ValidateCmd{Path: tempDir}).Run(&Globals{Stdout: &bytes.Buffer{}})
	if err == nil {
		t.Fatal("expected error for invalid YAML, got nil")
	}
	if !strings.Contains(err.Error(), "YAML validation failed") ||
		!strings.Contains(err.Error(), "invalid YAML") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidateCmdRun_InvalidExtraValuesYAML(t *testing.T) {
	tempDir := t.TempDir()
	writeValidateConfig(
		t,
		tempDir,
		"chart: mychart\nrepoURL: https://example.com/charts\ntargetRevision: 1.2.3\n"+
			"extraValues:\n  - extra.yaml\n",
	)
	if err := os.WriteFile(
		filepath.Join(tempDir, "extra.yaml"),
		[]byte("key: {unclosed\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	testutil.NewStubRunner(t).
		On("helm", helmVersionStub, "version").
		On("helm", helmShowChartStub, "show", "chart")

	err := (&ValidateCmd{Path: tempDir}).Run(&Globals{Stdout: &bytes.Buffer{}})
	if err == nil || !strings.Contains(err.Error(), "YAML validation failed") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateCmdRun_InvalidExtrasYAML(t *testing.T) {
	tempDir := t.TempDir()
	writeValidateConfig(
		t,
		tempDir,
		"chart: mychart\nrepoURL: https://example.com/charts\ntargetRevision: 1.2.3\n"+
			"extrasDir: true\n",
	)
	if err := os.MkdirAll(filepath.Join(tempDir, "extras"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(tempDir, "extras", "broken.yaml"),
		[]byte("key: [unclosed\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	testutil.NewStubRunner(t).
		On("helm", helmVersionStub, "version").
		On("helm", helmShowChartStub, "show", "chart")

	err := (&ValidateCmd{Path: tempDir}).Run(&Globals{Stdout: &bytes.Buffer{}})
	if err == nil || !strings.Contains(err.Error(), "YAML validation failed") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateCmdRun_MissingExtraValues(t *testing.T) {
	tempDir := t.TempDir()
	writeValidateConfig(
		t,
		tempDir,
		"chart: mychart\nrepoURL: https://example.com/charts\ntargetRevision: 1.2.3\n"+
			"extraValues:\n  - missing.yaml\n",
	)

	testutil.NewStubRunner(t).
		On("helm", helmVersionStub, "version").
		On("helm", helmShowChartStub, "show", "chart")

	err := (&ValidateCmd{Path: tempDir}).Run(&Globals{Stdout: &bytes.Buffer{}})
	if err == nil || !strings.Contains(err.Error(), "extraValues file does not exist") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateCmdRun_MissingChartField(t *testing.T) {
	tempDir := t.TempDir()

	configPath := filepath.Join(tempDir, "config.yaml")
	configContent := []byte("repoURL: https://example.com\n")
	if err := os.WriteFile(configPath, configContent, 0o600); err != nil {
		t.Fatalf("failed to write test config.yaml: %v", err)
	}

	cmd := &ValidateCmd{Path: configPath}
	globals := &Globals{}

	err := cmd.Run(globals)
	if err == nil {
		t.Fatal("expected error due to missing required 'chart' field, got nil")
	}
	if !strings.Contains(err.Error(), "config validation failed") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestValidateCmdRun_UnknownField(t *testing.T) {
	tempDir := t.TempDir()

	configPath := filepath.Join(tempDir, "config.yaml")
	configContent := []byte("chart: test-chart\nunknownField: yes\n")
	if err := os.WriteFile(configPath, configContent, 0o600); err != nil {
		t.Fatalf("failed to write test config.yaml: %v", err)
	}

	cmd := &ValidateCmd{Path: configPath}
	globals := &Globals{}

	err := cmd.Run(globals)
	if err == nil {
		t.Fatal("expected error due to unknown field under strict mode, got nil")
	}
	if !strings.Contains(err.Error(), "invalid config file format") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestValidateCmdRun_DirWithoutConfig(t *testing.T) {
	tempDir := t.TempDir()

	cmd := &ValidateCmd{Path: tempDir}
	err := cmd.Run(&Globals{Stdout: os.Stderr})
	if err == nil {
		t.Fatal("expected error due to missing config.yaml in directory, got nil")
	}
	if !strings.Contains(err.Error(), "config.yaml not found in directory") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestValidateCmdRun_PathDoesNotExist(t *testing.T) {
	cmd := &ValidateCmd{Path: "this-path-does-not-exist"}
	globals := &Globals{}

	err := cmd.Run(globals)
	if err == nil {
		t.Fatal("expected error due to non-existent path, got nil")
	}
	if !strings.Contains(err.Error(), "failed to access path") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func containsArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

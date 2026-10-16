package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help text missing %q", want)
		}
	}
}

func TestValidateCmdRun_DirWithConfig(t *testing.T) {
	tempDir := t.TempDir()

	// Write a valid config.yaml inside the temp directory
	configContent := []byte("chart: test-chart\n")
	if err := os.WriteFile(filepath.Join(tempDir, "config.yaml"), configContent, 0600); err != nil {
		t.Fatalf("failed to write test config.yaml: %v", err)
	}

	var stdoutBuf bytes.Buffer
	cmd := &ValidateCmd{Path: tempDir}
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
	if err := os.WriteFile(configPath, configContent, 0600); err != nil {
		t.Fatalf("failed to write test config.yaml: %v", err)
	}

	var stdoutBuf bytes.Buffer
	cmd := &ValidateCmd{Path: configPath}
	globals := &Globals{Stdout: &stdoutBuf}

	if err := cmd.Run(globals); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(stdoutBuf.String(), "is valid") {
		t.Errorf("expected validation success message, got: %q", stdoutBuf.String())
	}
}

func TestValidateCmdRun_MissingChartField(t *testing.T) {
	tempDir := t.TempDir()

	configPath := filepath.Join(tempDir, "config.yaml")
	configContent := []byte("repoURL: https://example.com\n")
	if err := os.WriteFile(configPath, configContent, 0600); err != nil {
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
	if err := os.WriteFile(configPath, configContent, 0600); err != nil {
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

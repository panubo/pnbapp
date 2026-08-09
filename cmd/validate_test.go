package cmd

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateCmdRun_DirWithConfig(t *testing.T) {
	tempDir := t.TempDir()

	// Write a valid config.yaml inside the temp directory
	configContent := []byte("chart: test-chart\n")
	err := os.WriteFile(filepath.Join(tempDir, "config.yaml"), configContent, 0600)
	if err != nil {
		t.Fatalf("failed to write test config.yaml: %v", err)
	}

	// Redirect stdout
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cmd := &ValidateCmd{
		Path: tempDir,
	}
	globals := &Globals{Verbose: true}

	err = cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = w.Close()
	os.Stdout = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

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
	err := os.WriteFile(configPath, configContent, 0600)
	if err != nil {
		t.Fatalf("failed to write test config.yaml: %v", err)
	}

	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cmd := &ValidateCmd{
		Path: configPath,
	}
	globals := &Globals{}

	err = cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = w.Close()
	os.Stdout = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

	if !strings.Contains(output, "is valid") {
		t.Errorf("expected validation success message, got: %q", output)
	}
}

func TestValidateCmdRun_MissingChartField(t *testing.T) {
	tempDir := t.TempDir()

	configPath := filepath.Join(tempDir, "config.yaml")
	configContent := []byte("repoURL: https://example.com\n")
	err := os.WriteFile(configPath, configContent, 0600)
	if err != nil {
		t.Fatalf("failed to write test config.yaml: %v", err)
	}

	cmd := &ValidateCmd{
		Path: configPath,
	}
	globals := &Globals{}

	err = cmd.Run(globals)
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
	err := os.WriteFile(configPath, configContent, 0600)
	if err != nil {
		t.Fatalf("failed to write test config.yaml: %v", err)
	}

	cmd := &ValidateCmd{
		Path: configPath,
	}
	globals := &Globals{}

	err = cmd.Run(globals)
	if err == nil {
		t.Fatal("expected error due to unknown field under strict mode, got nil")
	}
	if !strings.Contains(err.Error(), "invalid config file format") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestValidateCmdRun_PathDoesNotExist(t *testing.T) {
	cmd := &ValidateCmd{
		Path: "this-path-does-not-exist",
	}
	globals := &Globals{}

	err := cmd.Run(globals)
	if err == nil {
		t.Fatal("expected error due to non-existent path, got nil")
	}
	if !strings.Contains(err.Error(), "failed to access path") {
		t.Errorf("unexpected error message: %v", err)
	}
}

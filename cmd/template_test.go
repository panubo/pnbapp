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

type MockCommandRunner struct {
	RunFunc       func(ctx context.Context, name string, args ...string) ([]byte, error)
	RunStreamFunc func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error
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
	if m.RunStreamFunc != nil {
		return m.RunStreamFunc(ctx, stdout, stderr, stdin, name, args...)
	}
	return nil
}

func TestTemplateCmdRun_LegacySupport(t *testing.T) {
	tempDir := t.TempDir()

	// Write config.sh (legacy)
	shPath := filepath.Join(tempDir, "config.sh")
	_ = os.WriteFile(shPath, []byte("DEPLOYMENT_NAME=test-app\n"), 0600)

	// Redirect stdout to capture output.
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cmd := &TemplateCmd{
		Path: tempDir,
	}
	globals := &Globals{}

	err := cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = w.Close()
	os.Stdout = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

	expected := "NOT IMPLEMENTED: Legacy config.sh is not yet supported"
	if !strings.Contains(output, expected) {
		t.Errorf("expected output to contain %q, got %q", expected, output)
	}
}

func TestTemplateCmdRun_MissingConfig(t *testing.T) {
	tempDir := t.TempDir()

	cmd := &TemplateCmd{
		Path: tempDir,
	}
	globals := &Globals{}

	err := cmd.Run(globals)
	if err == nil {
		t.Fatal("expected error due to missing config.yaml, got nil")
	}
	if !strings.Contains(err.Error(), "does not contain a config.yaml") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestTemplateCmdRun_DryRun(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "helm" && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}
			if name == "git" && args[3] == "--show-toplevel" {
				return []byte("/my/git/repo"), nil
			}
			if name == "git" && args[3] == "--show-prefix" {
				return []byte("apps/prod/test-app/"), nil
			}
			return nil, nil
		},
	}

	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "config.yaml")
	_ = os.WriteFile(
		configPath,
		[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
		0600,
	)

	old := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w

	cmd := &TemplateCmd{
		Path: tempDir,
	}
	globals := &Globals{
		DryRun: true,
	}

	err := cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = w.Close()
	os.Stderr = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

	if !strings.Contains(output, "+ [Dryrun] helm") {
		t.Errorf("expected '+ [Dryrun] helm' command in output, got: %q", output)
	}
	if !strings.Contains(output, "template") || !strings.Contains(output, "--include-crds") {
		t.Errorf("expected helm arguments in output, got: %q", output)
	}
}

func TestTemplateCmdRun_ExecuteStream(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var runStreamCalled bool
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "helm" && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}
			if name == "git" && args[3] == "--show-toplevel" {
				return []byte("/my/git/repo"), nil
			}
			if name == "git" && args[3] == "--show-prefix" {
				return []byte("apps/prod/test-app/"), nil
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			if name == "helm" && args[0] == "--namespace" && args[2] == "template" {
				runStreamCalled = true
				_, _ = stdout.Write([]byte("apiVersion: v1\nkind: Pod\n"))
			}
			return nil
		},
	}

	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "config.yaml")
	_ = os.WriteFile(
		configPath,
		[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
		0600,
	)

	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cmd := &TemplateCmd{
		Path: tempDir,
	}
	globals := &Globals{}

	err := cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = w.Close()
	os.Stdout = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

	if !runStreamCalled {
		t.Fatal("expected RunStream to be called on mock runner")
	}
	if !strings.Contains(output, "apiVersion: v1") {
		t.Errorf("expected template streaming output, got: %q", output)
	}
}

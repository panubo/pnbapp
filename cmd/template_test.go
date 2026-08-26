package cmd

import (
	"bytes"
	"context"
	"fmt"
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
		out, err := m.RunFunc(ctx, name, args...)
		if out != nil || err != nil {
			return out, err
		}
	}
	if name == "helm" && len(args) == 1 && args[0] == "version" {
		return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
	}
	if name == "helm" && len(args) >= 2 && args[0] == "plugin" && args[1] == "list" {
		return []byte("secrets\t4.6.5\ndiff\t3.15.11\n"), nil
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

func TestTemplateCmdRun_MissingConfig(t *testing.T) {
	tempDir := t.TempDir()

	cmd := &TemplateCmd{
		Path: tempDir,
	}
	globals := &Globals{}

	err := cmd.Run(globals)
	if err == nil {
		t.Fatal("expected error due to missing configuration, got nil")
	}
	if !strings.Contains(err.Error(), "does not contain either config.yaml or config.sh") {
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

func TestTemplateCmdRun_LegacyExecute(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var runStreamCalled bool
	var capturedArgs []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "helm" && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}
			if name == "git" && args[3] == "--show-toplevel" {
				return []byte("/my/git/repo"), nil
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			if name == "helm" && args[0] == "--namespace" && args[2] == "template" {
				runStreamCalled = true
				capturedArgs = args
				_, _ = stdout.Write([]byte("apiVersion: v1\nkind: Pod\n"))
			}
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "my-legacy-app")
	err := os.MkdirAll(tempDir, 0700)
	if err != nil {
		t.Fatalf("failed to create temp app dir: %v", err)
	}

	shPath := filepath.Join(tempDir, "config.sh")
	shContent := []byte(`
NAMESPACE="legacy-ns"
CHART_NAME="legacy-chart"
NAMESPACE_CREATE="true"
NAMESPACE_INJECT="true"
`)
	_ = os.WriteFile(shPath, shContent, 0600)

	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cmd := &TemplateCmd{
		Path: tempDir,
	}
	globals := &Globals{
		Sops: true,
	}

	err = cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = w.Close()
	os.Stdout = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

	if !runStreamCalled {
		t.Fatal("expected RunStream to be called on legacy mock runner")
	}
	if !strings.Contains(output, "apiVersion: v1") {
		t.Errorf("expected template streaming output, got: %q", output)
	}

	// Verify the post-renderer arguments for legacy support
	argStr := strings.Join(capturedArgs, " ")
	if !strings.Contains(argStr, "--namespace legacy-ns") {
		t.Errorf("expected namespace legacy-ns, got %q", argStr)
	}
	if !strings.Contains(argStr, "--post-renderer-args --extras") {
		t.Errorf("expected --extras in post-renderer-args, got %q", argStr)
	}
	if !strings.Contains(argStr, "--post-renderer-args --sops-extras") {
		t.Errorf("expected --sops-extras in post-renderer-args, got %q", argStr)
	}
	if !strings.Contains(argStr, "--post-renderer-args --namespace=legacy-ns") {
		t.Errorf("expected --namespace=legacy-ns in post-renderer-args, got %q", argStr)
	}
	if !strings.Contains(argStr, "--post-renderer-args --namespace-create") {
		t.Errorf("expected --namespace-create in post-renderer-args, got %q", argStr)
	}
	if !strings.Contains(argStr, "--post-renderer-args --namespace-inject") {
		t.Errorf("expected --namespace-inject in post-renderer-args, got %q", argStr)
	}
}

func TestTemplateCmdRun_LegacyExecuteNoSops(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var runStreamCalled bool
	var capturedArgs []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "helm" && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}
			if name == "git" && args[3] == "--show-toplevel" {
				return []byte("/my/git/repo"), nil
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			if name == "helm" && args[0] == "--namespace" && args[2] == "template" {
				runStreamCalled = true
				capturedArgs = args
				_, _ = stdout.Write([]byte("apiVersion: v1\nkind: Pod\n"))
			}
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "my-legacy-nosops-app")
	err := os.MkdirAll(tempDir, 0700)
	if err != nil {
		t.Fatalf("failed to create temp app dir: %v", err)
	}

	shPath := filepath.Join(tempDir, "config.sh")
	shContent := []byte(`
NAMESPACE="legacy-ns"
CHART_NAME="legacy-chart"
`)
	_ = os.WriteFile(shPath, shContent, 0600)

	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cmd := &TemplateCmd{
		Path: tempDir,
	}
	globals := &Globals{
		Sops: false, // Disables SOPS decryption globally!
	}

	err = cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = w.Close()
	os.Stdout = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

	if !runStreamCalled {
		t.Fatal("expected RunStream to be called on legacy mock runner")
	}
	if !strings.Contains(output, "apiVersion: v1") {
		t.Errorf("expected template streaming output, got: %q", output)
	}

	// Verify that sops-extras was NOT passed!
	argStr := strings.Join(capturedArgs, " ")
	if strings.Contains(argStr, "--sops-extras") {
		t.Errorf("unexpected --sops-extras in post-renderer-args, got %q", argStr)
	}
}

func TestTemplateCmdRun_BothConfigsExist(t *testing.T) {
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
				return []byte("apps/prod/my-yaml-app/"), nil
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

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "my-both-app")
	err := os.MkdirAll(tempDir, 0700)
	if err != nil {
		t.Fatalf("failed to create temp app dir: %v", err)
	}

	// Write both config.yaml and config.sh
	_ = os.WriteFile(
		filepath.Join(tempDir, "config.yaml"),
		[]byte("chart: my-yaml-chart\nrepoURL: https://example.com/charts\n"),
		0600,
	)
	_ = os.WriteFile(
		filepath.Join(tempDir, "config.sh"),
		[]byte("DEPLOYMENT_NAME=legacy-app\n"),
		0600,
	)

	// Redirect stderr to capture the warning message
	old := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w

	cmd := &TemplateCmd{
		Path: tempDir,
	}
	globals := &Globals{}

	err = cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = w.Close()
	os.Stderr = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

	if !runStreamCalled {
		t.Fatal("expected RunStream to be called on mock runner")
	}
	expectedWarning := "WARNING: Both config.yaml and config.sh exist"
	if !strings.Contains(output, expectedWarning) {
		t.Errorf("expected output to contain warning %q, got %q", expectedWarning, output)
	}
}

func TestTemplateCmdRun_ExtrasDirWarning(t *testing.T) {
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
				return []byte("apps/prod/my-yaml-app/"), nil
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

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "my-extras-warning-app")
	err := os.MkdirAll(tempDir, 0700)
	if err != nil {
		t.Fatalf("failed to create temp app dir: %v", err)
	}

	// Write config.yaml with extrasDir: true
	_ = os.WriteFile(
		filepath.Join(tempDir, "config.yaml"),
		[]byte("chart: my-yaml-chart\nrepoURL: https://example.com/charts\nextrasDir: true\n"),
		0600,
	)

	// Redirect stderr to capture the warning message
	old := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w

	cmd := &TemplateCmd{
		Path: tempDir,
	}
	globals := &Globals{}

	err = cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = w.Close()
	os.Stderr = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

	if !runStreamCalled {
		t.Fatal("expected RunStream to be called on mock runner")
	}
	expectedWarning := "WARNING: extrasDir is NOT recommend"
	if !strings.Contains(output, expectedWarning) {
		t.Errorf("expected output to contain warning %q, got %q", expectedWarning, output)
	}
}

func TestTemplateCmdRun_XSopsExtras(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var runStreamCalled bool
	var capturedArgs []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "helm" && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}
			if name == "git" && args[3] == "--show-toplevel" {
				return []byte("/my/git/repo"), nil
			}
			if name == "git" && args[3] == "--show-prefix" {
				return []byte("apps/prod/my-yaml-app/"), nil
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			if name == "helm" && args[0] == "--namespace" && args[2] == "template" {
				runStreamCalled = true
				capturedArgs = args
				_, _ = stdout.Write([]byte("apiVersion: v1\nkind: Pod\n"))
			}
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "my-xsops-app")
	err := os.MkdirAll(tempDir, 0700)
	if err != nil {
		t.Fatalf("failed to create temp app dir: %v", err)
	}

	// Write config.yaml with extrasDir: true and x-sops-extras: true
	configContent := []byte(`
chart: my-yaml-chart
repoURL: https://example.com/charts
extrasDir: true
x-sops-extras: true
`)
	_ = os.WriteFile(filepath.Join(tempDir, "config.yaml"), configContent, 0600)

	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cmd := &TemplateCmd{
		Path: tempDir,
	}
	globals := &Globals{
		Sops: true,
	}

	err = cmd.Run(globals)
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

	// Verify sops-extras WAS passed!
	argStr := strings.Join(capturedArgs, " ")
	if !strings.Contains(argStr, "--post-renderer-args --sops-extras") {
		t.Errorf("expected --sops-extras in post-renderer-args, got %q", argStr)
	}
}

func TestTemplateCmdRun_XInjectNamespace(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var runStreamCalled bool
	var capturedArgs []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "helm" && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}
			if name == "git" && args[3] == "--show-toplevel" {
				return []byte("/my/git/repo"), nil
			}
			if name == "git" && args[3] == "--show-prefix" {
				return []byte("apps/prod/my-inject-app/"), nil
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			if name == "helm" && args[0] == "--namespace" && args[2] == "template" {
				runStreamCalled = true
				capturedArgs = args
				_, _ = stdout.Write([]byte("apiVersion: v1\nkind: Pod\n"))
			}
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "my-inject-app")
	err := os.MkdirAll(tempDir, 0700)
	if err != nil {
		t.Fatalf("failed to create temp app dir: %v", err)
	}

	// Write config.yaml with destNamespace: override-ns and x-inject-namespace: true
	configContent := []byte(`
chart: my-yaml-chart
repoURL: https://example.com/charts
destNamespace: override-ns
x-inject-namespace: true
`)
	_ = os.WriteFile(filepath.Join(tempDir, "config.yaml"), configContent, 0600)

	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cmd := &TemplateCmd{
		Path: tempDir,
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

	if !runStreamCalled {
		t.Fatal("expected RunStream to be called on mock runner")
	}
	if !strings.Contains(output, "apiVersion: v1") {
		t.Errorf("expected template streaming output, got: %q", output)
	}

	// Verify namespace and namespace-inject WERE passed to post-renderer-args!
	argStr := strings.Join(capturedArgs, " ")
	if !strings.Contains(argStr, "--post-renderer-args --namespace=override-ns") {
		t.Errorf("expected --namespace=override-ns in post-renderer-args, got %q", argStr)
	}
	if !strings.Contains(argStr, "--post-renderer-args --namespace-inject") {
		t.Errorf("expected --namespace-inject in post-renderer-args, got %q", argStr)
	}
}

func TestTemplateCmdRun_ImageTagInjections(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var runStreamCalled bool
	var capturedArgs []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "helm" && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}
			if name == "git" && args[3] == "--show-toplevel" {
				return []byte("/my/git/repo"), nil
			}
			if name == "git" && args[3] == "--show-prefix" {
				return []byte("apps/prod/my-tag-app/"), nil
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			if name == "helm" && args[0] == "--namespace" && args[2] == "template" {
				runStreamCalled = true
				capturedArgs = args
				_, _ = stdout.Write([]byte("apiVersion: v1\nkind: Pod\n"))
			}
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "my-tag-app")
	err := os.MkdirAll(tempDir, 0700)
	if err != nil {
		t.Fatalf("failed to create temp app dir: %v", err)
	}

	t.Run("Modern config - missing image tag CLI arg", func(t *testing.T) {
		configContent := []byte(`
chart: my-yaml-chart
repoURL: https://example.com/charts
x-image-tag-path: "image.tag"
`)
		_ = os.WriteFile(filepath.Join(tempDir, "config.yaml"), configContent, 0600)

		cmd := &TemplateCmd{Path: tempDir}
		err = cmd.Run(&Globals{})
		if err == nil {
			t.Fatal("expected error due to missing --image-tag, got nil")
		}
		if !strings.Contains(err.Error(), "--image-tag is required") {
			t.Errorf("unexpected error message: %v", err)
		}
	})

	t.Run("Modern config - success with image tag injection", func(t *testing.T) {
		configContent := []byte(`
chart: my-yaml-chart
repoURL: https://example.com/charts
x-image-tag-path: "image.tag"
`)
		_ = os.WriteFile(filepath.Join(tempDir, "config.yaml"), configContent, 0600)

		cmd := &TemplateCmd{
			Path:     tempDir,
			ImageTag: "v1.2.3-tag",
		}
		runStreamCalled = false
		err = cmd.Run(&Globals{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if !runStreamCalled {
			t.Fatal("expected RunStream to be called")
		}
		argStr := strings.Join(capturedArgs, " ")
		if !strings.Contains(argStr, "--set image.tag=v1.2.3-tag") {
			t.Errorf("expected --set image.tag=v1.2.3-tag in helm arguments, got %q", argStr)
		}
	})

	t.Run("Legacy config - missing image tag CLI arg", func(t *testing.T) {
		// Delete config.yaml so it falls back to legacy config.sh
		_ = os.Remove(filepath.Join(tempDir, "config.yaml"))

		shContent := []byte(`
CHART_NAME="panubo/staticsite"
IMAGE_TAG_PATH="image.tag"
`)
		_ = os.WriteFile(filepath.Join(tempDir, "config.sh"), shContent, 0600)

		cmd := &TemplateCmd{Path: tempDir}
		err = cmd.Run(&Globals{})
		if err == nil {
			t.Fatal("expected error due to missing --image-tag, got nil")
		}
		if !strings.Contains(err.Error(), "--image-tag is required") {
			t.Errorf("unexpected error message: %v", err)
		}
	})

	t.Run("Legacy config - success with image tag injection", func(t *testing.T) {
		cmd := &TemplateCmd{
			Path:     tempDir,
			ImageTag: "v1.2.3-legacy",
		}
		runStreamCalled = false
		err = cmd.Run(&Globals{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if !runStreamCalled {
			t.Fatal("expected RunStream to be called")
		}
		argStr := strings.Join(capturedArgs, " ")
		if !strings.Contains(argStr, "--set image.tag=v1.2.3-legacy") {
			t.Errorf("expected --set image.tag=v1.2.3-legacy in helm arguments, got %q", argStr)
		}
	})
}

func TestTemplateCmdColorFlags(t *testing.T) {
	// Test AfterApply and flag conflicts
	t.Run("Conflicts", func(t *testing.T) {
		cmd := &TemplateCmd{
			Colour: boolPtr(true),
			Color:  boolPtr(false),
		}
		err := cmd.AfterApply()
		if err == nil {
			t.Fatal("expected error when both --colour and --color are set")
		}
		if !strings.Contains(err.Error(), "cannot specify both") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("Color true alias", func(t *testing.T) {
		cmd := &TemplateCmd{
			Color: boolPtr(true),
		}
		err := cmd.AfterApply()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cmd.Colour == nil || !*cmd.Colour {
			t.Errorf("expected Colour to be true, got %v", cmd.Colour)
		}
	})

	t.Run("Color false alias", func(t *testing.T) {
		cmd := &TemplateCmd{
			Color: boolPtr(false),
		}
		err := cmd.AfterApply()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cmd.Colour == nil || *cmd.Colour {
			t.Errorf("expected Colour to be false, got %v", cmd.Colour)
		}
	})

	t.Run("isColorEnabled override", func(t *testing.T) {
		cmd := &TemplateCmd{
			Colour: boolPtr(true),
		}
		// Since override is true, it should return true even if stdout is not a terminal
		var buf bytes.Buffer
		if !cmd.isColorEnabled(&buf) {
			t.Error("expected color to be enabled via flag override")
		}

		cmd = &TemplateCmd{
			Colour: boolPtr(false),
		}
		// Even if stdout is a terminal, if override is false, it should return false
		if cmd.isColorEnabled(&buf) {
			t.Error("expected color to be disabled via flag override")
		}
	})
}

func TestColorizeYAML(t *testing.T) {
	var buf bytes.Buffer
	err := colorizeYAML(&buf, "apiVersion: v1\nkind: Pod")
	if err != nil {
		t.Fatalf("unexpected error from colorizeYAML: %v", err)
	}

	output := buf.String()
	// Chroma colorizes with ANSI escape codes if using terminal formatters.
	// For example, monokai theme on terminal will output escape sequences like "\x1b[38;5;...m".
	if !strings.Contains(output, "\x1b[") {
		t.Errorf("expected ANSI escape sequences in colorized output, got %q", output)
	}
}

func boolPtr(b bool) *bool {
	return &b
}

func TestTemplateCmdRun_DebugFlag(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var runStreamCalled bool
	var capturedArgs []string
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
			if name == "helm" {
				runStreamCalled = true
				capturedArgs = args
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

	cmd := &TemplateCmd{
		Path:  tempDir,
		Debug: true,
	}
	globals := &Globals{}

	err := cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !runStreamCalled {
		t.Fatal("expected RunStream to be called")
	}

	// Verify --debug is appended to the arguments
	foundDebug := false
	for _, arg := range capturedArgs {
		if arg == "--debug" {
			foundDebug = true
			break
		}
	}
	if !foundDebug {
		t.Errorf("expected '--debug' in helm arguments, got %v", capturedArgs)
	}
}

func TestTemplateCmdRun_FailureWithPartialOutput(t *testing.T) {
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
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			if name == "helm" && args[0] == "--namespace" && args[2] == "template" {
				// Simulate partial stdout output and then a command execution failure
				_, _ = stdout.Write([]byte("apiVersion: v1\nkind: Pod\n"))
				return fmt.Errorf("YAML parse error on httpbin/templates/deployment.yaml")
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

	// Force colorEnabled to true using the Colour flag override
	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{
		Path:   tempDir,
		Colour: boolPtr(true),
	}
	globals := &Globals{
		Stdout: &stdoutBuf,
	}

	err := cmd.Run(globals)
	if err == nil {
		t.Fatal("expected error from template execution, got nil")
	}
	if !strings.Contains(err.Error(), "YAML parse error on httpbin/templates/deployment.yaml") {
		t.Errorf("unexpected error message: %v", err)
	}

	// Verify that the partial output was still written and colorized
	output := stdoutBuf.String()
	if !strings.Contains(output, "apiVersion") {
		t.Errorf("expected partial stdout output to be written, got %q", output)
	}
	if !strings.Contains(output, "\x1b[") {
		t.Errorf("expected partial output to be colorized, got %q", output)
	}
}

func TestTemplateCmdRun_Kubeconform(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var kubeconformCalled bool
	var kubeconformArgs []string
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
			if name == "helm" {
				_, _ = stdout.Write(
					[]byte("apiVersion: v1\nkind: Pod\nmetadata:\n  name: test-pod\n"),
				)
				return nil
			}
			if name == "kubeconform" {
				kubeconformCalled = true
				kubeconformArgs = args
				jsonOut := `{
  "resources": [],
  "summary": {
    "valid": 1,
    "invalid": 0,
    "errors": 0,
    "skipped": 0
  }
}`
				_, _ = stdout.Write([]byte(jsonOut))
				return nil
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

	t.Run("Enabled successfully", func(t *testing.T) {
		kubeconformCalled = false
		cmd := &TemplateCmd{
			Path:        tempDir,
			Kubeconform: true,
		}
		var stderrBuf bytes.Buffer
		globals := &Globals{
			KubeVersion: "1.34",
			Stderr:      &stderrBuf,
		}
		err := cmd.Run(globals)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !kubeconformCalled {
			t.Fatal("expected kubeconform to be called")
		}
		foundStrict := false
		foundVersion := false
		for i, arg := range kubeconformArgs {
			if arg == "-strict" {
				foundStrict = true
			}
			if arg == "-kubernetes-version" && kubeconformArgs[i+1] == "1.34.0" {
				foundVersion = true
			}
		}
		if !foundStrict || !foundVersion {
			t.Errorf("unexpected kubeconform arguments: %v", kubeconformArgs)
		}
		stderrOut := stderrBuf.String()
		if stderrOut != "" {
			t.Errorf("expected no kubeconform output on perfect success, got: %q", stderrOut)
		}
	})

	t.Run("Disabled", func(t *testing.T) {
		kubeconformCalled = false
		cmd := &TemplateCmd{
			Path:        tempDir,
			Kubeconform: false,
		}
		globals := &Globals{}
		err := cmd.Run(globals)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if kubeconformCalled {
			t.Fatal("expected kubeconform to not be called")
		}
	})

	t.Run("Failure outputs error and exits non-zero", func(t *testing.T) {
		kubeconformCalled = false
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
				if name == "helm" {
					_, _ = stdout.Write(
						[]byte("apiVersion: v1\nkind: Pod\nmetadata:\n  name: test-pod\n"),
					)
					return nil
				}
				if name == "kubeconform" {
					kubeconformCalled = true
					_, _ = stdout.Write([]byte("validation error inside test-pod\n"))
					return fmt.Errorf("kubeconform returned non-zero")
				}
				return nil
			},
		}

		var stderrBuf bytes.Buffer
		var stdoutBuf bytes.Buffer
		cmd := &TemplateCmd{
			Path:        tempDir,
			Kubeconform: true,
		}
		globals := &Globals{
			Stdout: &stdoutBuf,
			Stderr: &stderrBuf,
		}
		err := cmd.Run(globals)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "kubeconform validation failed") {
			t.Errorf("unexpected error: %v", err)
		}
		if !kubeconformCalled {
			t.Fatal("expected kubeconform to be called")
		}
		if !strings.Contains(stderrBuf.String(), "validation error inside test-pod") {
			t.Errorf("expected stderr to contain validation error, got %q", stderrBuf.String())
		}
		if !strings.Contains(stdoutBuf.String(), "apiVersion: v1") {
			t.Errorf("expected stdout to contain helm template output, got %q", stdoutBuf.String())
		}
	})
}

func TestTemplateCmdRun_KubeconformJSONParsing(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var kubeconformArgs []string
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
			if name == "helm" {
				_, _ = stdout.Write(
					[]byte("apiVersion: v1\nkind: Pod\nmetadata:\n  name: test-pod\n"),
				)
				return nil
			}
			if name == "kubeconform" {
				kubeconformArgs = args
				jsonOut := `{
  "resources": [
    {
      "filename": "stdin",
      "kind": "Deployment",
      "name": "backend-blue-httpbin",
      "version": "apps/v1",
      "status": "statusInvalid",
      "msg": "problem validating schema",
      "validationErrors": [
        {
          "path": "",
          "msg": "additional properties 'notspec' not allowed"
        }
      ]
    }
  ],
  "summary": {
    "valid": 3,
    "invalid": 1,
    "errors": 0,
    "skipped": 0
  }
}`
				_, _ = stdout.Write([]byte(jsonOut))
				return fmt.Errorf("kubeconform returned non-zero")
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

	var stderrBuf bytes.Buffer
	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{
		Path:        tempDir,
		Kubeconform: true,
	}
	globals := &Globals{
		Stdout:      &stdoutBuf,
		Stderr:      &stderrBuf,
		KubeVersion: "1.34",
	}

	err := cmd.Run(globals)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	foundVersion := false
	for i, arg := range kubeconformArgs {
		if arg == "-kubernetes-version" {
			if kubeconformArgs[i+1] == "1.34.0" {
				foundVersion = true
			}
		}
	}
	if !foundVersion {
		t.Errorf(
			"expected '-kubernetes-version 1.34.0' in kubeconform arguments, got %v",
			kubeconformArgs,
		)
	}

	outputErr := stderrBuf.String()
	if !strings.Contains(
		outputErr,
		"Deployment backend-blue-httpbin (statusInvalid): additional properties 'notspec' not allowed",
	) {
		t.Errorf("expected formatted validation error msg in stderr, got: %q", outputErr)
	}
	if !strings.Contains(
		outputErr,
		"WARNING: Kubeconform validation found invalid, error, or skipped resources (Summary - Valid: 3, Invalid: 1, Errors: 0, Skipped: 0)",
	) {
		t.Errorf("expected combined summary/warning message in stderr, got: %q", outputErr)
	}
}

func TestTemplateCmdRun_SopsDisabledWarning(t *testing.T) {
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
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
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

	// Create an encrypted secrets.yaml (SOPS file)
	_ = os.WriteFile(
		filepath.Join(tempDir, "secrets.yaml"),
		[]byte("sops:\n  version: 3.7.3\n"),
		0600,
	)

	var stderrBuf bytes.Buffer
	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{
		Path: tempDir,
	}
	globals := &Globals{
		Stdout: &stdoutBuf,
		Stderr: &stderrBuf,
		Sops:   false, // SOPS is disabled!
	}

	err := cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify that the warning got written to stderr
	outputErr := stderrBuf.String()
	if !strings.Contains(outputErr, "WARNING: SOPS decryption was required but SOPS is disabled.") {
		t.Errorf("expected warning printed to stderr, got: %q", outputErr)
	}
}

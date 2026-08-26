package cmd

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/pkg/sys"
)

func TestInstallCmdRun_Success(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var capturedCommands []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			fullCmd := name + " " + strings.Join(args, " ")
			capturedCommands = append(capturedCommands, fullCmd)

			if name == "helm" && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			fullCmd := name + " " + strings.Join(args, " ")
			capturedCommands = append(capturedCommands, fullCmd)
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	_ = os.MkdirAll(tempDir, 0700)
	_ = os.WriteFile(
		filepath.Join(tempDir, "config.yaml"),
		[]byte(
			"chart: mychart\nrepoURL: https://example.com/charts\nx-image-tag-path: image.tag\n",
		),
		0600,
	)

	cmd := &InstallCmd{
		Path:            tempDir,
		ImageTag:        "v1.5.0-install",
		CreateNamespace: true,
	}

	err := cmd.Run(&Globals{})
	if err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	foundUpgrade := false
	for _, c := range capturedCommands {
		if strings.Contains(c, "helm") && strings.Contains(c, "upgrade --install") {
			foundUpgrade = true
			if !strings.Contains(c, "--create-namespace") {
				t.Error("expected --create-namespace to be passed")
			}
			if !strings.Contains(c, "--set image.tag=v1.5.0-install") {
				t.Error("expected image tag set argument to be passed")
			}
		}
	}
	if !foundUpgrade {
		t.Errorf("expected helm upgrade --install to be executed, but got: %v", capturedCommands)
	}
}

func TestInstallCmdRun_Diff(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var capturedCommands []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			capturedCommands = append(capturedCommands, name+" "+strings.Join(args, " "))
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			capturedCommands = append(capturedCommands, name+" "+strings.Join(args, " "))
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	_ = os.MkdirAll(tempDir, 0700)
	_ = os.WriteFile(
		filepath.Join(tempDir, "config.yaml"),
		[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
		0600,
	)

	cmd := &InstallCmd{
		Path:            tempDir,
		Diff:            true,
		CreateNamespace: true,
	}

	err := cmd.Run(&Globals{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	foundDiff := false
	for _, c := range capturedCommands {
		if strings.Contains(c, "helm") && strings.Contains(c, "diff upgrade --install") {
			foundDiff = true
			if strings.Contains(c, "--create-namespace") {
				t.Error("expected --create-namespace to be omitted during helm diff")
			}
		}
	}
	if !foundDiff {
		t.Errorf(
			"expected helm diff upgrade --install to be executed, but got: %v",
			capturedCommands,
		)
	}
}

func TestInstallCmdRun_Reinstall(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var capturedCommands []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			capturedCommands = append(capturedCommands, name+" "+strings.Join(args, " "))
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
			}
			if name == "helm" && len(args) >= 2 && args[0] == "get" && args[1] == "values" {
				return []byte(`{"image": {"tag": "v2.0.0-reinstalled"}}`), nil
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			capturedCommands = append(capturedCommands, name+" "+strings.Join(args, " "))
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	_ = os.MkdirAll(tempDir, 0700)
	_ = os.WriteFile(
		filepath.Join(tempDir, "config.yaml"),
		[]byte(
			"chart: mychart\nrepoURL: https://example.com/charts\nx-image-tag-path: image.tag\n",
		),
		0600,
	)

	cmd := &InstallCmd{
		Path:      tempDir,
		Reinstall: true,
	}

	err := cmd.Run(&Globals{Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	foundGetValues := false
	foundUpgradeWithTag := false
	for _, c := range capturedCommands {
		if strings.Contains(c, "helm get values") {
			foundGetValues = true
		}
		if strings.Contains(c, "helm") && strings.Contains(c, "upgrade --install") {
			if strings.Contains(c, "--set image.tag=v2.0.0-reinstalled") {
				foundUpgradeWithTag = true
			}
		}
	}
	if !foundGetValues {
		t.Error("expected helm get values to be executed during reinstall")
	}
	if !foundUpgradeWithTag {
		t.Errorf("expected reinstall tag to be propagated, got commands: %v", capturedCommands)
	}
}

func TestInstallCmdRun_AdditionalArgs(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var capturedCommands []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			capturedCommands = append(capturedCommands, name+" "+strings.Join(args, " "))
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			capturedCommands = append(capturedCommands, name+" "+strings.Join(args, " "))
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	_ = os.MkdirAll(tempDir, 0700)
	_ = os.WriteFile(
		filepath.Join(tempDir, "config.yaml"),
		[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
		0600,
	)

	cmd := &InstallCmd{
		Path:           tempDir,
		AdditionalArgs: "--timeout 300s --no-hooks",
	}

	err := cmd.Run(&Globals{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	foundAdditional := false
	for _, c := range capturedCommands {
		if strings.Contains(c, "helm") && strings.Contains(c, "upgrade --install") {
			if strings.Contains(c, "--timeout") && strings.Contains(c, "300s") &&
				strings.Contains(c, "--no-hooks") {
				foundAdditional = true
			}
		}
	}
	if !foundAdditional {
		t.Errorf("expected additional args to be passed to helm, got: %v", capturedCommands)
	}
}

func TestInstallCmdRun_K8sContextFailure(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
			}
			if name == "kubectl" && args[0] == "config" && args[1] == "view" {
				if len(args) > 2 && args[2] == "--minify" {
					return []byte(`{"clusters":[{"name":"actual-cluster"}]}`), nil
				}
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	_ = os.MkdirAll(tempDir, 0700)
	_ = os.WriteFile(
		filepath.Join(tempDir, "config.sh"),
		[]byte("K8S_CONTEXT=\"expected-cluster\"\n"),
		0600,
	)

	cmd := &InstallCmd{
		Path: tempDir,
	}

	err := cmd.Run(&Globals{})
	if err == nil {
		t.Fatal("expected error due to cluster mismatch, got nil")
	}
	if !strings.Contains(err.Error(), "does not match configured cluster") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestInstallCmdRun_K8sContextSkip(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	_ = os.MkdirAll(tempDir, 0700)
	_ = os.WriteFile(
		filepath.Join(tempDir, "config.sh"),
		[]byte("K8S_CONTEXT=\"expected-cluster\"\n"),
		0600,
	)

	cmd := &InstallCmd{
		Path:        tempDir,
		ServerCheck: boolPtr(false),
	}

	err := cmd.Run(&Globals{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstallCmdRun_K8sServerFailure(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
			}
			if name == "kubectl" && args[0] == "config" && args[1] == "view" {
				return []byte(
					`{"clusters":[{"name":"actual-cluster"}]}`,
				), nil
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	_ = os.MkdirAll(tempDir, 0700)
	_ = os.WriteFile(
		filepath.Join(tempDir, "config.yaml"),
		[]byte(
			"chart: mychart\nrepoURL: https://example.com/charts\nx-k8s-server: expected-cluster\n",
		),
		0600,
	)

	cmd := &InstallCmd{
		Path: tempDir,
	}

	err := cmd.Run(&Globals{})
	if err == nil {
		t.Fatal("expected error due to cluster mismatch, got nil")
	}
	if !strings.Contains(err.Error(), "does not match configured cluster") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestInstallCmdRun_K8sServerSkip(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	_ = os.MkdirAll(tempDir, 0700)
	_ = os.WriteFile(
		filepath.Join(tempDir, "config.yaml"),
		[]byte(
			"chart: mychart\nrepoURL: https://example.com/charts\nx-k8s-server: expected-cluster\n",
		),
		0600,
	)

	cmd := &InstallCmd{
		Path:        tempDir,
		ServerCheck: boolPtr(false),
	}

	err := cmd.Run(&Globals{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

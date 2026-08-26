package helm

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/pkg/app"
	"github.com/panubo/pnbapp/pkg/sops"
	"github.com/panubo/pnbapp/pkg/sys"
)

type MockCommandRunner struct {
	RunFunc func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func (m *MockCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if m.RunFunc != nil {
		out, err := m.RunFunc(ctx, name, args...)
		if out != nil || err != nil {
			return out, err
		}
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
	return nil
}

func TestVerifyVersion(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	t.Run("valid v3", func(t *testing.T) {
		sys.Runner = &MockCommandRunner{
			RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			},
		}
		err := VerifyVersion(context.Background())
		if err != nil {
			t.Errorf("expected no error, got %v", err)
		}
	})

	t.Run("invalid version", func(t *testing.T) {
		sys.Runner = &MockCommandRunner{
			RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				return []byte(`version.BuildInfo{Version:"v4.0.0"}`), nil
			},
		}
		err := VerifyVersion(context.Background())
		if err == nil {
			t.Error("expected error for non-v3 version")
		}
		if !strings.Contains(err.Error(), "only helm v3 is supported") {
			t.Errorf("unexpected error message: %v", err)
		}
	})

	t.Run("missing binary", func(t *testing.T) {
		sys.Runner = &MockCommandRunner{
			RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				return nil, errors.New("executable file not found")
			},
		}
		err := VerifyVersion(context.Background())
		if err == nil {
			t.Error("expected error for missing helm binary")
		}
	})
}

func TestVerifySecretsPlugin(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	t.Run("secrets plugin installed", func(t *testing.T) {
		sys.Runner = &MockCommandRunner{
			RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				return []byte("secrets\t4.6.5\n"), nil
			},
		}
		err := VerifySecretsPlugin(context.Background())
		if err != nil {
			t.Errorf("expected no error, got %v", err)
		}
	})

	t.Run("secrets plugin missing", func(t *testing.T) {
		sys.Runner = &MockCommandRunner{
			RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				return []byte("diff\t3.15.11\n"), nil
			},
		}
		err := VerifySecretsPlugin(context.Background())
		if err == nil {
			t.Error("expected error for missing secrets plugin")
			return
		}
		if !strings.Contains(err.Error(), "helm 'secrets' plugin is not installed") {
			t.Errorf("unexpected error message: %v", err)
		}
	})
}

func TestVerifyDiffPlugin(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	t.Run("valid diff version", func(t *testing.T) {
		sys.Runner = &MockCommandRunner{
			RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				return []byte("diff\t3.15.11\n"), nil
			},
		}
		err := VerifyDiffPlugin(context.Background())
		if err != nil {
			t.Errorf("expected no error, got %v", err)
		}
	})

	t.Run("invalid older diff version", func(t *testing.T) {
		sys.Runner = &MockCommandRunner{
			RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				return []byte("diff\t3.6.9\n"), nil
			},
		}
		err := VerifyDiffPlugin(context.Background())
		if err == nil {
			t.Error("expected error for old diff version")
			return
		}
		if !strings.Contains(err.Error(), "version 3.6.9 is not supported") {
			t.Errorf("unexpected error message: %v", err)
		}
	})

	t.Run("diff plugin missing", func(t *testing.T) {
		sys.Runner = &MockCommandRunner{
			RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				return []byte("secrets\t4.6.5\n"), nil
			},
		}
		err := VerifyDiffPlugin(context.Background())
		if err == nil {
			t.Error("expected error for missing diff plugin")
			return
		}
		if !strings.Contains(err.Error(), "helm 'diff' plugin is not installed") {
			t.Errorf("unexpected error message: %v", err)
		}
	})
}

func TestIsSopsFile(t *testing.T) {
	tempDir := t.TempDir()

	t.Run("sops file", func(t *testing.T) {
		path := filepath.Join(tempDir, "sops.yaml")
		_ = os.WriteFile(path, []byte("sops:\n  version: 3.7.3\n"), 0600)
		if !sops.IsSopsFile(path) {
			t.Error("expected IsSopsFile to return true")
		}
	})

	t.Run("standard file", func(t *testing.T) {
		path := filepath.Join(tempDir, "normal.yaml")
		_ = os.WriteFile(path, []byte("key: value\n"), 0600)
		if sops.IsSopsFile(path) {
			t.Error("expected IsSopsFile to return false")
		}
	})

	t.Run("non existent", func(t *testing.T) {
		if sops.IsSopsFile("non-existent-file.yaml") {
			t.Error("expected IsSopsFile to return false for missing file")
		}
	})
}

func TestGenerateDefaultName(t *testing.T) {
	tests := []struct {
		name         string
		appDir       string
		pathSegments []string
		expected     string
	}{
		{
			"Tier 1 Apps (standard 4 segments)",
			"/repo/apps/prod/myproject/myservice",
			[]string{"apps", "prod", "myproject", "myservice"},
			"myservice-myproject",
		},
		{
			"Tier 1 Apps (with subdir 5 segments)",
			"/repo/apps/prod/myproject/subdir/myservice",
			[]string{"apps", "prod", "myproject", "subdir", "myservice"},
			"subdir-myservice-myproject",
		},
		{
			"Tier 1 Apps (3 segments fallback)",
			"/repo/apps/prod/myproject",
			[]string{"apps", "prod", "myproject"},
			"myproject",
		},
		{
			"Tier 2 Layered (not apps prefixed)",
			"/repo/values/mycluster/mytestapp",
			[]string{"values", "mycluster", "mytestapp"},
			"mytestapp-mycluster",
		},
		{"Tier 3 Flat (1 segment)", "/repo/mytestapp", []string{"mytestapp"}, "mytestapp"},
		{"Fallback empty path", "/", nil, "default"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := GenerateDefaultName(tc.appDir, tc.pathSegments)
			if tc.name == "Fallback empty path" {
				if err == nil {
					t.Fatal("expected error for filesystem root, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res != tc.expected {
				t.Errorf("expected %q, got %q", tc.expected, res)
			}
		})
	}
}

func TestBuildTemplateArgs(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "git" && args[3] == "--show-toplevel" {
				return []byte("/my/git/repo"), nil
			}
			if name == "git" && args[3] == "--show-prefix" {
				return []byte("apps/prod/myproject/mychart/"), nil
			}
			return nil, nil
		},
	}

	cfg := &app.Config{
		Chart:          "mychart",
		RepoURL:        "https://example.com/charts",
		TargetRevision: "1.2.3",
	}

	args, _, _, err := BuildTemplateArgs(
		context.Background(),
		"/my/git/repo/apps/prod/myproject/mychart",
		cfg,
		"1.33",
		true,
	)
	if err != nil {
		t.Fatalf("unexpected error building template args: %v", err)
	}

	expectedArgs := []string{
		"--namespace", "mychart-myproject",
		"template",
		"--include-crds",
		"--skip-tests", "--devel", "--kube-version", "1.33",
		"--version", "1.2.3",
		"--api-versions", "monitoring.coreos.com/v1",
		"mychart-myproject",
		"--repo", "https://example.com/charts", "mychart",
	}

	// Verify all expected arguments exist
	argStr := strings.Join(args, " ")
	expectedStr := strings.Join(expectedArgs, " ")
	if argStr != expectedStr {
		t.Errorf("expected args %q, got %q", expectedStr, argStr)
	}
}

func TestBuildTemplateArgs_ExtraValues(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "git" && args[3] == "--show-toplevel" {
				return []byte("/my/git/repo"), nil
			}
			if name == "git" && args[3] == "--show-prefix" {
				return []byte("apps/prod/myproject/mychart/"), nil
			}
			return nil, nil
		},
	}

	tempDir := t.TempDir()
	extraFile1 := filepath.Join(tempDir, "values-extra1.yaml")
	_ = os.WriteFile(extraFile1, []byte("key: value1\n"), 0600)

	cfg := &app.Config{
		Chart:          "mychart",
		RepoURL:        "https://example.com/charts",
		TargetRevision: "1.2.3",
		ExtraValues:    []string{"values-extra1.yaml"},
	}

	args, _, sopsRequired, err := BuildTemplateArgs(
		context.Background(),
		tempDir,
		cfg,
		"1.33",
		true,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if sopsRequired {
		t.Error("expected sopsRequired to be false, got true")
	}

	foundExtra := false
	for i, arg := range args {
		if arg == "-f" && filepath.Base(args[i+1]) == "values-extra1.yaml" {
			foundExtra = true
			break
		}
	}
	if !foundExtra {
		t.Errorf("expected extraValues file to be passed, but got args: %v", args)
	}
}

func TestBuildLegacyTemplateArgs(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "git" && args[3] == "--show-toplevel" {
				return []byte("/my/git/repo"), nil
			}
			return nil, nil
		},
	}

	cfg := &app.LegacyConfig{
		Namespace:       "custom-namespace",
		DeploymentName:  "custom-deployment",
		ChartVersion:    "2.0.0",
		ChartName:       "custom-chart-name",
		NamespaceCreate: "true",
		NamespaceInject: "true",
	}

	args, _, _, err := BuildLegacyTemplateArgs(
		context.Background(),
		"/my/git/repo/apps/prod/testapp",
		cfg,
		"1.34",
		true,
	)
	if err != nil {
		t.Fatalf("unexpected error building legacy template args: %v", err)
	}

	expectedArgs := []string{
		"--namespace", "custom-namespace",
		"template",
		"--include-crds",
		"--release-name", "--skip-tests", "--devel", "--kube-version", "1.34",
		"--version", "2.0.0",
		"--api-versions", "monitoring.coreos.com/v1",
		"custom-deployment",
		"custom-chart-name",
	}

	argStr := strings.Join(args, " ")
	expectedStr := strings.Join(expectedArgs, " ")
	if argStr != expectedStr {
		t.Errorf("expected args %q, got %q", expectedStr, argStr)
	}
}

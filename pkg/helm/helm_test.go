package helm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
	"github.com/panubo/pnbapp/pkg/app"
	"github.com/panubo/pnbapp/pkg/sops"
)

func TestVerifyVersion(t *testing.T) {
	t.Run("valid v3", func(t *testing.T) {
		testutil.NewStubRunner(t).On(
			"helm",
			func(...string) ([]byte, error) {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			},
			"version",
		)
		if err := VerifyVersion(context.Background()); err != nil {
			t.Errorf("expected no error, got %v", err)
		}
	})

	t.Run("invalid version", func(t *testing.T) {
		testutil.NewStubRunner(t).On(
			"helm",
			func(...string) ([]byte, error) {
				return []byte(`version.BuildInfo{Version:"v4.0.0"}`), nil
			},
			"version",
		)
		err := VerifyVersion(context.Background())
		if err == nil {
			t.Error("expected error for non-v3 version")
		}
		if !strings.Contains(err.Error(), "only helm v3 is supported") {
			t.Errorf("unexpected error message: %v", err)
		}
	})

	t.Run("missing binary", func(t *testing.T) {
		testutil.NewStubRunner(t).On(
			"helm",
			func(...string) ([]byte, error) {
				return nil, errors.New("executable file not found")
			},
			"version",
		)
		if err := VerifyVersion(context.Background()); err == nil {
			t.Error("expected error for missing helm binary")
		}
	})
}

func TestVerifySecretsPlugin(t *testing.T) {
	t.Run("secrets plugin installed", func(t *testing.T) {
		testutil.NewStubRunner(t).On(
			"helm",
			func(...string) ([]byte, error) { return []byte("secrets\t4.6.5\n"), nil },
			"plugin",
		)
		if err := VerifySecretsPlugin(context.Background()); err != nil {
			t.Errorf("expected no error, got %v", err)
		}
	})

	t.Run("secrets plugin missing", func(t *testing.T) {
		testutil.NewStubRunner(t).On(
			"helm",
			func(...string) ([]byte, error) { return []byte("diff\t3.15.11\n"), nil },
			"plugin",
		)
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

func TestVerifySopsDependencies(t *testing.T) {
	t.Run("sops and secrets plugin installed", func(t *testing.T) {
		r := testutil.NewStubRunner(t)
		r.On("sops", func(...string) ([]byte, error) {
			return []byte("sops 3.9.0\n"), nil
		}, "--version")
		r.On("helm", func(...string) ([]byte, error) {
			return []byte("secrets\t4.6.5\n"), nil
		}, "plugin")

		if err := VerifySopsDependencies(context.Background()); err != nil {
			t.Errorf("expected no error, got %v", err)
		}
	})

	t.Run("sops missing", func(t *testing.T) {
		r := testutil.NewStubRunner(t)
		r.On("sops", func(...string) ([]byte, error) {
			return nil, errors.New("executable file not found")
		}, "--version")
		r.On("helm", func(...string) ([]byte, error) {
			return []byte("secrets\t4.6.5\n"), nil
		}, "plugin")

		err := VerifySopsDependencies(context.Background())
		if err == nil || !strings.Contains(err.Error(), "sops binary not found") {
			t.Fatalf("expected sops-missing error, got %v", err)
		}
	})

	t.Run("secrets plugin missing", func(t *testing.T) {
		r := testutil.NewStubRunner(t)
		r.On("sops", func(...string) ([]byte, error) {
			return []byte("sops 3.9.0\n"), nil
		}, "--version")
		r.On("helm", func(...string) ([]byte, error) {
			return []byte("diff\t3.15.11\n"), nil
		}, "plugin")

		err := VerifySopsDependencies(context.Background())
		if err == nil || !strings.Contains(err.Error(), "helm 'secrets' plugin is not installed") {
			t.Fatalf("expected secrets-plugin-missing error, got %v", err)
		}
	})

	t.Run("both missing are reported", func(t *testing.T) {
		r := testutil.NewStubRunner(t)
		r.On("sops", func(...string) ([]byte, error) {
			return nil, errors.New("executable file not found")
		}, "--version")
		r.On("helm", func(...string) ([]byte, error) {
			return []byte("diff\t3.15.11\n"), nil
		}, "plugin")

		err := VerifySopsDependencies(context.Background())
		if err == nil {
			t.Fatal("expected error when both dependencies are missing")
		}
		if !strings.Contains(err.Error(), "sops binary not found") ||
			!strings.Contains(err.Error(), "helm 'secrets' plugin is not installed") {
			t.Errorf("expected both dependency errors, got %v", err)
		}
	})
}

func TestVerifyDiffPlugin(t *testing.T) {
	t.Run("valid diff version", func(t *testing.T) {
		testutil.NewStubRunner(t).On(
			"helm",
			func(...string) ([]byte, error) { return []byte("diff\t3.15.11\n"), nil },
			"plugin",
		)
		if err := VerifyDiffPlugin(context.Background()); err != nil {
			t.Errorf("expected no error, got %v", err)
		}
	})

	t.Run("invalid older diff version", func(t *testing.T) {
		testutil.NewStubRunner(t).On(
			"helm",
			func(...string) ([]byte, error) { return []byte("diff\t3.6.9\n"), nil },
			"plugin",
		)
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
		testutil.NewStubRunner(t).On(
			"helm",
			func(...string) ([]byte, error) { return []byte("secrets\t4.6.5\n"), nil },
			"plugin",
		)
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
		t.Parallel()
		path := filepath.Join(tempDir, "sops.yaml")
		if err := os.WriteFile(path, []byte("sops:\n  version: 3.7.3\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if !sops.IsSopsFile(path) {
			t.Error("expected IsSopsFile to return true")
		}
	})

	t.Run("standard file", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(tempDir, "normal.yaml")
		if err := os.WriteFile(path, []byte("key: value\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if sops.IsSopsFile(path) {
			t.Error("expected IsSopsFile to return false")
		}
	})

	t.Run("non existent", func(t *testing.T) {
		t.Parallel()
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
		wantErr      bool
	}{
		{
			name:         "Tier 1 Apps (standard 4 segments)",
			appDir:       "/repo/apps/prod/myproject/myservice",
			pathSegments: []string{"apps", "prod", "myproject", "myservice"},
			expected:     "myservice-myproject",
		},
		{
			name:         "Tier 1 Apps (with subdir 5 segments)",
			appDir:       "/repo/apps/prod/myproject/subdir/myservice",
			pathSegments: []string{"apps", "prod", "myproject", "subdir", "myservice"},
			expected:     "subdir-myservice-myproject",
		},
		{
			name:         "Tier 1 Apps (3 segments fallback)",
			appDir:       "/repo/apps/prod/myproject",
			pathSegments: []string{"apps", "prod", "myproject"},
			expected:     "myproject",
		},
		{
			name:         "Tier 2 Layered (not apps prefixed)",
			appDir:       "/repo/values/mycluster/mytestapp",
			pathSegments: []string{"values", "mycluster", "mytestapp"},
			expected:     "mytestapp-mycluster",
		},
		{
			name:         "Tier 3 Flat (1 segment)",
			appDir:       "/repo/mytestapp",
			pathSegments: []string{"mytestapp"},
			expected:     "mytestapp",
		},
		{
			name:         "Filesystem root",
			appDir:       "/",
			pathSegments: nil,
			wantErr:      true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res, err := GenerateDefaultName(tc.appDir, tc.pathSegments)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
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

// assertSubsequence verifies that every element of expected appears in args
// in order (interleaved with other elements), which is the behaviour-level
// guarantee the CLI needs without pinning the exact full argument list.
func assertSubsequence(t *testing.T, args []string, expected ...string) {
	t.Helper()
	pos := 0
	for _, arg := range args {
		if pos < len(expected) && arg == expected[pos] {
			pos++
		}
	}
	if pos != len(expected) {
		t.Errorf(
			"args %v missing subsequence %q (matched %d/%d)",
			args, expected, pos, len(expected),
		)
	}
}

func TestBuildTemplateArgs(t *testing.T) {
	testutil.NewStubRunner(t).
		On("git", func(...string) ([]byte, error) { return []byte("/my/git/repo"), nil },
			"rev-parse", "--show-toplevel").
		On("git", func(...string) ([]byte, error) {
			return []byte("apps/prod/myproject/mychart/"), nil
		}, "rev-parse", "--show-prefix")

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

	// Assert the behaviour-relevant argument subsequences instead of the
	// exact full argument list.
	assertSubsequence(t, args, "--namespace", "mychart-myproject", "template")
	assertSubsequence(t, args, "--include-crds")
	assertSubsequence(t, args, "--skip-tests", "--devel", "--kube-version", "1.33")
	assertSubsequence(t, args, "--version", "1.2.3")
	assertSubsequence(t, args, "--api-versions", "monitoring.coreos.com/v1")
	assertSubsequence(t, args, "mychart-myproject")
	assertSubsequence(t, args, "--repo", "https://example.com/charts", "mychart")
}

func TestBuildTemplateArgs_ChartSources(t *testing.T) {
	t.Run("OCI registry", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte("/my/git/repo"), nil },
				"rev-parse", "--show-toplevel").
			On("git", func(...string) ([]byte, error) {
				return []byte("apps/prod/myproject/mychart/"), nil
			}, "rev-parse", "--show-prefix")

		cfg := &app.Config{Chart: "mychart", RepoURL: "myregistry.example.com/charts"}
		args, _, _, err := BuildTemplateArgs(context.Background(), "/my/chart", cfg, "1.33", true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		assertSubsequence(t, args, "oci://myregistry.example.com/charts/mychart")
	})

	t.Run("Local chart path", func(t *testing.T) {
		tempDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(tempDir, "charts", "mychart"), 0700); err != nil {
			t.Fatal(err)
		}

		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte(tempDir), nil },
				"rev-parse", "--show-toplevel").
			On("git", func(...string) ([]byte, error) {
				return []byte("apps/prod/myproject/mychart/"), nil
			}, "rev-parse", "--show-prefix")

		cfg := &app.Config{Chart: "mychart"}
		args, _, _, err := BuildTemplateArgs(context.Background(), tempDir, cfg, "1.33", true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		assertSubsequence(t, args, filepath.Join(tempDir, "charts", "mychart"))
	})

	t.Run("Local chart missing", func(t *testing.T) {
		tempDir := t.TempDir()

		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte(tempDir), nil },
				"rev-parse", "--show-toplevel").
			On("git", func(...string) ([]byte, error) {
				return []byte("apps/prod/myproject/mychart/"), nil
			}, "rev-parse", "--show-prefix")

		cfg := &app.Config{Chart: "mychart"}
		_, _, _, err := BuildTemplateArgs(context.Background(), tempDir, cfg, "1.33", true)
		if err == nil {
			t.Fatal("expected error for missing local chart, got nil")
		}
		if !strings.Contains(err.Error(), "target chart doesn't exist at local path") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestBuildTemplateArgs_ValuesFiles(t *testing.T) {
	t.Run("Extra values file", func(t *testing.T) {
		tempDir := t.TempDir()
		extraFile := filepath.Join(tempDir, "values-extra1.yaml")
		if err := os.WriteFile(extraFile, []byte("key: value1\n"), 0600); err != nil {
			t.Fatal(err)
		}

		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte(tempDir), nil },
				"rev-parse", "--show-toplevel").
			On("git", func(...string) ([]byte, error) {
				return []byte("apps/prod/myproject/mychart/"), nil
			}, "rev-parse", "--show-prefix")

		cfg := &app.Config{
			Chart:       "mychart",
			RepoURL:     "https://example.com/charts",
			ExtraValues: []string{"values-extra1.yaml"},
		}

		args, _, sopsRequired, err := BuildTemplateArgs(
			context.Background(), tempDir, cfg, "1.33", true,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if sopsRequired {
			t.Error("expected sopsRequired to be false, got true")
		}
		assertSubsequence(t, args, "-f", extraFile)
	})

	t.Run("Extra values file missing", func(t *testing.T) {
		tempDir := t.TempDir()

		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte(tempDir), nil },
				"rev-parse", "--show-toplevel").
			On("git", func(...string) ([]byte, error) {
				return []byte("apps/prod/myproject/mychart/"), nil
			}, "rev-parse", "--show-prefix")

		cfg := &app.Config{
			Chart:       "mychart",
			RepoURL:     "https://example.com/charts",
			ExtraValues: []string{"values-missing.yaml"},
		}

		_, _, _, err := BuildTemplateArgs(context.Background(), tempDir, cfg, "1.33", true)
		if err == nil {
			t.Fatal("expected error for missing extraValues file, got nil")
		}
		if !strings.Contains(err.Error(), "extraValues file does not exist") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("SOPS values with decryption enabled", func(t *testing.T) {
		tempDir := t.TempDir()
		secretPath := filepath.Join(tempDir, "secrets.yaml")
		if err := os.WriteFile(
			secretPath, []byte("sops:\n  version: 3.7.3\nkey: ENC[AES256_GCM,data:x]\n"), 0600,
		); err != nil {
			t.Fatal(err)
		}

		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte(tempDir), nil },
				"rev-parse", "--show-toplevel").
			On("git", func(...string) ([]byte, error) {
				return []byte("apps/prod/myproject/mychart/"), nil
			}, "rev-parse", "--show-prefix")

		cfg := &app.Config{Chart: "mychart", RepoURL: "https://example.com/charts"}
		args, _, sopsRequired, err := BuildTemplateArgs(
			context.Background(), tempDir, cfg, "1.33", true,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if sopsRequired {
			t.Error("expected sopsRequired to be false when SOPS is enabled")
		}
		assertSubsequence(t, args, "-f", "secrets://"+secretPath)
	})

	t.Run("SOPS values with decryption disabled", func(t *testing.T) {
		tempDir := t.TempDir()
		secretPath := filepath.Join(tempDir, "secrets.yaml")
		if err := os.WriteFile(
			secretPath, []byte("sops:\n  version: 3.7.3\nkey: ENC[AES256_GCM,data:x]\n"), 0600,
		); err != nil {
			t.Fatal(err)
		}

		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte(tempDir), nil },
				"rev-parse", "--show-toplevel").
			On("git", func(...string) ([]byte, error) {
				return []byte("apps/prod/myproject/mychart/"), nil
			}, "rev-parse", "--show-prefix")

		cfg := &app.Config{Chart: "mychart", RepoURL: "https://example.com/charts"}
		args, tempFiles, sopsRequired, err := BuildTemplateArgs(
			context.Background(), tempDir, cfg, "1.33", false,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !sopsRequired {
			t.Error("expected sopsRequired to be true when SOPS is disabled")
		}
		// The fake-cleaned temp file must be used, and tracked for cleanup.
		if len(tempFiles) != 1 {
			t.Fatalf("expected 1 temp file, got %v", tempFiles)
		}
		assertSubsequence(t, args, "-f", tempFiles[0])
		data, err := os.ReadFile(tempFiles[0])
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "sops:") {
			t.Errorf("expected sops key to be cleaned from temp file, got: %s", data)
		}
	})

	t.Run("SkipCrds omits include-crds", func(t *testing.T) {
		skip := true
		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte("/my/git/repo"), nil },
				"rev-parse", "--show-toplevel").
			On("git", func(...string) ([]byte, error) {
				return []byte("apps/prod/myproject/mychart/"), nil
			}, "rev-parse", "--show-prefix")

		cfg := &app.Config{
			Chart:                 "mychart",
			RepoURL:               "https://example.com/charts",
			AdditionalHelmOptions: &app.AdditionalHelmOptions{SkipCrds: &skip},
		}

		args, _, _, err := BuildTemplateArgs(
			context.Background(), "/my/git/repo/apps/prod/myproject/mychart", cfg, "1.33", true,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, arg := range args {
			if arg == "--include-crds" {
				t.Errorf("expected --include-crds to be omitted with skipCrds=true, got %v", args)
			}
		}
	})
}

func TestBuildLegacyTemplateArgs(t *testing.T) {
	testutil.NewStubRunner(t).
		On("git", func(...string) ([]byte, error) { return []byte("/my/git/repo"), nil },
			"rev-parse", "--show-toplevel")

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

	assertSubsequence(t, args, "--namespace", "custom-namespace", "template")
	assertSubsequence(t, args, "--include-crds")
	assertSubsequence(
		t,
		args,
		"--release-name",
		"--skip-tests",
		"--devel",
		"--kube-version",
		"1.34",
	)
	assertSubsequence(t, args, "--version", "2.0.0")
	assertSubsequence(t, args, "--api-versions", "monitoring.coreos.com/v1")
	assertSubsequence(t, args, "custom-deployment")
	assertSubsequence(
		t,
		args,
		filepath.Join("/my/git/repo/apps/prod/testapp", "custom-chart-name"),
	)
}

func TestBuildLegacyTemplateArgs_RelativeChartPath(t *testing.T) {
	testutil.NewStubRunner(t).
		On("git", func(...string) ([]byte, error) { return []byte("/my/git/repo"), nil },
			"rev-parse", "--show-toplevel")

	appDir := "/my/git/repo/apps/myapp"
	args, _, _, err := BuildLegacyTemplateArgs(
		context.Background(),
		appDir,
		&app.LegacyConfig{ChartName: "../../charts/mychart"},
		"1.34",
		true,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := filepath.Clean(filepath.Join(appDir, "../../charts/mychart"))
	assertSubsequence(t, args, want)
}

func TestBuildLegacyTemplateArgs_RemoteChartReference(t *testing.T) {
	testutil.NewStubRunner(t).
		On("git", func(...string) ([]byte, error) { return []byte("/my/git/repo"), nil },
			"rev-parse", "--show-toplevel")

	args, _, _, err := BuildLegacyTemplateArgs(
		context.Background(),
		"/my/git/repo/apps/myapp",
		&app.LegacyConfig{ChartName: "panubo/staticsite"},
		"1.34",
		true,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertSubsequence(t, args, "panubo/staticsite")
}

func TestBuildLegacyTemplateArgs_Defaults(t *testing.T) {
	testutil.NewStubRunner(t).
		On("git", func(...string) ([]byte, error) { return []byte("/my/git/repo"), nil },
			"rev-parse", "--show-toplevel")

	// No Namespace / DeploymentName / ChartName: all fall back to app/env names
	// and the charts/ root path.
	cfg := &app.LegacyConfig{}

	args, _, _, err := BuildLegacyTemplateArgs(
		context.Background(),
		"/my/git/repo/apps/prod/testapp",
		cfg,
		"",
		true,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertSubsequence(t, args, "--namespace", "testapp-prod", "template")
	assertSubsequence(t, args, "--kube-version", DefaultK8sVersion)
	assertSubsequence(t, args, "testapp-prod")
	assertSubsequence(t, args, filepath.Join("/my/git/repo", "charts", "testapp"))
}

func TestBuildLegacyTemplateArgs_ForceSecrets(t *testing.T) {
	t.Run("SOPS enabled", func(t *testing.T) {
		tempDir := t.TempDir()
		secretPath := filepath.Join(tempDir, "secrets-prod.yaml")
		if err := os.WriteFile(secretPath, []byte("key: value\n"), 0600); err != nil {
			t.Fatal(err)
		}

		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte(tempDir), nil },
				"rev-parse", "--show-toplevel")

		args, _, sopsRequired, err := BuildLegacyTemplateArgs(
			context.Background(), tempDir, &app.LegacyConfig{}, "1.34", true,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if sopsRequired {
			t.Error("expected sopsRequired to be false when SOPS is enabled")
		}
		// Legacy semantics: secrets*.yaml is always passed via secrets:// even
		// though this file is not SOPS-encrypted.
		assertSubsequence(t, args, "-f", "secrets://"+secretPath)
	})

	t.Run("SOPS disabled", func(t *testing.T) {
		tempDir := t.TempDir()
		secretPath := filepath.Join(tempDir, "secrets-prod.yaml")
		if err := os.WriteFile(secretPath, []byte("key: value\n"), 0600); err != nil {
			t.Fatal(err)
		}

		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte(tempDir), nil },
				"rev-parse", "--show-toplevel")

		args, _, sopsRequired, err := BuildLegacyTemplateArgs(
			context.Background(), tempDir, &app.LegacyConfig{}, "1.34", false,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !sopsRequired {
			t.Error("expected sopsRequired to be true when SOPS is disabled")
		}
		found := false
		for i, arg := range args {
			if arg == "-f" && i+1 < len(args) && args[i+1] != "secrets://"+secretPath {
				found = true
			}
		}
		if !found {
			t.Errorf("expected secrets file to not use secrets:// scheme, got %v", args)
		}
	})
}

func TestBuildInstallArgs(t *testing.T) {
	t.Run("upgrade install with create namespace", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte("/my/git/repo"), nil },
				"rev-parse", "--show-toplevel").
			On("git", func(...string) ([]byte, error) {
				return []byte("apps/prod/myproject/mychart/"), nil
			}, "rev-parse", "--show-prefix")

		cfg := &app.Config{Chart: "mychart", RepoURL: "https://example.com/charts"}
		args, _, _, err := BuildInstallArgs(
			context.Background(),
			"/my/git/repo/apps/prod/myproject/mychart",
			cfg,
			true,
			false,
			true,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		assertSubsequence(t, args, "upgrade", "--install", "--devel", "--create-namespace")
		assertSubsequence(t, args, "--repo", "https://example.com/charts", "mychart")
	})

	t.Run("diff mode omits create namespace", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte("/my/git/repo"), nil },
				"rev-parse", "--show-toplevel").
			On("git", func(...string) ([]byte, error) {
				return []byte("apps/prod/myproject/mychart/"), nil
			}, "rev-parse", "--show-prefix")

		cfg := &app.Config{Chart: "mychart", RepoURL: "https://example.com/charts"}
		args, _, _, err := BuildInstallArgs(
			context.Background(), "/my/git/repo/apps/prod/myproject/mychart", cfg, true, true, true,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		assertSubsequence(t, args, "diff", "upgrade", "--install")
		for _, arg := range args {
			if arg == "--create-namespace" {
				t.Errorf("expected --create-namespace to be omitted in diff mode, got %v", args)
			}
		}
	})

	t.Run("OCI registry", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("git", func(...string) ([]byte, error) { return []byte("/my/git/repo"), nil },
				"rev-parse", "--show-toplevel").
			On("git", func(...string) ([]byte, error) {
				return []byte("apps/prod/myproject/mychart/"), nil
			}, "rev-parse", "--show-prefix")

		cfg := &app.Config{Chart: "mychart", RepoURL: "myregistry.example.com/charts"}
		args, _, _, err := BuildInstallArgs(
			context.Background(),
			"/my/git/repo/apps/prod/myproject/mychart",
			cfg,
			true,
			false,
			false,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		assertSubsequence(t, args, "oci://myregistry.example.com/charts/mychart")
	})
}

func TestCompareSemver(t *testing.T) {
	tests := []struct {
		v1, v2 string
		want   bool
	}{
		{"3.7.0", "3.7.0", true},
		{"3.7.1", "3.7.0", true},
		{"3.6.9", "3.7.0", false},
		{"4.0.0", "3.7.0", true},
		{"v3.7.0", "3.7.0", true},
		{"3.7", "3.7.0", true},
		{"3.7.0.1", "3.7.0", true},
		{"3.7.10", "3.7.9", true},
	}
	for _, tc := range tests {
		t.Run(tc.v1+" >= "+tc.v2, func(t *testing.T) {
			t.Parallel()
			if got := compareSemver(tc.v1, tc.v2); got != tc.want {
				t.Errorf("compareSemver(%q, %q) = %v, want %v", tc.v1, tc.v2, got, tc.want)
			}
		})
	}
}

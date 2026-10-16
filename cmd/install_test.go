package cmd

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

// TestInstallCmdHelp verifies the long-form help text is present and covers
// the documented prerequisites and usage examples.
func TestInstallCmdHelp(t *testing.T) {
	help := (&InstallCmd{}).Help()
	if help == "" {
		t.Fatal("expected non-empty help text")
	}
	for _, want := range []string{
		"Description:",
		"Prerequisites:",
		"helm v3",
		"helm 'secrets' plugin",
		"helm 'diff' plugin",
		"git",
		"Examples:",
		"pnbapp install",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help text missing %q", want)
		}
	}
}

// newInstallEnv creates a temp app dir with the given config content and the
// standard helm/git pre-flight handlers.
func newInstallEnv(t *testing.T, cfgContent string) (*testutil.StubRunner, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(dir, "config.yaml"), []byte(cfgContent), 0600,
	); err != nil {
		t.Fatal(err)
	}
	r := testutil.NewStubRunner(t).HelmGitDefaults(t.TempDir(), "apps/prod/test-app/")
	return r, dir
}

func TestInstallCmdRun_Success(t *testing.T) {
	r, dir := newInstallEnv(
		t, "chart: mychart\nrepoURL: https://example.com/charts\nx-image-tag-path: image.tag\n",
	)
	r.OnStream("helm", func(io.Writer, io.Writer, io.Reader, ...string) error {
		return nil
	}, "upgrade", "--install")

	cmd := &InstallCmd{Path: dir, ImageTag: "v1.5.0-install", CreateNamespace: true}
	if err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	helmCall, ok := r.CallMatching("helm", "upgrade", "--install")
	if !ok {
		t.Fatalf("expected helm upgrade --install to be executed, got: %+v", r.Calls)
	}
	if !containsToken(helmCall.Args, "--create-namespace") {
		t.Errorf("expected --create-namespace to be passed, got %v", helmCall.Args)
	}
	if !hasFlagWithValue(helmCall.Args, "--set", "image.tag=v1.5.0-install") {
		t.Errorf("expected image tag set argument to be passed, got %v", helmCall.Args)
	}
}

func TestInstallCmdRun_Diff(t *testing.T) {
	r, dir := newInstallEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	r.OnStream("helm", func(io.Writer, io.Writer, io.Reader, ...string) error {
		return nil
	}, "diff", "upgrade")

	cmd := &InstallCmd{Path: dir, Diff: true, CreateNamespace: true}
	if err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	helmCall, ok := r.CallMatching("helm", "diff", "upgrade", "--install")
	if !ok {
		t.Fatalf("expected helm diff upgrade --install to be executed, got: %+v", r.Calls)
	}
	if containsToken(helmCall.Args, "--create-namespace") {
		t.Errorf("expected --create-namespace to be omitted during helm diff, got %v",
			helmCall.Args)
	}
}

func TestInstallCmdRun_Reinstall(t *testing.T) {
	r, dir := newInstallEnv(
		t, "chart: mychart\nrepoURL: https://example.com/charts\nx-image-tag-path: image.tag\n",
	)
	r.On("helm", func(...string) ([]byte, error) {
		return []byte(`{"image": {"tag": "v2.0.0-reinstalled"}}`), nil
	}, "get", "values")
	r.OnStream("helm", func(io.Writer, io.Writer, io.Reader, ...string) error {
		return nil
	}, "upgrade", "--install")

	cmd := &InstallCmd{Path: dir, Reinstall: true}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, ok := r.CallMatching("helm", "get", "values"); !ok {
		t.Error("expected helm get values to be executed during reinstall")
	}
	helmCall, ok := r.CallMatching("helm", "upgrade", "--install")
	if !ok {
		t.Fatalf("expected helm upgrade --install to be executed, got: %+v", r.Calls)
	}
	if !hasFlagWithValue(helmCall.Args, "--set", "image.tag=v2.0.0-reinstalled") {
		t.Errorf("expected reinstall tag to be propagated, got %v", helmCall.Args)
	}
}

func TestInstallCmdRun_AdditionalArgs(t *testing.T) {
	r, dir := newInstallEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	r.OnStream("helm", func(io.Writer, io.Writer, io.Reader, ...string) error {
		return nil
	}, "upgrade", "--install")

	cmd := &InstallCmd{Path: dir, AdditionalArgs: "--timeout 300s --no-hooks"}
	if err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	helmCall, ok := r.CallMatching("helm", "upgrade", "--install")
	if !ok {
		t.Fatalf("expected helm upgrade --install to be executed, got: %+v", r.Calls)
	}
	for _, expected := range []string{"--timeout", "300s", "--no-hooks"} {
		if !containsToken(helmCall.Args, expected) {
			t.Errorf("expected %q in helm arguments, got %v", expected, helmCall.Args)
		}
	}
}

func TestInstallCmdRun_AdditionalArgsIgnoredInDiffMode(t *testing.T) {
	r, dir := newInstallEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	r.OnStream("helm", func(io.Writer, io.Writer, io.Reader, ...string) error {
		return nil
	}, "diff", "upgrade")

	cmd := &InstallCmd{Path: dir, Diff: true, AdditionalArgs: "--timeout 300s"}
	if err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	helmCall, ok := r.CallMatching("helm", "diff", "upgrade", "--install")
	if !ok {
		t.Fatalf("expected helm diff upgrade --install to be executed, got: %+v", r.Calls)
	}
	if containsToken(helmCall.Args, "--timeout") {
		t.Errorf("expected additional args to be ignored in diff mode, got %v", helmCall.Args)
	}
}

func TestInstallCmdRun_LegacyK8sContextFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(dir, "config.sh"),
		[]byte("K8S_CONTEXT=\"expected-cluster\"\n"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	testutil.NewStubRunner(t).
		HelmGitDefaults(t.TempDir(), "apps/prod/test-app/").
		On("kubectl", func(...string) ([]byte, error) {
			return []byte(`{"clusters":[{"name":"actual-cluster"}]}`), nil
		}, "config", "view")

	cmd := &InstallCmd{Path: dir}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected error due to cluster mismatch, got nil")
	}
	if !strings.Contains(err.Error(), "does not match configured cluster") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestInstallCmdRun_LegacyK8sContextSkip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(dir, "config.sh"),
		[]byte("K8S_CONTEXT=\"expected-cluster\"\n"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	r := testutil.NewStubRunner(t).HelmGitDefaults(t.TempDir(), "apps/prod/test-app/")
	r.OnStream("helm", func(io.Writer, io.Writer, io.Reader, ...string) error {
		return nil
	}, "upgrade", "--install")

	cmd := &InstallCmd{Path: dir, ServerCheck: boolPtr(false)}
	if err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstallCmdRun_XK8sServerFailure(t *testing.T) {
	_, dir := newInstallEnv(
		t, "chart: mychart\nrepoURL: https://example.com/charts\nx-k8s-server: expected-cluster\n",
	)
	testutil.NewStubRunner(t).
		HelmGitDefaults(t.TempDir(), "apps/prod/test-app/").
		On("kubectl", func(...string) ([]byte, error) {
			return []byte(`{"clusters":[{"name":"actual-cluster"}]}`), nil
		}, "config", "view")

	cmd := &InstallCmd{Path: dir}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected error due to cluster mismatch, got nil")
	}
	if !strings.Contains(err.Error(), "does not match configured cluster") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestInstallCmdRun_XK8sServerSkip(t *testing.T) {
	r, dir := newInstallEnv(
		t, "chart: mychart\nrepoURL: https://example.com/charts\nx-k8s-server: expected-cluster\n",
	)
	r.OnStream("helm", func(io.Writer, io.Writer, io.Reader, ...string) error {
		return nil
	}, "upgrade", "--install")

	cmd := &InstallCmd{Path: dir, ServerCheck: boolPtr(false)}
	if err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstallCmdRun_XK8sServerMatch(t *testing.T) {
	_, dir := newInstallEnv(
		t, "chart: mychart\nrepoURL: https://example.com/charts\nx-k8s-server: expected-cluster\n",
	)
	testutil.NewStubRunner(t).
		HelmGitDefaults(t.TempDir(), "apps/prod/test-app/").
		On("kubectl", func(...string) ([]byte, error) {
			return []byte(`{"clusters":[{"name":"expected-cluster"}]}`), nil
		}, "config", "view").
		OnStream("helm", func(io.Writer, io.Writer, io.Reader, ...string) error {
			return nil
		}, "upgrade", "--install")

	cmd := &InstallCmd{Path: dir}
	if err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("expected cluster check to pass for matching cluster, got: %v", err)
	}
}

func TestCheckCurrentK8sClusterName(t *testing.T) {
	t.Run("no cluster configuration", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("kubectl", func(...string) ([]byte, error) {
				return []byte(`{"clusters":[]}`), nil
			}, "config", "view")

		err := checkCurrentK8sClusterName(context.Background(), "expected-cluster")
		if err == nil {
			t.Fatal("expected error for empty cluster list, got nil")
		}
		if !strings.Contains(err.Error(), "no cluster configuration found") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("kubectl failure", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("kubectl", func(...string) ([]byte, error) {
				return nil, io.ErrUnexpectedEOF
			}, "config", "view")

		if err := checkCurrentK8sClusterName(context.Background(), "expected-cluster"); err == nil {
			t.Fatal("expected error for kubectl failure, got nil")
		}
	})

	t.Run("invalid JSON", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("kubectl", func(...string) ([]byte, error) {
				return []byte("not json"), nil
			}, "config", "view")

		if err := checkCurrentK8sClusterName(context.Background(), "expected-cluster"); err == nil {
			t.Fatal("expected error for invalid JSON, got nil")
		}
	})
}

func TestGetInClusterImageTag(t *testing.T) {
	t.Run("valid nested path", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("helm", func(...string) ([]byte, error) {
				return []byte(`{"image":{"tag":"v9.9.9"}}`), nil
			}, "get", "values")

		tag, err := getInClusterImageTag(context.Background(), "ns", "rel", "image.tag")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if tag != "v9.9.9" {
			t.Errorf("expected tag v9.9.9, got %q", tag)
		}
	})

	t.Run("path not found in values", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("helm", func(...string) ([]byte, error) {
				return []byte(`{"image":{"tag":"v9.9.9"}}`), nil
			}, "get", "values")

		_, err := getInClusterImageTag(context.Background(), "ns", "rel", "docker.tag")
		if err == nil {
			t.Fatal("expected error for missing image tag path, got nil")
		}
		if !strings.Contains(err.Error(), "not found in-cluster") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("path resolves to nil", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("helm", func(...string) ([]byte, error) {
				return []byte(`{"image":{"tag":null}}`), nil
			}, "get", "values")

		_, err := getInClusterImageTag(context.Background(), "ns", "rel", "image.tag")
		if err == nil {
			t.Fatal("expected error for nil image tag, got nil")
		}
		if !strings.Contains(err.Error(), "resolved to nil") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("non-string value", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("helm", func(...string) ([]byte, error) {
				return []byte(`{"image":{"tag":12345}}`), nil
			}, "get", "values")

		tag, err := getInClusterImageTag(context.Background(), "ns", "rel", "image.tag")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if tag != "12345" {
			t.Errorf("expected tag 12345, got %q", tag)
		}
	})

	t.Run("helm get values failure", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("helm", func(...string) ([]byte, error) {
				return nil, io.ErrUnexpectedEOF
			}, "get", "values")

		if _, err := getInClusterImageTag(
			context.Background(),
			"ns",
			"rel",
			"image.tag",
		); err == nil {
			t.Fatal("expected error for helm get values failure, got nil")
		}
	})
}

func TestInstallCmdRun_ReinstallWithTagPathErrors(t *testing.T) {
	t.Run("modern config without x-image-tag-path", func(t *testing.T) {
		_, dir := newInstallEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")

		cmd := &InstallCmd{Path: dir, Reinstall: true}
		err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
		if err == nil {
			t.Fatal("expected error for --reinstall without x-image-tag-path, got nil")
		}
		if !strings.Contains(err.Error(), "x-image-tag-path not configured") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("legacy config without IMAGE_TAG_PATH", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(
			filepath.Join(dir, "config.sh"), []byte("CHART_NAME=\"my-chart\"\n"), 0600,
		); err != nil {
			t.Fatal(err)
		}
		testutil.NewStubRunner(t).HelmGitDefaults(t.TempDir(), "apps/prod/test-app/")

		cmd := &InstallCmd{Path: dir, Reinstall: true}
		err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
		if err == nil {
			t.Fatal("expected error for --reinstall without IMAGE_TAG_PATH, got nil")
		}
		if !strings.Contains(err.Error(), "IMAGE_TAG_PATH not found") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestInstallCmdRun_ImageTagRequired(t *testing.T) {
	_, dir := newInstallEnv(
		t, "chart: mychart\nrepoURL: https://example.com/charts\nx-image-tag-path: image.tag\n",
	)

	cmd := &InstallCmd{Path: dir}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if !errors.Is(err, ErrImageTagRequired) {
		t.Fatalf("expected ErrImageTagRequired, got %v", err)
	}
}

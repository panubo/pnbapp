package cmd

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

func TestArgsNeedSops(t *testing.T) {
	if !argsNeedSops([]string{"-f", "secrets://values.yaml"}) {
		t.Error("expected secrets:// argument to require SOPS")
	}
	if argsNeedSops([]string{"-f", "values.yaml"}) {
		t.Error("expected plain values argument not to require SOPS")
	}
}

// newTemplateEnvWithoutSopsDeps creates a template test environment that stubs
// only helm version and git, deliberately leaving sops/helm-secrets missing.
func newTemplateEnvWithoutSopsDeps(
	t *testing.T,
	cfgContent string,
) (*testutil.StubRunner, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "apps", "prod", "test-app")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(dir, "config.yaml"), []byte(cfgContent), 0o600,
	); err != nil {
		t.Fatal(err)
	}

	r := testutil.NewStubRunner(t).
		On("helm", func(...string) ([]byte, error) {
			return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
		}, "version").
		On("git", func(...string) ([]byte, error) {
			return []byte(root), nil
		}, "rev-parse", "--show-toplevel").
		On("git", func(...string) ([]byte, error) {
			return []byte("apps/prod/test-app/"), nil
		}, "rev-parse", "--show-prefix")
	return r, dir
}

func TestTemplateCmdRun_PlaintextDoesNotRequireSopsDeps(t *testing.T) {
	r, dir := newTemplateEnvWithoutSopsDeps(
		t, "chart: mychart\nrepoURL: https://example.com/charts\n",
	)
	helmTemplateStream(r, podManifest)

	cmd := &TemplateCmd{Path: dir}
	if err := cmd.Run(&Globals{
		Sops: true, Stdout: io.Discard, Stderr: io.Discard,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, ok := r.CallMatching("sops"); ok {
		t.Error("sops must not be checked for plaintext values")
	}
	if _, ok := r.CallMatching("helm", "plugin"); ok {
		t.Error("helm plugins must not be checked for plaintext values")
	}
}

func TestTemplateCmdRun_SopsDisabledDoesNotRequireSopsDeps(t *testing.T) {
	r, dir := newTemplateEnvWithoutSopsDeps(
		t, "chart: mychart\nrepoURL: https://example.com/charts\n",
	)
	if err := os.WriteFile(
		filepath.Join(dir, "secrets.yaml"),
		[]byte("sops:\n  version: 3.7.3\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	helmTemplateStream(r, podManifest)

	var stderr strings.Builder
	cmd := &TemplateCmd{Path: dir}
	if err := cmd.Run(&Globals{
		Sops: false, Stdout: io.Discard, Stderr: &stderr,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, ok := r.CallMatching("sops"); ok {
		t.Error("sops must not be checked when --no-sops is active")
	}
	if _, ok := r.CallMatching("helm", "plugin"); ok {
		t.Error("helm plugins must not be checked when --no-sops is active")
	}
	if !strings.Contains(stderr.String(), "SOPS decryption was required but SOPS is disabled") {
		t.Errorf("expected SOPS-disabled warning, got %q", stderr.String())
	}
}

func TestTemplateCmdRun_EncryptedValuesRequireBothSopsDeps(t *testing.T) {
	r, dir := newTemplateEnvWithoutSopsDeps(
		t, "chart: mychart\nrepoURL: https://example.com/charts\n",
	)
	if err := os.WriteFile(
		filepath.Join(dir, "secrets.yaml"),
		[]byte("sops:\n  version: 3.7.3\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	r.On("sops", func(...string) ([]byte, error) {
		return nil, errors.New("executable file not found")
	}, "--version")
	r.On("helm", func(...string) ([]byte, error) {
		return []byte("diff\t3.15.11\n"), nil
	}, "plugin")

	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Sops: true, Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected missing SOPS dependencies error")
	}
	if !strings.Contains(err.Error(), "sops binary not found") ||
		!strings.Contains(err.Error(), "helm 'secrets' plugin is not installed") {
		t.Errorf("expected both missing dependency errors, got %v", err)
	}
	if _, ok := r.CallMatching("helm", "template"); ok {
		t.Error("helm template must not run when SOPS dependencies are missing")
	}
}

func TestTemplateCmdRun_EncryptedExtrasRequireBothSopsDeps(t *testing.T) {
	r, dir := newTemplateEnvWithoutSopsDeps(t, `
chart: mychart
repoURL: https://example.com/charts
extrasDir: true
x-sops-extras: true
`)
	extrasDir := filepath.Join(dir, "extras")
	if err := os.MkdirAll(extrasDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(extrasDir, "secret.yaml"),
		[]byte("sops:\n  version: 3.7.3\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	r.On("sops", func(...string) ([]byte, error) {
		return nil, errors.New("executable file not found")
	}, "--version")
	r.On("helm", func(...string) ([]byte, error) {
		return []byte("diff\t3.15.11\n"), nil
	}, "plugin")

	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Sops: true, Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected missing SOPS dependencies error")
	}
	if !strings.Contains(err.Error(), "sops binary not found") ||
		!strings.Contains(err.Error(), "helm 'secrets' plugin is not installed") {
		t.Errorf("expected both missing dependency errors, got %v", err)
	}
	if _, ok := r.CallMatching("helm", "template"); ok {
		t.Error("helm template must not run when SOPS dependencies are missing")
	}
}

func TestInstallCmdRun_PlaintextDoesNotRequireSecretsPlugin(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "apps", "prod", "test-app")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(dir, "config.yaml"),
		[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}

	r := testutil.NewStubRunner(t).
		On("helm", func(...string) ([]byte, error) {
			return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
		}, "version").
		// Only the diff plugin is installed: if a secrets check is made, it
		// will fail this test.
		On("helm", func(...string) ([]byte, error) {
			return []byte("diff\t3.15.11\n"), nil
		}, "plugin").
		On("git", func(...string) ([]byte, error) {
			return []byte(root), nil
		}, "rev-parse", "--show-toplevel").
		On("git", func(...string) ([]byte, error) {
			return []byte("apps/prod/test-app/"), nil
		}, "rev-parse", "--show-prefix")
	r.OnStream("helm", func(io.Writer, io.Writer, io.Reader, ...string) error {
		return nil
	}, "upgrade", "--install")

	cmd := &InstallCmd{Path: dir, CreateNamespace: true}
	if err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := r.CallMatching("sops"); ok {
		t.Error("sops must not be checked for plaintext values")
	}
}

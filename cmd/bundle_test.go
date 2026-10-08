package cmd

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

// writeBundleConfig writes a .pnbapp-bundle.yaml into dir and returns its path.
func writeBundleConfig(t *testing.T, dir, content string) string {
	t.Helper()
	path := filepath.Join(dir, bundleConfigFileName)
	// #nosec G306 -- test fixture file inside t.TempDir
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const bundleConfigFileName = ".pnbapp-bundle.yaml"

// setupBundleSource creates a bundle source dir with an encrypted-enabled
// config and one first-level raw manifest. It returns the source dir.
func setupBundleSource(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	writeBundleConfig(t, src, "repo: registry.example.com/acme/bundle\n"+
		"encryption:\n  sops:\n    kms_key: arn:aws:kms:us-east-1:123:key/abc\n")
	// #nosec G306 -- test fixture file
	_ = os.WriteFile(filepath.Join(src, "extra.yaml"),
		[]byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: extra\n"), 0o600)
	return src
}

func mockCraneTag(t *testing.T, r *testutil.Runner, tag string) {
	t.Helper()
	fakeToolOnPath(t, "crane")
	r.On("crane", func(...string) ([]byte, error) {
		return []byte(tag + "\n"), nil
	}, "ls")
}

// fakeToolOnPath places a dummy executable named `tool` on PATH so that the
// bundle package's real exec.LookPath discovery succeeds. The actual command
// output still comes from the mock runner; this only satisfies discovery.
func fakeToolOnPath(t *testing.T, tool string) {
	t.Helper()
	binDir := t.TempDir()
	// #nosec G306 -- dummy executable fixture
	if err := os.WriteFile(filepath.Join(binDir, tool), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestBundlePushCmdRun_UnencryptedSecretsBlocked(t *testing.T) {
	src := t.TempDir()
	writeBundleConfig(t, src, "repo: registry.example.com/acme/bundle\n")
	// #nosec G306 -- test fixture file
	_ = os.WriteFile(filepath.Join(src, "secret.yaml"),
		[]byte("apiVersion: v1\nkind: Secret\nmetadata:\n  name: s\n"), 0o600)

	r := testutil.NewRunner(t)
	mockCraneTag(t, r, "3")

	var stdout bytes.Buffer
	cmd := &BundlePushCmd{Path: src, ConfigPath: filepath.Join(src, bundleConfigFileName)}
	err := cmd.Run(&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "encryption is disabled") {
		t.Fatalf("expected unencrypted-secret error, got %v", err)
	}
	if _, ok := r.CallMatching("oras"); ok {
		t.Error("expected oras push to NOT be called")
	}
}

func TestBundlePushCmdRun_UnencryptedSecretsAllowed(t *testing.T) {
	src := t.TempDir()
	writeBundleConfig(t, src, "repo: registry.example.com/acme/bundle\n")
	// #nosec G306 -- test fixture file
	_ = os.WriteFile(filepath.Join(src, "secret.yaml"),
		[]byte("apiVersion: v1\nkind: Secret\nmetadata:\n  name: s\n"), 0o600)

	r := testutil.NewRunner(t)
	mockCraneTag(t, r, "3")
	r.On("oras", func(args ...string) ([]byte, error) {
		for _, want := range []string{"push", "registry.example.com/acme/bundle:4"} {
			if !strings.Contains(strings.Join(args, " "), want) {
				t.Errorf("oras args %q missing %q", args, want)
			}
		}
		return nil, nil
	})

	cmd := &BundlePushCmd{
		Path:                    src,
		ConfigPath:              filepath.Join(src, bundleConfigFileName),
		AllowUnencryptedSecrets: true,
	}
	if err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := r.CallMatching("oras", "push"); !ok {
		t.Error("expected oras push to be called")
	}
}

func TestBundlePushCmdRun_Encrypted(t *testing.T) {
	src := setupBundleSource(t)

	r := testutil.NewRunner(t)
	mockCraneTag(t, r, "2")
	// sops filestatus: not encrypted; -e: no-op success.
	r.On("sops", func(...string) ([]byte, error) {
		return []byte(`{"encrypted":false}`), nil
	}, "filestatus")
	r.On("sops", func(...string) ([]byte, error) { return nil, nil }, "-e")
	r.On("oras", func(args ...string) ([]byte, error) {
		if !strings.Contains(strings.Join(args, " "), "registry.example.com/acme/bundle:3") {
			t.Errorf("unexpected oras args: %v", args)
		}
		return nil, nil
	})

	cmd := &BundlePushCmd{Path: src, ConfigPath: filepath.Join(src, bundleConfigFileName)}
	if err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// The raw manifest (no secrets) is skipped by sops, but filestatus is run.
	if _, ok := r.CallMatching("sops", "filestatus"); !ok {
		t.Error("expected sops filestatus to be called")
	}
}

func TestBundlePushCmdRun_Dryrun(t *testing.T) {
	src := setupBundleSource(t)

	// chdir into the temp dir so the tarball lands there, then clean it.
	oldWd, _ := os.Getwd()
	_ = os.Chdir(t.TempDir())
	t.Cleanup(func() { _ = os.Chdir(oldWd) })

	r := testutil.NewRunner(t)
	mockCraneTag(t, r, "0")
	r.On("sops", func(...string) ([]byte, error) {
		return []byte(`{"encrypted":false}`), nil
	}, "filestatus")

	cmd := &BundlePushCmd{Path: src, ConfigPath: filepath.Join(src, bundleConfigFileName)}
	var stdout bytes.Buffer
	if err := cmd.Run(&Globals{DryRun: true, Stdout: &stdout, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// A dryrun must not push.
	if _, ok := r.CallMatching("oras", "push"); ok {
		t.Error("expected oras push to NOT be called in dryrun")
	}
	// The tarball should have been written to the (changed) cwd.
	entries, _ := os.ReadDir(".")
	found := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "manifests-") && strings.HasSuffix(e.Name(), ".tar.gz") {
			found = true
		}
	}
	if !found {
		t.Error("expected a manifests-*.tar.gz tarball to be written")
	}
}

func TestBundlePushCmdRun_MissingConfig(t *testing.T) {
	src := t.TempDir()
	testutil.NewRunner(t)
	cmd := &BundlePushCmd{Path: src}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "failed to open bundle config") {
		t.Fatalf("expected config error, got %v", err)
	}
}

func TestBundlePullCmdRun(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "dest")
	versionFile := filepath.Join(base, "VERSION")
	configPath := writeBundleConfig(t, base, "repo: registry.example.com/acme/bundle\n")

	r := testutil.NewRunner(t)
	mockCraneTag(t, r, "7")
	// oras pull: materialize a manifests/ dir with a file in the scratch dir.
	r.On("oras", func(args ...string) ([]byte, error) {
		// The last arg is the scratch dir for our Pull implementation.
		scratch := args[len(args)-1]
		manifests := filepath.Join(scratch, "manifests")
		_ = os.MkdirAll(manifests, 0o700)
		// #nosec G306 -- test fixture inside scratch
		_ = os.WriteFile(filepath.Join(manifests, "pulled.yaml"), []byte("pulled\n"), 0o600)
		return nil, nil
	})

	cmd := &BundlePullCmd{ConfigPath: configPath, Dest: dest, VersionFile: versionFile}
	if err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Version file written with the pulled tag.
	// #nosec G304 -- test fixture
	data, err := os.ReadFile(versionFile)
	if err != nil {
		t.Fatalf("version file missing: %v", err)
	}
	if strings.TrimSpace(string(data)) != "7" {
		t.Errorf("version file = %q, want 7", string(data))
	}
	// Manifest applied to dest.
	// #nosec G304 -- test fixture
	got, err := os.ReadFile(filepath.Join(dest, "pulled.yaml"))
	if err != nil {
		t.Fatalf("applied manifest missing: %v", err)
	}
	if strings.TrimSpace(string(got)) != "pulled" {
		t.Errorf("applied manifest = %q", string(got))
	}
}

func TestBundlePullCmdRun_NoTag(t *testing.T) {
	base := t.TempDir()
	configPath := writeBundleConfig(t, base, "repo: registry.example.com/acme/bundle\n")

	r := testutil.NewRunner(t)
	mockCraneTag(t, r, "")

	cmd := &BundlePullCmd{
		ConfigPath:  configPath,
		Dest:        filepath.Join(base, "dest"),
		VersionFile: filepath.Join(base, "VERSION"),
	}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "no tag found") {
		t.Fatalf("expected no-tag error, got %v", err)
	}
}

func TestBundlePullCmdRun_MissingDest(t *testing.T) {
	base := t.TempDir()
	// Config without pull.destDir and no --dest flag.
	configPath := writeBundleConfig(t, base, "repo: registry.example.com/acme/bundle\n")

	testutil.NewRunner(t)
	cmd := &BundlePullCmd{ConfigPath: configPath, VersionFile: filepath.Join(base, "V")}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "dest dir is required") {
		t.Fatalf("expected dest-required error, got %v", err)
	}
}

func TestBundlePullCmdRun_MissingVersionFile(t *testing.T) {
	base := t.TempDir()
	configPath := writeBundleConfig(t, base, "repo: registry.example.com/acme/bundle\n")

	testutil.NewRunner(t)
	cmd := &BundlePullCmd{ConfigPath: configPath, Dest: filepath.Join(base, "dest")}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "version file is required") {
		t.Fatalf("expected version-file-required error, got %v", err)
	}
}

func TestBundleInfoCmdRun(t *testing.T) {
	base := t.TempDir()
	versionFile := filepath.Join(base, "VERSION")
	// #nosec G306 -- test fixture
	_ = os.WriteFile(versionFile, []byte("5\n"), 0o600)
	configPath := writeBundleConfig(t, base, "repo: registry.example.com/acme/bundle\n"+
		"pull:\n  destDir: "+filepath.Join(base, "dest")+
		"\n  versionFile: "+versionFile+"\n")

	r := testutil.NewRunner(t)
	mockCraneTag(t, r, "9")

	var stdout bytes.Buffer
	cmd := &BundleInfoCmd{ConfigPath: configPath, Path: base}
	if err := cmd.Run(&Globals{Stdout: &stdout, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := strings.ToLower(stdout.String())
	for _, want := range []string{
		"config file", "repo", "latest tag/version", "current version",
		"manifests dir", "encryption",
		"registry.example.com/acme/bundle", "9", "5", "false",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("info output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestDefaultBundleConfigPath(t *testing.T) {
	if got := defaultBundleConfigPath(
		"",
		"/some/dir",
	); got != filepath.Join(
		"/some/dir",
		bundleConfigFileName,
	) {
		t.Errorf("expected default path, got %s", got)
	}
	if got := defaultBundleConfigPath("/explicit.yaml", "/some/dir"); got != "/explicit.yaml" {
		t.Errorf("expected explicit path, got %s", got)
	}
}

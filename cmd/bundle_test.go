package cmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// TestBundleCmdHelp verifies the long-form help text is present and covers
// the documented config file format and subcommands.
func TestBundleCmdHelp(t *testing.T) {
	help := (&BundleCmd{}).Help()
	if help == "" {
		t.Fatal("expected non-empty help text")
	}
	for _, want := range []string{
		"Description:",
		"Config file (.pnbapp-bundle.yaml):",
		"repo: ",
		"encryption:",
		"sops:",
		"kms_key: ",
		"age_keys:",
		"pull:",
		"destDir: ",
		"versionFile: ",
		"watchInterval: ",
		"Examples:",
		"pnbapp bundle push",
		"pnbapp bundle pull",
		"pnbapp bundle watch",
		"pnbapp bundle info",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help text missing %q", want)
		}
	}
}

// TestBundleSubcommandHelp verifies each bundle subcommand has long-form
// help that explains what it does and how to use it.
func TestBundleSubcommandHelp(t *testing.T) {
	tests := map[string]string{
		"push":  (&BundlePushCmd{}).Help(),
		"pull":  (&BundlePullCmd{}).Help(),
		"watch": (&BundleWatchCmd{}).Help(),
		"info":  (&BundleInfoCmd{}).Help(),
	}
	for name, help := range tests {
		if help == "" {
			t.Errorf("%s: expected non-empty help text", name)
			continue
		}
		for _, want := range []string{"Description:", "Prerequisites:", "Examples:"} {
			if !strings.Contains(help, want) {
				t.Errorf("%s: help text missing %q", name, want)
			}
		}
		if strings.Contains(help, "Next steps:") {
			t.Errorf("%s: bundle help should not include next steps", name)
		}
	}
	if strings.Contains(tests["push"], "--image-tag") {
		t.Error("bundle push help should not mention --image-tag")
	}
}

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

func mockOrasTags(t *testing.T, r *testutil.StubRunner, tag string) {
	t.Helper()
	fakeToolOnPath(t, "oras")
	r.On("oras", func(...string) ([]byte, error) {
		return []byte(tag + "\n"), nil
	}, "repo", "tags")
}

// mockSopsDeps stubs the combined sops/helm-secrets dependency preflight.
func mockSopsDeps(r *testutil.StubRunner) {
	r.On("sops", func(...string) ([]byte, error) {
		return []byte("sops 3.9.0\n"), nil
	}, "--version")
	r.On("helm", func(...string) ([]byte, error) {
		return []byte("secrets\t4.6.5\n"), nil
	}, "plugin")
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

	r := testutil.NewStubRunner(t)
	mockOrasTags(t, r, "3")

	var stdout bytes.Buffer
	cmd := &BundlePushCmd{Path: src, ConfigPath: filepath.Join(src, bundleConfigFileName)}
	err := cmd.Run(&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "encryption is disabled") {
		t.Fatalf("expected unencrypted-secret error, got %v", err)
	}
	if _, ok := r.CallMatching("oras", "push"); ok {
		t.Error("expected oras push to NOT be called")
	}
}

func TestBundlePushCmdRun_UnencryptedSecretsAllowed(t *testing.T) {
	src := t.TempDir()
	writeBundleConfig(t, src, "repo: registry.example.com/acme/bundle\n")
	// #nosec G306 -- test fixture file
	_ = os.WriteFile(filepath.Join(src, "secret.yaml"),
		[]byte("apiVersion: v1\nkind: Secret\nmetadata:\n  name: s\n"), 0o600)

	r := testutil.NewStubRunner(t)
	mockOrasTags(t, r, "3")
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

	r := testutil.NewStubRunner(t)
	mockOrasTags(t, r, "2")
	mockSopsDeps(r)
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

	r := testutil.NewStubRunner(t)
	mockOrasTags(t, r, "0")
	mockSopsDeps(r)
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

func TestBundlePushCmdRun_DryrunTemplatesApps(t *testing.T) {
	// A dryrun must run the full template pipeline for app subdirectories
	// (like the bash reference, where DRYRUN only skips the oras push): the
	// tarball must contain the rendered, non-empty app manifest.
	root := t.TempDir()
	src := root
	appDir := filepath.Join(src, "myapp")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Local chart referenced by the app config (chartsDir/mychart must exist).
	if err := os.MkdirAll(filepath.Join(root, "charts", "mychart"), 0o700); err != nil {
		t.Fatal(err)
	}
	// #nosec G306 -- test fixture
	_ = os.WriteFile(filepath.Join(appDir, "config.yaml"),
		[]byte("chart: mychart\ndestNamespace: dry-ns\n"), 0o600)
	writeBundleConfig(t, src, "repo: registry.example.com/acme/bundle\n")

	r := testutil.NewStubRunner(t).HelmGitDefaults(root, "myapp/")
	r.OnStream("helm", func(stdout, stderr io.Writer, stdin io.Reader, args ...string) error {
		_, _ = stdout.Write([]byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: dry-cm\n"))
		return nil
	}, "template")
	r.OnStream(
		"kubeconform",
		func(stdout, stderr io.Writer, stdin io.Reader, args ...string) error {
			_, _ = stdout.Write(
				[]byte(`{"resources":[],"summary":{"valid":0,"invalid":0,"errors":0,"skipped":0}}`),
			)
			return nil
		},
	)
	mockOrasTags(t, r, "0")

	// chdir so the tarball lands in a temp dir.
	oldWd, _ := os.Getwd()
	_ = os.Chdir(t.TempDir())
	t.Cleanup(func() { _ = os.Chdir(oldWd) })

	cmd := &BundlePushCmd{Path: src, ConfigPath: filepath.Join(src, bundleConfigFileName)}
	if err := cmd.Run(&Globals{DryRun: true, Stdout: io.Discard, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// The template pipeline must have run for the app.
	if _, ok := r.CallMatching("helm", "template"); !ok {
		t.Fatal("expected helm template to be executed during dryrun")
	}

	// The tarball must contain the rendered (non-empty) app manifest.
	entries, _ := os.ReadDir(".")
	var tarball string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "manifests-") && strings.HasSuffix(e.Name(), ".tar.gz") {
			tarball = e.Name()
		}
	}
	if tarball == "" {
		t.Fatal("expected a manifests-*.tar.gz tarball")
	}
	rendered := tarballEntry(t, tarball, "manifests/myapp.yaml")
	if !strings.Contains(rendered, "name: dry-cm") {
		t.Errorf("expected rendered manifest in tarball, got: %q", rendered)
	}
}

// tarballEntry extracts a single named entry from a gzipped tarball.
func tarballEntry(t *testing.T, tarball, name string) string {
	t.Helper()
	// #nosec G304 -- tarball path is test-controlled
	f, err := os.Open(tarball)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err != nil {
			break
		}
		if hdr.Name == name {
			var buf bytes.Buffer
			// #nosec G110 -- reading a test-generated tarball, not untrusted input
			if _, err := io.Copy(&buf, tr); err != nil {
				t.Fatal(err)
			}
			return buf.String()
		}
	}
	t.Fatalf("entry %q not found in tarball", name)
	return ""
}

func TestBundlePushCmdRun_AccessDenied(t *testing.T) {
	src := setupBundleSource(t)

	r := testutil.NewStubRunner(t)
	fakeToolOnPath(t, "oras")
	r.On("oras", func(...string) ([]byte, error) {
		return nil, errors.New("pull auth for registry.example.com: unauthorized")
	}, "repo", "tags")

	cmd := &BundlePushCmd{Path: src, ConfigPath: filepath.Join(src, bundleConfigFileName)}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "cannot access OCI repo") {
		t.Fatalf("expected access error, got %v", err)
	}
	// The access check must run before rendering/encryption.
	if _, ok := r.CallMatching("sops"); ok {
		t.Error("expected sops to NOT be called when the repo is inaccessible")
	}
}

func TestBundlePushCmdRun_OrasMissing(t *testing.T) {
	src := setupBundleSource(t)
	testutil.NewStubRunner(t)
	// Empty PATH so oras discovery fails.
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty-bin"))

	cmd := &BundlePushCmd{Path: src, ConfigPath: filepath.Join(src, bundleConfigFileName)}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "oras not found on PATH") {
		t.Fatalf("expected oras-missing error, got %v", err)
	}
}

func TestBundlePushCmdRun_MissingSopsDeps(t *testing.T) {
	src := setupBundleSource(t)

	r := testutil.NewStubRunner(t)
	mockOrasTags(t, r, "0")
	r.On("sops", func(...string) ([]byte, error) {
		return nil, errors.New("executable file not found")
	}, "--version")
	r.On("helm", func(...string) ([]byte, error) {
		return []byte("diff\t3.15.11\n"), nil
	}, "plugin")

	cmd := &BundlePushCmd{Path: src, ConfigPath: filepath.Join(src, bundleConfigFileName)}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected missing SOPS dependencies error")
	}
	if !strings.Contains(err.Error(), "sops binary not found") ||
		!strings.Contains(err.Error(), "helm 'secrets' plugin is not installed") {
		t.Errorf("expected both missing dependency errors, got %v", err)
	}
	if _, ok := r.CallMatching("sops", "filestatus"); ok {
		t.Error("sops must not process files when its dependencies are missing")
	}
	if _, ok := r.CallMatching("oras", "push"); ok {
		t.Error("expected oras push to NOT be called")
	}
}

func TestBundlePushCmdRun_MissingConfig(t *testing.T) {
	src := t.TempDir()
	testutil.NewStubRunner(t)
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

	r := testutil.NewStubRunner(t)
	mockOrasTags(t, r, "7")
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

	r := testutil.NewStubRunner(t)
	mockOrasTags(t, r, "")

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

	testutil.NewStubRunner(t)
	cmd := &BundlePullCmd{ConfigPath: configPath, VersionFile: filepath.Join(base, "V")}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "dest dir is required") {
		t.Fatalf("expected dest-required error, got %v", err)
	}
}

func TestBundlePullCmdRun_MissingVersionFile(t *testing.T) {
	base := t.TempDir()
	configPath := writeBundleConfig(t, base, "repo: registry.example.com/acme/bundle\n")

	testutil.NewStubRunner(t)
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

	r := testutil.NewStubRunner(t)
	mockOrasTags(t, r, "9")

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

func TestBundleInfoCmdRun_AccessDenied(t *testing.T) {
	base := t.TempDir()
	configPath := writeBundleConfig(t, base, "repo: registry.example.com/acme/bundle\n")

	r := testutil.NewStubRunner(t)
	fakeToolOnPath(t, "oras")
	r.On("oras", func(...string) ([]byte, error) {
		return nil, errors.New("pull auth for registry.example.com: unauthorized")
	}, "repo", "tags")

	var stdout bytes.Buffer
	cmd := &BundleInfoCmd{ConfigPath: configPath, Path: base}
	err := cmd.Run(&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "cannot access OCI repo") {
		t.Fatalf("expected access error, got %v", err)
	}
}

func TestBundleInfoCmdRun_OrasMissing(t *testing.T) {
	base := t.TempDir()
	configPath := writeBundleConfig(t, base, "repo: registry.example.com/acme/bundle\n")
	testutil.NewStubRunner(t)
	// Empty PATH so oras discovery fails; info must stay informative.
	t.Setenv("PATH", filepath.Join(base, "empty-bin"))

	var stdout, stderr bytes.Buffer
	cmd := &BundleInfoCmd{ConfigPath: configPath, Path: base}
	if err := cmd.Run(&Globals{Stdout: &stdout, Stderr: &stderr}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(stdout.String(), "unknown") {
		t.Errorf("expected latest tag to be unknown, got: %s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "oras not found on PATH") {
		t.Errorf("expected oras warning on stderr, got: %s", stderr.String())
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

func TestReadVersionFile(t *testing.T) {
	t.Run("absent", func(t *testing.T) {
		n, err := readVersionFile(filepath.Join(t.TempDir(), "nope"))
		if n != 0 || err == nil {
			t.Errorf("absent: got (%d, %v), want (0, non-nil error)", n, err)
		}
	})
	t.Run("valid", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "VERSION")
		// #nosec G306 -- test fixture file inside t.TempDir
		if err := os.WriteFile(f, []byte("12\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		n, err := readVersionFile(f)
		if err != nil || n != 12 {
			t.Errorf("valid: got (%d, %v), want (12, nil)", n, err)
		}
	})
	t.Run("empty", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "VERSION")
		// #nosec G306 -- test fixture file inside t.TempDir
		if err := os.WriteFile(f, []byte(""), 0o600); err != nil {
			t.Fatal(err)
		}
		n, err := readVersionFile(f)
		if err != nil || n != 0 {
			t.Errorf("empty: got (%d, %v), want (0, nil)", n, err)
		}
	})
	t.Run("malformed", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "VERSION")
		// #nosec G306 -- test fixture file inside t.TempDir
		if err := os.WriteFile(f, []byte("not-a-number\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		n, err := readVersionFile(f)
		if err != nil || n != 0 {
			t.Errorf("malformed: got (%d, %v), want (0, nil)", n, err)
		}
	})
}

func TestTimestamped(t *testing.T) {
	var buf bytes.Buffer
	ts := timestamped(bundleLogf(&buf))
	ts(">> Pull complete (tag %d)", 42)
	out := buf.String()

	open := strings.Index(out, "[")
	closeIdx := strings.Index(out, "]")
	if open != 0 || closeIdx < 1 {
		t.Fatalf("expected a leading [timestamp], got %q", out)
	}
	if _, err := time.Parse(watchTimeLayout, out[1:closeIdx]); err != nil {
		t.Fatalf("timestamp does not parse as %q: %q (%v)", watchTimeLayout, out[1:closeIdx], err)
	}
	if msg := out[closeIdx+1:]; msg != " >> Pull complete (tag 42)\n" {
		t.Errorf("message after timestamp = %q, want %q", msg, ">> Pull complete (tag 42)\n")
	}
}

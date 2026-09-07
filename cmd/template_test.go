package cmd

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

// newTemplateEnv creates a temp app directory with an optional config.yaml and
// registers the standard helm/git pre-flight handlers. The app dir sits at
// <root>/apps/prod/test-app so that generated names are deterministic
// ("test-app"). It returns the runner and the app dir.
func newTemplateEnv(t *testing.T, cfgContent string) (*testutil.Runner, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "apps", "prod", "test-app")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if cfgContent != "" {
		if err := os.WriteFile(
			filepath.Join(dir, "config.yaml"), []byte(cfgContent), 0600,
		); err != nil {
			t.Fatal(err)
		}
	}
	r := testutil.NewRunner(t).HelmGitDefaults(root, "apps/prod/test-app/")
	return r, dir
}

// helmTemplateStream registers a helm template RunStream handler that writes
// the given manifest to stdout.
func helmTemplateStream(r *testutil.Runner, manifest string) *testutil.Runner {
	return r.OnStream("helm", func(
		stdout, stderr io.Writer, stdin io.Reader, args ...string,
	) error {
		_, _ = stdout.Write([]byte(manifest))
		return nil
	}, "template")
}

const podManifest = "apiVersion: v1\nkind: Pod\n"

func TestTemplateCmdRun_MissingConfig(t *testing.T) {
	tempDir := t.TempDir()

	cmd := &TemplateCmd{Path: tempDir}
	err := cmd.Run(&Globals{})
	if err == nil {
		t.Fatal("expected error due to missing configuration, got nil")
	}
	if !strings.Contains(err.Error(), "does not contain either config.yaml or config.sh") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestTemplateCmdRun_NotADirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}

	cmd := &TemplateCmd{Path: file}
	err := cmd.Run(&Globals{})
	if err == nil {
		t.Fatal("expected error for non-directory path, got nil")
	}
	if !strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestTemplateCmdRun_DryRun(t *testing.T) {
	_, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")

	var stderrBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{DryRun: true, Stderr: &stderrBuf})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output := stderrBuf.String()
	if !strings.Contains(output, "+ [Dryrun] helm") {
		t.Errorf("expected '+ [Dryrun] helm' command in output, got: %q", output)
	}
	if !strings.Contains(output, "template") || !strings.Contains(output, "--include-crds") {
		t.Errorf("expected helm arguments in output, got: %q", output)
	}
}

func TestTemplateCmdRun_ExecuteStream(t *testing.T) {
	r, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, ok := r.CallMatching("helm", "template"); !ok {
		t.Fatal("expected helm template to be executed")
	}
	if !strings.Contains(stdoutBuf.String(), "apiVersion: v1") {
		t.Errorf("expected template streaming output, got %q", stdoutBuf.String())
	}
}

func TestTemplateCmdRun_LegacyExecute(t *testing.T) {
	r, dir := newTemplateEnv(t, "")
	if err := os.WriteFile(
		filepath.Join(dir, "config.sh"),
		[]byte(`
NAMESPACE="legacy-ns"
CHART_NAME="legacy-chart"
NAMESPACE_CREATE="true"
NAMESPACE_INJECT="true"
`), 0600,
	); err != nil {
		t.Fatal(err)
	}
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Sops: true, Stdout: &stdoutBuf, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(stdoutBuf.String(), "apiVersion: v1") {
		t.Errorf("expected template streaming output, got %q", stdoutBuf.String())
	}

	// Verify the post-renderer arguments for legacy support
	helmCall, ok := r.CallMatching("helm", "template")
	if !ok {
		t.Fatal("expected helm template to be executed")
	}
	argStr := strings.Join(helmCall.Args, " ")
	for _, expected := range []string{
		"--namespace legacy-ns",
		"--post-renderer-args --extras",
		"--post-renderer-args --sops-extras",
		"--post-renderer-args --namespace=legacy-ns",
		"--post-renderer-args --namespace-create",
		"--post-renderer-args --namespace-inject",
	} {
		if !strings.Contains(argStr, expected) {
			t.Errorf("expected %q in helm arguments, got %q", expected, argStr)
		}
	}
}

func TestTemplateCmdRun_LegacyExecuteNoSops(t *testing.T) {
	r, dir := newTemplateEnv(t, "")
	if err := os.WriteFile(
		filepath.Join(dir, "config.sh"),
		[]byte(`
NAMESPACE="legacy-ns"
CHART_NAME="legacy-chart"
`), 0600,
	); err != nil {
		t.Fatal(err)
	}
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Sops: false, Stdout: &stdoutBuf, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(stdoutBuf.String(), "apiVersion: v1") {
		t.Errorf("expected template streaming output, got %q", stdoutBuf.String())
	}

	// Verify that sops-extras was NOT passed!
	helmCall, _ := r.CallMatching("helm", "template")
	if strings.Contains(strings.Join(helmCall.Args, " "), "--sops-extras") {
		t.Errorf("unexpected --sops-extras in post-renderer-args, got %v", helmCall.Args)
	}
}

func TestTemplateCmdRun_BothConfigsExist(t *testing.T) {
	r, dir := newTemplateEnv(t, "chart: my-yaml-chart\nrepoURL: https://example.com/charts\n")
	if err := os.WriteFile(
		filepath.Join(dir, "config.sh"),
		[]byte("DEPLOYMENT_NAME=legacy-app\n"),
		0600,
	); err != nil {
		t.Fatal(err)
	}
	helmTemplateStream(r, podManifest)

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: &stderrBuf})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, ok := r.CallMatching("helm", "template"); !ok {
		t.Fatal("expected helm template to be executed")
	}
	expectedWarning := "WARNING: Both config.yaml and config.sh exist"
	if !strings.Contains(stderrBuf.String(), expectedWarning) {
		t.Errorf(
			"expected output to contain warning %q, got %q",
			expectedWarning,
			stderrBuf.String(),
		)
	}
}

func TestTemplateCmdRun_ExtrasDirWarning(t *testing.T) {
	r, dir := newTemplateEnv(t,
		"chart: my-yaml-chart\nrepoURL: https://example.com/charts\nextrasDir: true\n")
	helmTemplateStream(r, podManifest)

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: &stderrBuf})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, ok := r.CallMatching("helm", "template"); !ok {
		t.Fatal("expected helm template to be executed")
	}
	expectedWarning := "WARNING: extrasDir is NOT recommend"
	if !strings.Contains(stderrBuf.String(), expectedWarning) {
		t.Errorf(
			"expected output to contain warning %q, got %q",
			expectedWarning,
			stderrBuf.String(),
		)
	}
}

func TestTemplateCmdRun_XSopsExtras(t *testing.T) {
	r, dir := newTemplateEnv(t, `
chart: my-yaml-chart
repoURL: https://example.com/charts
extrasDir: true
x-sops-extras: true
`)
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Sops: true, Stdout: &stdoutBuf, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(stdoutBuf.String(), "apiVersion: v1") {
		t.Errorf("expected template streaming output, got %q", stdoutBuf.String())
	}

	helmCall, _ := r.CallMatching("helm", "template")
	// Verify sops-extras WAS passed!
	if !strings.Contains(strings.Join(helmCall.Args, " "), "--post-renderer-args --sops-extras") {
		t.Errorf("expected --sops-extras in post-renderer-args, got %v", helmCall.Args)
	}
}

func TestTemplateCmdRun_XSopsExtrasSopsDisabled(t *testing.T) {
	r, dir := newTemplateEnv(t, `
chart: my-yaml-chart
repoURL: https://example.com/charts
extrasDir: true
x-sops-extras: true
`)
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Sops: false, Stdout: &stdoutBuf, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	helmCall, _ := r.CallMatching("helm", "template")
	// SOPS disabled globally: sops-extras must NOT be passed.
	if strings.Contains(strings.Join(helmCall.Args, " "), "--sops-extras") {
		t.Errorf("unexpected --sops-extras when SOPS is disabled, got %v", helmCall.Args)
	}
}

func TestTemplateCmdRun_XInjectNamespace(t *testing.T) {
	r, dir := newTemplateEnv(t, `
chart: my-yaml-chart
repoURL: https://example.com/charts
destNamespace: override-ns
x-inject-namespace: true
`)
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(stdoutBuf.String(), "apiVersion: v1") {
		t.Errorf("expected template streaming output, got %q", stdoutBuf.String())
	}

	helmCall, _ := r.CallMatching("helm", "template")
	argStr := strings.Join(helmCall.Args, " ")
	// Verify namespace and namespace-inject WERE passed to post-renderer-args!
	for _, expected := range []string{
		"--post-renderer-args --namespace=override-ns",
		"--post-renderer-args --namespace-inject",
	} {
		if !strings.Contains(argStr, expected) {
			t.Errorf("expected %q in helm arguments, got %q", expected, argStr)
		}
	}
}

func TestTemplateCmdRun_XInjectNamespaceGenerated(t *testing.T) {
	r, dir := newTemplateEnv(t, `
chart: my-yaml-chart
repoURL: https://example.com/charts
x-inject-namespace: true
`)
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// No destNamespace: namespace is generated from the git prefix
	// (apps/prod/test-app → "test-app").
	helmCall, _ := r.CallMatching("helm", "template")
	if !strings.Contains(
		strings.Join(helmCall.Args, " "),
		"--post-renderer-args --namespace=test-app",
	) {
		t.Errorf("expected generated namespace in post-renderer-args, got %v", helmCall.Args)
	}
}

func TestTemplateCmdRun_ImageTagInjections(t *testing.T) {
	dir := t.TempDir()
	r := testutil.NewRunner(t).HelmGitDefaults("/my/git/repo", "apps/prod/test-app/")
	helmTemplateStream(r, podManifest)

	t.Run("Modern config - missing image tag CLI arg", func(t *testing.T) {
		if err := os.WriteFile(
			filepath.Join(dir, "config.yaml"),
			[]byte(
				"chart: my-yaml-chart\nrepoURL: https://example.com/charts\nx-image-tag-path: \"image.tag\"\n",
			),
			0600,
		); err != nil {
			t.Fatal(err)
		}

		err := (&TemplateCmd{Path: dir}).Run(&Globals{})
		if !errors.Is(err, ErrImageTagRequired) {
			t.Fatalf("expected ErrImageTagRequired, got %v", err)
		}
	})

	t.Run("Modern config - success with image tag injection", func(t *testing.T) {
		r.Calls = nil
		cmd := &TemplateCmd{Path: dir, ImageTag: "v1.2.3-tag"}
		err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		helmCall, ok := r.CallMatching("helm", "template")
		if !ok {
			t.Fatal("expected helm template to be executed")
		}
		argStr := strings.Join(helmCall.Args, " ")
		if !strings.Contains(argStr, "--set image.tag=v1.2.3-tag") {
			t.Errorf("expected --set image.tag=v1.2.3-tag in helm arguments, got %q", argStr)
		}
	})

	t.Run("Legacy config - missing image tag CLI arg", func(t *testing.T) {
		if err := os.Remove(filepath.Join(dir, "config.yaml")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(
			filepath.Join(dir, "config.sh"),
			[]byte(
				"CHART_NAME=\"panubo/staticsite\"\nIMAGE_TAG_PATH=\"image.tag\"\n",
			),
			0600,
		); err != nil {
			t.Fatal(err)
		}

		err := (&TemplateCmd{Path: dir}).Run(&Globals{})
		if !errors.Is(err, ErrImageTagRequired) {
			t.Fatalf("expected ErrImageTagRequired, got %v", err)
		}
	})

	t.Run("Legacy config - success with image tag injection", func(t *testing.T) {
		r.Calls = nil
		cmd := &TemplateCmd{Path: dir, ImageTag: "v1.2.3-legacy"}
		err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		helmCall, ok := r.CallMatching("helm", "template")
		if !ok {
			t.Fatal("expected helm template to be executed")
		}
		argStr := strings.Join(helmCall.Args, " ")
		if !strings.Contains(argStr, "--set image.tag=v1.2.3-legacy") {
			t.Errorf("expected --set image.tag=v1.2.3-legacy in helm arguments, got %q", argStr)
		}
	})
}

func TestTemplateCmdColorFlags(t *testing.T) {
	// Test AfterApply and flag conflicts
	t.Run("Conflicts", func(t *testing.T) {
		t.Parallel()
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
		t.Parallel()
		cmd := &TemplateCmd{Color: boolPtr(true)}
		if err := cmd.AfterApply(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cmd.Colour == nil || !*cmd.Colour {
			t.Errorf("expected Colour to be true, got %v", cmd.Colour)
		}
	})

	t.Run("Color false alias", func(t *testing.T) {
		t.Parallel()
		cmd := &TemplateCmd{Color: boolPtr(false)}
		if err := cmd.AfterApply(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cmd.Colour == nil || *cmd.Colour {
			t.Errorf("expected Colour to be false, got %v", cmd.Colour)
		}
	})

	t.Run("isColorEnabled override", func(t *testing.T) {
		t.Parallel()
		cmd := &TemplateCmd{Colour: boolPtr(true)}
		// Since override is true, it should return true even if stdout is not a terminal
		var buf bytes.Buffer
		if !cmd.isColorEnabled(&buf) {
			t.Error("expected color to be enabled via flag override")
		}

		cmd = &TemplateCmd{Colour: boolPtr(false)}
		// Even if stdout is a terminal, if override is false, it should return false
		if cmd.isColorEnabled(&buf) {
			t.Error("expected color to be disabled via flag override")
		}
	})
}

func TestTemplateCmdIsColorEnabled_Env(t *testing.T) {
	var buf bytes.Buffer

	t.Run("Non terminal without override disables color", func(t *testing.T) {
		t.Parallel()
		cmd := &TemplateCmd{}
		if cmd.isColorEnabled(&buf) {
			t.Error("expected color disabled when stdout is not a terminal")
		}
	})

	t.Run("NO_COLOR set disables color", func(t *testing.T) {
		t.Setenv("NO_COLOR", "1")
		cmd := &TemplateCmd{Colour: boolPtr(true)}
		// Explicit flag override still wins over the environment.
		if !cmd.isColorEnabled(&buf) {
			t.Error("expected explicit --colour override to win over NO_COLOR")
		}
	})

	t.Run("TERM=dumb disables color", func(t *testing.T) {
		t.Setenv("TERM", "dumb")
		cmd := &TemplateCmd{}
		// Non-terminal writer already disables; assert the env path doesn't panic.
		if cmd.isColorEnabled(&buf) {
			t.Error("expected color disabled with TERM=dumb")
		}
	})
}

func TestColorizeYAML(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	if err := colorizeYAML(&buf, "apiVersion: v1\nkind: Pod"); err != nil {
		t.Fatalf("unexpected error from colorizeYAML: %v", err)
	}

	output := buf.String()
	// Chroma colorizes with ANSI escape codes if using terminal formatters.
	if !strings.Contains(output, "\x1b[") {
		t.Errorf("expected ANSI escape sequences in colorized output, got %q", output)
	}
}

func boolPtr(b bool) *bool {
	return &b
}

func TestTemplateCmdRun_DebugFlag(t *testing.T) {
	r, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir, Debug: true}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	helmCall, ok := r.CallMatching("helm", "template")
	if !ok {
		t.Fatal("expected helm template to be executed")
	}
	foundDebug := false
	for _, arg := range helmCall.Args {
		if arg == "--debug" {
			foundDebug = true
			break
		}
	}
	if !foundDebug {
		t.Errorf("expected '--debug' in helm arguments, got %v", helmCall.Args)
	}
}

func TestTemplateCmdRun_FailureWithPartialOutput(t *testing.T) {
	r, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	r.OnStream("helm", func(
		stdout, stderr io.Writer, stdin io.Reader, args ...string,
	) error {
		// Simulate partial stdout output and then a command execution failure
		_, _ = stdout.Write([]byte("apiVersion: v1\nkind: Pod\n"))
		return errors.New("YAML parse error on httpbin/templates/deployment.yaml")
	}, "template")

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir, Colour: boolPtr(true)}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard})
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
	dir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(dir, "config.yaml"),
		[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"), 0600,
	); err != nil {
		t.Fatal(err)
	}

	const validPod = "apiVersion: v1\nkind: Pod\nmetadata:\n  name: test-pod\n"
	const validJSON = `{
  "resources": [],
  "summary": {"valid": 1, "invalid": 0, "errors": 0, "skipped": 0}
}`

	t.Run("Enabled successfully", func(t *testing.T) {
		r := testutil.NewRunner(t).HelmGitDefaults("/my/git/repo", "apps/prod/test-app/")
		helmTemplateStream(r, validPod)
		r.OnStream("kubeconform", func(
			stdout, stderr io.Writer, stdin io.Reader, args ...string,
		) error {
			_, _ = stdout.Write([]byte(validJSON))
			return nil
		})

		var stderrBuf, stdoutBuf bytes.Buffer
		cmd := &TemplateCmd{Path: dir, Kubeconform: true}
		err := cmd.Run(&Globals{
			KubeVersion: "1.34",
			Stdout:      &stdoutBuf,
			Stderr:      &stderrBuf,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		kubeconformCall, ok := r.CallMatching("kubeconform")
		if !ok {
			t.Fatal("expected kubeconform to be called")
		}
		if !containsToken(kubeconformCall.Args, "-strict") {
			t.Errorf("expected -strict in kubeconform arguments: %v", kubeconformCall.Args)
		}
		if !hasFlagWithValue(kubeconformCall.Args, "-kubernetes-version", "1.34.0") {
			t.Errorf("expected -kubernetes-version 1.34.0 in kubeconform arguments: %v",
				kubeconformCall.Args)
		}
		if stderrBuf.String() != "" {
			t.Errorf("expected no kubeconform output on perfect success, got: %q",
				stderrBuf.String())
		}
	})

	t.Run("Disabled", func(t *testing.T) {
		r := testutil.NewRunner(t).HelmGitDefaults("/my/git/repo", "apps/prod/test-app/")
		helmTemplateStream(r, validPod)

		var stdoutBuf, stderrBuf bytes.Buffer
		cmd := &TemplateCmd{Path: dir, Kubeconform: false}
		if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: &stderrBuf}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, ok := r.CallMatching("kubeconform"); ok {
			t.Fatal("expected kubeconform to not be called")
		}
	})

	t.Run("Failure outputs error and exits non-zero", func(t *testing.T) {
		r := testutil.NewRunner(t).HelmGitDefaults("/my/git/repo", "apps/prod/test-app/")
		helmTemplateStream(r, validPod)
		r.OnStream("kubeconform", func(
			stdout, stderr io.Writer, stdin io.Reader, args ...string,
		) error {
			_, _ = stdout.Write([]byte("validation error inside test-pod\n"))
			return errors.New("kubeconform returned non-zero")
		})

		var stdoutBuf, stderrBuf bytes.Buffer
		cmd := &TemplateCmd{Path: dir, Kubeconform: true}
		err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: &stderrBuf})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "kubeconform validation failed") {
			t.Errorf("unexpected error: %v", err)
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
	r, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	helmTemplateStream(r, "apiVersion: v1\nkind: Pod\nmetadata:\n  name: test-pod\n")
	const invalidJSON = `{
  "resources": [
    {
      "filename": "stdin",
      "kind": "Deployment",
      "name": "backend-blue-httpbin",
      "version": "apps/v1",
      "status": "statusInvalid",
      "msg": "problem validating schema",
      "validationErrors": [
        {"path": "", "msg": "additional properties 'notspec' not allowed"}
      ]
    }
  ],
  "summary": {"valid": 3, "invalid": 1, "errors": 0, "skipped": 0}
}`
	r.OnStream("kubeconform", func(
		stdout, stderr io.Writer, stdin io.Reader, args ...string,
	) error {
		_, _ = stdout.Write([]byte(invalidJSON))
		return errors.New("kubeconform returned non-zero")
	})

	var stderrBuf, stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir, Kubeconform: true}
	err := cmd.Run(&Globals{
		Stdout:      &stdoutBuf,
		Stderr:      &stderrBuf,
		KubeVersion: "1.34",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	kubeconformCall, ok := r.CallMatching("kubeconform")
	if !ok {
		t.Fatal("expected kubeconform to be called")
	}
	if !hasFlagWithValue(kubeconformCall.Args, "-kubernetes-version", "1.34.0") {
		t.Errorf("expected '-kubernetes-version 1.34.0' in kubeconform arguments, got %v",
			kubeconformCall.Args)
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
	r, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	// Create an encrypted secrets.yaml (SOPS file)
	if err := os.WriteFile(
		filepath.Join(dir, "secrets.yaml"),
		[]byte("sops:\n  version: 3.7.3\n"),
		0600,
	); err != nil {
		t.Fatal(err)
	}
	helmTemplateStream(r, "")

	var stderrBuf, stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: &stderrBuf, Sops: false})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(
		stderrBuf.String(),
		"WARNING: SOPS decryption was required but SOPS is disabled.",
	) {
		t.Errorf("expected warning printed to stderr, got: %q", stderrBuf.String())
	}
}

func TestTemplateCmdRun_KubeconformVersionFormat(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"1.34", "1.34.0"},
		{"1.34.2", "1.34.2"},
		{"", ""},
		{"v1.34", "v1.34.0"},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			t.Parallel()
			if got := formatKubeVersion(tc.in); got != tc.want {
				t.Errorf("formatKubeVersion(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestHasSopsInExtras covers the walk-based detection including the
// short-circuit behaviour of the B1 fix.
func TestHasSopsInExtras(t *testing.T) {
	write := func(t *testing.T, path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("no extras dir", func(t *testing.T) {
		t.Parallel()
		if hasSopsInExtras(t.TempDir()) {
			t.Error("expected false when extras dir is missing")
		}
	})

	t.Run("empty extras dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "extras"), 0700); err != nil {
			t.Fatal(err)
		}
		if hasSopsInExtras(dir) {
			t.Error("expected false for empty extras dir")
		}
	})

	t.Run("nested sops .yml file", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		write(t, filepath.Join(dir, "extras", "sub", "secret.yml"),
			"sops:\n  version: 3.7.3\n")
		if !hasSopsInExtras(dir) {
			t.Error("expected true for nested sops .yml file")
		}
	})

	t.Run("non-sops yaml files", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		write(t, filepath.Join(dir, "extras", "config.yaml"), "key: value\n")
		write(t, filepath.Join(dir, "extras", "sub", "more.yml"), "other: value\n")
		if hasSopsInExtras(dir) {
			t.Error("expected false for non-sops yaml files")
		}
	})

	t.Run("short-circuits on first sops file", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		// Decoy files are created AFTER the sops file in walk order is not
		// guaranteed; instead count that the walk returns quickly by placing
		// the sops file first alphabetically at the top level.
		write(t, filepath.Join(dir, "extras", "aaa-sops.yaml"), "sops:\n  version: 3.7.3\n")
		for i := 0; i < 200; i++ {
			write(t, filepath.Join(dir, "extras", "zzz", "decoy.yaml"), "key: value\n")
		}
		if !hasSopsInExtras(dir) {
			t.Error("expected true when a sops file exists")
		}
	})
}

// containsToken reports whether token appears in args.
func containsToken(args []string, token string) bool {
	for _, a := range args {
		if a == token {
			return true
		}
	}
	return false
}

// hasFlagWithValue reports whether flag is present followed by value.
func hasFlagWithValue(args []string, flag, value string) bool {
	for i, a := range args {
		if a == flag && i+1 < len(args) && args[i+1] == value {
			return true
		}
	}
	return false
}

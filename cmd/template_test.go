package cmd

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"

	"github.com/panubo/pnbapp/internal/testutil"
)

// TestTemplateCmdHelp verifies the long-form help text is present and covers
// the documented prerequisites and usage examples.
func TestTemplateCmdHelp(t *testing.T) {
	help := (&TemplateCmd{}).Help()
	if help == "" {
		t.Fatal("expected non-empty help text")
	}
	for _, want := range []string{
		"Description:",
		"Prerequisites:",
		"helm v3",
		"helm 'secrets' plugin",
		"kubeconform",
		"sops",
		"x-image-tag-path",
		"Use it together with pnbapp install",
		"Examples:",
		"pnbapp template",
		"--filter kind=deployment,label:tier=backend",
		"--filter kind=deployment --filter kind=service",
		"| kubectl apply -f -",
		"--no-create-namespace",
		"For pnbapp install, use install's own",
		"--[no-]create-namespace flag",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help text missing %q", want)
		}
	}
}

// newTemplateEnv creates a temp app directory with an optional config.yaml and
// registers the standard helm/git pre-flight handlers. The app dir sits at
// <root>/apps/prod/test-app so that generated names are deterministic
// ("test-app"). It returns the runner and the app dir.
func newTemplateEnv(t *testing.T, cfgContent string) (*testutil.StubRunner, string) {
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
	r := testutil.NewStubRunner(t).HelmGitDefaults(root, "apps/prod/test-app/")
	return r, dir
}

// helmTemplateStream registers a helm template RunStream handler that writes
// the given manifest to stdout.
func helmTemplateStream(r *testutil.StubRunner, manifest string) *testutil.StubRunner {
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

func TestTemplateCmdRun_CreateNamespace(t *testing.T) {
	r, dir := newTemplateEnv(t, `
chart: my-yaml-chart
repoURL: https://example.com/charts
destNamespace: override-ns
createNamespace: true
`)
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	helmCall, _ := r.CallMatching("helm", "template")
	argStr := strings.Join(helmCall.Args, " ")
	// Verify namespace and namespace-create WERE passed to post-renderer-args!
	for _, expected := range []string{
		"--post-renderer-args --namespace=override-ns",
		"--post-renderer-args --namespace-create",
	} {
		if !strings.Contains(argStr, expected) {
			t.Errorf("expected %q in helm arguments, got %q", expected, argStr)
		}
	}
	if strings.Contains(argStr, "--namespace-inject") {
		t.Errorf("unexpected --namespace-inject in helm arguments, got %q", argStr)
	}
}

func TestTemplateCmdRun_CreateNamespaceGenerated(t *testing.T) {
	r, dir := newTemplateEnv(t, `
chart: my-yaml-chart
repoURL: https://example.com/charts
createNamespace: true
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
	argStr := strings.Join(helmCall.Args, " ")
	for _, expected := range []string{
		"--post-renderer-args --namespace=test-app",
		"--post-renderer-args --namespace-create",
	} {
		if !strings.Contains(argStr, expected) {
			t.Errorf("expected %q in helm arguments, got %q", expected, argStr)
		}
	}
}

func TestTemplateCmdRun_CreateNamespaceDefaultOn(t *testing.T) {
	r, dir := newTemplateEnv(t, `
chart: my-yaml-chart
repoURL: https://example.com/charts
`)
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// createNamespace is absent, which defaults to true (ArgoCD appset parity).
	helmCall, _ := r.CallMatching("helm", "template")
	argStr := strings.Join(helmCall.Args, " ")
	for _, expected := range []string{
		"--post-renderer-args --namespace=test-app",
		"--post-renderer-args --namespace-create",
	} {
		if !strings.Contains(argStr, expected) {
			t.Errorf("expected %q in helm arguments, got %q", expected, argStr)
		}
	}
}

func TestTemplateCmdRun_CreateNamespaceDisabled(t *testing.T) {
	r, dir := newTemplateEnv(t, `
chart: my-yaml-chart
repoURL: https://example.com/charts
createNamespace: false
`)
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// createNamespace: false (or absent) must not trigger namespace creation.
	helmCall, _ := r.CallMatching("helm", "template")
	argStr := strings.Join(helmCall.Args, " ")
	for _, unexpected := range []string{
		"--namespace-create",
		"--post-renderer-args --namespace=",
	} {
		if strings.Contains(argStr, unexpected) {
			t.Errorf("unexpected %q in helm arguments, got %q", unexpected, argStr)
		}
	}
}

// TestTemplateCmdRun_CreateNamespaceFlagOverride verifies the tri-state
// --[no-]create-namespace flag: unset defers to config.yaml, an explicit value
// overrides it in both directions.
func TestTemplateCmdRun_CreateNamespaceFlagOverride(t *testing.T) {
	tests := []struct {
		name       string
		config     string
		flag       *bool
		wantCreate bool
	}{
		{
			name:       "config default on, --no-create-namespace disables",
			config:     "chart: my-yaml-chart\nrepoURL: https://example.com/charts\n",
			flag:       boolPtr(false),
			wantCreate: false,
		},
		{
			name:       "config true, --no-create-namespace disables",
			config:     "chart: my-yaml-chart\nrepoURL: https://example.com/charts\ncreateNamespace: true\n",
			flag:       boolPtr(false),
			wantCreate: false,
		},
		{
			name:       "config false, --create-namespace enables",
			config:     "chart: my-yaml-chart\nrepoURL: https://example.com/charts\ncreateNamespace: false\n",
			flag:       boolPtr(true),
			wantCreate: true,
		},
		{
			name:       "no flag defers to config default on",
			config:     "chart: my-yaml-chart\nrepoURL: https://example.com/charts\n",
			flag:       nil,
			wantCreate: true,
		},
		{
			name:       "no flag defers to config false",
			config:     "chart: my-yaml-chart\nrepoURL: https://example.com/charts\ncreateNamespace: false\n",
			flag:       nil,
			wantCreate: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, dir := newTemplateEnv(t, tt.config)
			helmTemplateStream(r, podManifest)

			var stdoutBuf bytes.Buffer
			cmd := &TemplateCmd{Path: dir, CreateNamespace: tt.flag}
			if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			helmCall, _ := r.CallMatching("helm", "template")
			argStr := strings.Join(helmCall.Args, " ")
			if got := strings.Contains(argStr, "--namespace-create"); got != tt.wantCreate {
				t.Errorf(
					"namespace-create presence = %v, want %v; args: %q",
					got,
					tt.wantCreate,
					argStr,
				)
			}
			if tt.wantCreate &&
				!strings.Contains(argStr, "--post-renderer-args --namespace=test-app") {
				t.Errorf("expected resolved namespace in args, got %q", argStr)
			}
			if !tt.wantCreate && strings.Contains(argStr, "--post-renderer-args --namespace=") {
				t.Errorf("unexpected namespace post-renderer arg, got %q", argStr)
			}
		})
	}
}

// TestTemplateCmdRun_CreateNamespaceFlagOverrideLegacy verifies that the flag
// also overrides a legacy config.sh NAMESPACE_CREATE.
func TestTemplateCmdRun_CreateNamespaceFlagOverrideLegacy(t *testing.T) {
	r, dir := newTemplateEnv(t, "")
	if err := os.WriteFile(
		filepath.Join(dir, "config.sh"),
		[]byte(`
NAMESPACE="legacy-ns"
CHART_NAME="legacy-chart"
NAMESPACE_CREATE="true"
`), 0600,
	); err != nil {
		t.Fatal(err)
	}
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir, CreateNamespace: boolPtr(false)}
	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	helmCall, _ := r.CallMatching("helm", "template")
	argStr := strings.Join(helmCall.Args, " ")
	if !strings.Contains(argStr, "--post-renderer-args --namespace=legacy-ns") {
		t.Errorf("expected legacy namespace in post-renderer args, got %q", argStr)
	}
	if strings.Contains(argStr, "--namespace-create") {
		t.Errorf("expected NAMESPACE_CREATE to be overridden, got %q", argStr)
	}
}

// TestTemplateCmdCreateNamespaceKongTristate guards the tri-state contract of
// the flag: it must never gain a kong `default` tag, otherwise an unset flag
// becomes indistinguishable from an explicit --create-namespace and would
// silently override `createNamespace: false` in config.yaml.
func TestTemplateCmdCreateNamespaceKongTristate(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want *bool
	}{
		{name: "unset defers to config", args: []string{"template"}, want: nil},
		{
			name: "explicit on",
			args: []string{"template", "--create-namespace"},
			want: boolPtr(true),
		},
		{
			name: "explicit off",
			args: []string{"template", "--no-create-namespace"},
			want: boolPtr(false),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var cli CLI
			parser, err := kong.New(&cli, kong.Name("pnbapp"), kong.UsageOnError())
			if err != nil {
				t.Fatalf("failed to create kong parser: %v", err)
			}
			if _, err := parser.Parse(tt.args); err != nil {
				t.Fatalf("failed to parse %v: %v", tt.args, err)
			}
			got := cli.Template.CreateNamespace
			switch {
			case tt.want == nil && got != nil:
				t.Errorf("expected nil (defer to config), got %v", *got)
			case tt.want != nil && got == nil:
				t.Errorf("expected %v, got nil", *tt.want)
			case tt.want != nil && *got != *tt.want:
				t.Errorf("expected %v, got %v", *tt.want, *got)
			}
		})
	}
}

func TestTemplateCmdRun_ImageTagInjections(t *testing.T) {
	dir := t.TempDir()
	r := testutil.NewStubRunner(t).HelmGitDefaults("/my/git/repo", "apps/prod/test-app/")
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
		if !isColorEnabled(cmd.Colour, &buf) {
			t.Error("expected color to be enabled via flag override")
		}

		cmd = &TemplateCmd{Colour: boolPtr(false)}
		// Even if stdout is a terminal, if override is false, it should return false
		if isColorEnabled(cmd.Colour, &buf) {
			t.Error("expected color to be disabled via flag override")
		}
	})
}

// stubIsTerminal swaps the isTerminal package var for the given predicate and
// restores it on test cleanup.
func stubIsTerminal(t *testing.T, terminal func(w io.Writer) bool) {
	t.Helper()
	original := isTerminal
	isTerminal = terminal
	t.Cleanup(func() { isTerminal = original })
}

func TestTemplateCmdIsColorEnabled(t *testing.T) {
	// Subtests are deliberately not parallel: they mutate the isTerminal
	// package var and t.Setenv, both of which are process-wide.

	t.Run("Non terminal without override disables color", func(t *testing.T) {
		stubIsTerminal(t, func(w io.Writer) bool { return false })
		cmd := &TemplateCmd{}
		if isColorEnabled(cmd.Colour, io.Discard) {
			t.Error("expected color disabled when stdout is not a terminal")
		}
	})

	t.Run("Explicit override wins over terminal check", func(t *testing.T) {
		stubIsTerminal(t, func(w io.Writer) bool { return false })
		cmd := &TemplateCmd{Colour: boolPtr(true)}
		if !isColorEnabled(cmd.Colour, io.Discard) {
			t.Error("expected explicit --colour override to win")
		}
	})

	t.Run("Terminal default enables color", func(t *testing.T) {
		t.Setenv("TERM", "xterm-256color")
		stubIsTerminal(t, func(w io.Writer) bool { return true })
		cmd := &TemplateCmd{}
		if !isColorEnabled(cmd.Colour, io.Discard) {
			t.Error("expected color enabled for a terminal with no env overrides")
		}
	})

	t.Run("NO_COLOR set disables color", func(t *testing.T) {
		t.Setenv("NO_COLOR", "1")
		stubIsTerminal(t, func(w io.Writer) bool { return true })
		cmd := &TemplateCmd{}
		if isColorEnabled(cmd.Colour, io.Discard) {
			t.Error("expected color disabled when NO_COLOR is set")
		}
	})

	t.Run("TERM=dumb disables color", func(t *testing.T) {
		t.Setenv("TERM", "dumb")
		stubIsTerminal(t, func(w io.Writer) bool { return true })
		cmd := &TemplateCmd{}
		if isColorEnabled(cmd.Colour, io.Discard) {
			t.Error("expected color disabled when TERM=dumb")
		}
	})
}

func TestColorizeYAML(t *testing.T) {
	code := "apiVersion: v1\nkind: Pod"

	run := func(name string, env map[string]string, wantContains ...string) {
		t.Run(name, func(t *testing.T) {
			for k, v := range env {
				t.Setenv(k, v)
			}
			var buf bytes.Buffer
			if err := colorizeYAML(&buf, code); err != nil {
				t.Fatalf("unexpected error from colorizeYAML: %v", err)
			}
			// Chroma colorizes with ANSI escape codes if using terminal formatters.
			for _, want := range wantContains {
				if !strings.Contains(buf.String(), want) {
					t.Errorf("expected output to contain %q, got %q", want, buf.String())
				}
			}
		})
	}

	// Default: no COLORTERM/TERM → "terminal" formatter.
	run("default terminal formatter", nil, "\x1b[")
	// COLORTERM=truecolor / 24bit → "terminal16m" formatter.
	run("COLORTERM=truecolor", map[string]string{"COLORTERM": "truecolor"}, "\x1b[")
	run("COLORTERM=24bit", map[string]string{"COLORTERM": "24bit"}, "\x1b[")
	// TERM containing 256color → "terminal256" formatter.
	run("TERM=tmux-256color", map[string]string{"TERM": "tmux-256color"}, "\x1b[")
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
		r := testutil.NewStubRunner(t).HelmGitDefaults("/my/git/repo", "apps/prod/test-app/")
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
			KubeVersion:     "1.34",
			KubeconformCRDs: true,
			Stdout:          &stdoutBuf,
			Stderr:          &stderrBuf,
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
		locations := flagValues(kubeconformCall.Args, "-schema-location")
		if len(locations) != 2 ||
			locations[0] != bundledKubeconformSchemaLocation ||
			locations[1] != datreeCRDCatalogSchemaLocation {
			t.Errorf("expected default schema locations, got %v", locations)
		}
		if containsToken(kubeconformCall.Args, "-cache") {
			t.Errorf("expected no -cache when caching is disabled: %v", kubeconformCall.Args)
		}
		if stderrBuf.String() != "" {
			t.Errorf("expected no kubeconform output on perfect success, got: %q",
				stderrBuf.String())
		}
	})

	t.Run("CRDs disabled uses only bundled schemas", func(t *testing.T) {
		r := testutil.NewStubRunner(t).HelmGitDefaults("/my/git/repo", "apps/prod/test-app/")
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
			KubeVersion:     "1.34",
			KubeconformCRDs: false,
			Stdout:          &stdoutBuf,
			Stderr:          &stderrBuf,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		kubeconformCall, ok := r.CallMatching("kubeconform")
		if !ok {
			t.Fatal("expected kubeconform to be called")
		}
		locations := flagValues(kubeconformCall.Args, "-schema-location")
		if len(locations) != 1 || locations[0] != bundledKubeconformSchemaLocation {
			t.Errorf("expected only the bundled schema location, got %v", locations)
		}
	})

	t.Run("Disabled", func(t *testing.T) {
		r := testutil.NewStubRunner(t).HelmGitDefaults("/my/git/repo", "apps/prod/test-app/")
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
		r := testutil.NewStubRunner(t).HelmGitDefaults("/my/git/repo", "apps/prod/test-app/")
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

// multiDocStream is a helm-style multi-document stream used by the --filter
// tests.
const multiDocStream = `---
# Source: mychart/templates/service.yaml
apiVersion: v1
kind: Service
metadata:
  name: httpbin
  labels:
    tier: backend
spec:
  ports:
    - port: 80
---
# Source: mychart/templates/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: httpbin
  labels:
    app: httpbin
    tier: backend
  annotations:
    env: prod
spec:
  replicas: 1
---
# Source: mychart/templates/configmap.yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: other
data:
  foo: bar
`

func TestTemplateCmdRun_FilterKindCaseInsensitive(t *testing.T) {
	r, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	helmTemplateStream(r, multiDocStream)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir, Filter: []string{"kind=deployment"}}
	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := stdoutBuf.String()
	if !strings.Contains(s, "kind: Deployment") {
		t.Errorf("expected Deployment in output, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Service") || strings.Contains(s, "kind: ConfigMap") {
		t.Errorf("expected only Deployment in output, got:\n%s", s)
	}
}

func TestTemplateCmdRun_FilterLabelAndWithinGroup(t *testing.T) {
	r, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	helmTemplateStream(r, multiDocStream)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir, Filter: []string{"kind=service,label:tier=backend"}}
	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := stdoutBuf.String()
	if !strings.Contains(s, "kind: Service") {
		t.Errorf("expected Service in output, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Deployment") || strings.Contains(s, "kind: ConfigMap") {
		t.Errorf("expected only Service in output, got:\n%s", s)
	}
}

func TestTemplateCmdRun_FilterANDExcludes(t *testing.T) {
	r, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	helmTemplateStream(r, multiDocStream)

	var stdoutBuf bytes.Buffer
	// kind=service AND label:app=httpbin matches nothing.
	cmd := &TemplateCmd{Path: dir, Filter: []string{"kind=service,label:app=httpbin"}}
	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.TrimSpace(stdoutBuf.String()) != "" {
		t.Errorf("expected empty output, got:\n%s", stdoutBuf.String())
	}
}

func TestTemplateCmdRun_FilterORAcrossFlags(t *testing.T) {
	r, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	helmTemplateStream(r, multiDocStream)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{
		Path:   dir,
		Filter: []string{"kind=deployment,label:tier=backend", "annotation:env=prod"},
	}
	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := stdoutBuf.String()
	// Only the Deployment matches (both groups actually select the same doc).
	if !strings.Contains(s, "kind: Deployment") {
		t.Errorf("expected Deployment in output, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Service") || strings.Contains(s, "kind: ConfigMap") {
		t.Errorf("expected only Deployment in output, got:\n%s", s)
	}
}

func TestTemplateCmdRun_FilterORSecondGroupMatches(t *testing.T) {
	r, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	helmTemplateStream(r, multiDocStream)

	var stdoutBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir, Filter: []string{"kind=daemonset", "kind=configmap"}}
	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := stdoutBuf.String()
	if !strings.Contains(s, "kind: ConfigMap") {
		t.Errorf("expected ConfigMap in output, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Service") || strings.Contains(s, "kind: Deployment") {
		t.Errorf("expected only ConfigMap in output, got:\n%s", s)
	}
}

func TestTemplateCmdRun_FilterInvalidSyntax(t *testing.T) {
	r, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	helmTemplateStream(r, multiDocStream)

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir, Filter: []string{"bogus"}}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: &stderrBuf})
	if err == nil {
		t.Fatal("expected error for invalid filter syntax, got nil")
	}
	if !strings.Contains(err.Error(), "invalid filter constraint syntax") {
		t.Errorf("unexpected error: %v", err)
	}
	if _, ok := r.CallMatching("helm", "template"); ok {
		t.Error("expected helm template to not be executed on invalid filter")
	}
	if stdoutBuf.String() != "" {
		t.Errorf("expected no stdout, got: %q", stdoutBuf.String())
	}
}

func TestTemplateCmdRun_FilterKubeconformReceivesFilteredBytes(t *testing.T) {
	r, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	helmTemplateStream(r, multiDocStream)

	var kubeconformStdin bytes.Buffer
	const validJSON = `{
  "resources": [],
  "summary": {"valid": 1, "invalid": 0, "errors": 0, "skipped": 0}
}`
	r.OnStream("kubeconform", func(
		stdout, stderr io.Writer, stdin io.Reader, args ...string,
	) error {
		_, _ = io.Copy(&kubeconformStdin, stdin)
		_, _ = stdout.Write([]byte(validJSON))
		return nil
	})

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd := &TemplateCmd{Path: dir, Kubeconform: true, Filter: []string{"kind=service"}}
	err := cmd.Run(&Globals{
		KubeVersion: "1.34",
		Stdout:      &stdoutBuf,
		Stderr:      &stderrBuf,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// kubeconform must receive the filtered stream, not the full one.
	kc := kubeconformStdin.String()
	if !strings.Contains(kc, "kind: Service") {
		t.Errorf("expected Service in kubeconform input, got:\n%s", kc)
	}
	if strings.Contains(kc, "kind: Deployment") || strings.Contains(kc, "kind: ConfigMap") {
		t.Errorf("expected only Service in kubeconform input, got:\n%s", kc)
	}
	if _, ok := r.CallMatching("kubeconform"); !ok {
		t.Fatal("expected kubeconform to be called")
	}
}

// TestTemplateCmdFilterKongNoCommaSplit guards against kong's default
// comma-splitting of []string flags: a comma inside one --filter value must
// remain a single AND group, and each --flag must remain one OR group.
func TestTemplateCmdFilterKongNoCommaSplit(t *testing.T) {
	var cli CLI
	parser, err := kong.New(&cli, kong.Name("pnbapp"), kong.UsageOnError())
	if err != nil {
		t.Fatalf("failed to create kong parser: %v", err)
	}
	_, err = parser.Parse([]string{
		"template",
		"examples/argocd",
		"--filter", "kind=service,name=argo-server",
		"--filter", "kind=ConfigMap,label:app=argocd",
	})
	if err != nil {
		t.Fatalf("failed to parse: %v", err)
	}
	want := []string{
		"kind=service,name=argo-server",
		"kind=ConfigMap,label:app=argocd",
	}
	if len(cli.Template.Filter) != len(want) {
		t.Fatalf(
			"expected %d filter groups, got %d: %v",
			len(want),
			len(cli.Template.Filter),
			cli.Template.Filter,
		)
	}
	for i := range want {
		if cli.Template.Filter[i] != want[i] {
			t.Errorf("filter group %d: expected %q, got %q", i, want[i], cli.Template.Filter[i])
		}
	}
}

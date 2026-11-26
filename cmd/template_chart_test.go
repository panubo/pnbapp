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

// newChartEnv creates a temp Helm chart directory (containing a Chart.yaml)
// under a fresh root and registers the helm-version pre-flight handler.
// It returns the stub runner and the chart directory.
func newChartEnv(t *testing.T, chartName string) (*testutil.StubRunner, string) {
	t.Helper()
	root := t.TempDir()
	chartDir := filepath.Join(root, chartName)
	if err := os.MkdirAll(chartDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(chartDir, "Chart.yaml"),
		[]byte("apiVersion: v2\nname: "+chartName+"\nversion: 0.1.0\n"), 0600,
	); err != nil {
		t.Fatal(err)
	}
	r := testutil.NewStubRunner(t).On(
		"helm",
		func(...string) ([]byte, error) {
			return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
		},
		"version",
	)
	return r, chartDir
}

func TestTemplateChartModeHelp(t *testing.T) {
	help := (&TemplateCmd{}).Help()
	for _, want := range []string{
		"Chart mode",
		"pnbapp template chart ./mychart",
		"-- -f values-prod.yaml --set image.tag=dev",
		"--filter kind=deployment -- -n dev",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help text missing %q", want)
		}
	}
}

func TestTemplateChartModeMissingPath(t *testing.T) {
	_, _ = newChartEnv(t, "mychart")
	cmd := &TemplateCmd{Path: "chart"}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected error for missing chart path, got nil")
	}
	if !strings.Contains(err.Error(), "chart path required") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestTemplateChartModeStrayPositional(t *testing.T) {
	_, _ = newChartEnv(t, "mychart")
	cmd := &TemplateCmd{Path: "chart", Rest: []string{"./mychart", "extra"}}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected error for stray positional argument, got nil")
	}
	if !strings.Contains(err.Error(), "unexpected argument(s)") {
		t.Errorf("unexpected error: %v", err)
	}
}

// TestTemplateChartModeRejectsCreateNamespaceFlag: chart mode has no pnbapp
// config and never adds a post-renderer, so the namespace flag is rejected
// rather than silently ignored.
func TestTemplateChartModeRejectsCreateNamespaceFlag(t *testing.T) {
	_, chartDir := newChartEnv(t, "mychart")

	for _, flag := range []*bool{boolPtr(true), boolPtr(false)} {
		cmd := &TemplateCmd{Path: "chart", Rest: []string{chartDir}, CreateNamespace: flag}
		err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
		if err == nil {
			t.Fatalf("expected error for --[no-]create-namespace in chart mode, got nil")
		}
		if !strings.Contains(err.Error(), "not supported in 'template chart' mode") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}

func TestTemplateChartModeNotADirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _ = newChartEnv(t, "mychart")
	cmd := &TemplateCmd{Path: "chart", Rest: []string{file}}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected error for non-directory chart path, got nil")
	}
	if !strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestTemplateChartModeNotAChart(t *testing.T) {
	_, _ = newChartEnv(t, "mychart")
	cmd := &TemplateCmd{Path: "chart", Rest: []string{t.TempDir()}}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected error for directory without Chart.yaml, got nil")
	}
	if !strings.Contains(err.Error(), "does not appear to be a Helm chart") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestTemplateChartModeDryRun(t *testing.T) {
	_, chartDir := newChartEnv(t, "mychart")

	var stderrBuf bytes.Buffer
	cmd := &TemplateCmd{Path: "chart", Rest: []string{chartDir}}
	err := cmd.Run(
		&Globals{DryRun: true, KubeVersion: "1.34", Stdout: io.Discard, Stderr: &stderrBuf},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	output := stderrBuf.String()
	if !strings.Contains(output, "+ [Dryrun] helm template") {
		t.Errorf("expected '+ [Dryrun] helm template' in output, got: %q", output)
	}
	for _, want := range []string{
		"--skip-tests",
		"--devel",
		"--kube-version 1.34",
		"--api-versions monitoring.coreos.com/v1",
		// release name defaults to the chart directory base name
		"mychart " + chartDir,
	} {
		if !strings.Contains(output, want) {
			t.Errorf("expected %q in dryrun helm args, got: %q", want, output)
		}
	}
	// No post-renderer: chart mode is for raw chart development.
	if strings.Contains(output, "--post-renderer") {
		t.Errorf("chart mode should not use the pnbapp post-renderer, got: %q", output)
	}
}

func TestTemplateChartModeExecuteStream(t *testing.T) {
	r, chartDir := newChartEnv(t, "mychart")
	r.OnStream("helm", func(stdout, stderr io.Writer, stdin io.Reader, args ...string) error {
		_, _ = stdout.Write([]byte(podManifest))
		return nil
	}, "template")

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd := &TemplateCmd{Path: "chart", Rest: []string{chartDir}}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: &stderrBuf})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := r.CallMatching("helm", "template"); !ok {
		t.Fatal("expected helm template to be executed")
	}
	if !strings.Contains(stdoutBuf.String(), "apiVersion: v1") {
		t.Errorf("expected template output on stdout, got %q", stdoutBuf.String())
	}
	if stderrBuf.Len() != 0 {
		t.Errorf("expected no stderr output, got: %q", stderrBuf.String())
	}
}

func TestTemplateChartModePassthroughArgs(t *testing.T) {
	_, chartDir := newChartEnv(t, "mychart")

	var stderrBuf bytes.Buffer
	cmd := &TemplateCmd{Path: "chart", Rest: []string{chartDir}}
	g := &Globals{
		DryRun:      true,
		KubeVersion: "1.34",
		Stdout:      io.Discard,
		Stderr:      &stderrBuf,
		Passthrough: []string{
			"-f",
			"values-prod.yaml",
			"--set",
			"image.tag=dev",
			"--namespace",
			"dev",
		},
	}
	err := cmd.Run(g)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	output := stderrBuf.String()
	for _, want := range []string{"-f values-prod.yaml", "--set image.tag=dev", "--namespace dev"} {
		if !strings.Contains(output, want) {
			t.Errorf("expected %q in dryrun helm args, got: %q", want, output)
		}
	}
	// Passthrough args are appended last so they can override the defaults.
	if idxSet, idxKv := strings.Index(
		output,
		"--set image.tag=dev",
	), strings.Index(
		output,
		"--kube-version",
	); idxSet < 0 || idxKv < 0 ||
		idxSet < idxKv {
		t.Errorf("expected passthrough args after defaults, got: %q", output)
	}
}

func TestTemplateChartModeFilter(t *testing.T) {
	r, chartDir := newChartEnv(t, "mychart")
	manifest := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: a-pod\n---\napiVersion: v1\nkind: Service\nmetadata:\n  name: a-svc\n"
	r.OnStream("helm", func(stdout, stderr io.Writer, stdin io.Reader, args ...string) error {
		_, _ = stdout.Write([]byte(manifest))
		return nil
	}, "template")

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd := &TemplateCmd{Path: "chart", Rest: []string{chartDir}, Filter: []string{"kind=pod"}}
	err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: &stderrBuf})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := stdoutBuf.String()
	if !strings.Contains(out, "kind: Pod") {
		t.Errorf("expected Pod to survive the filter, got: %q", out)
	}
	if strings.Contains(out, "kind: Service") {
		t.Errorf("expected Service to be filtered out, got: %q", out)
	}
}

func TestTemplateModeStrayPositionalRejected(t *testing.T) {
	_, dir := newTemplateEnv(t, "chart: mychart\nrepoURL: https://example.com/charts\n")
	cmd := &TemplateCmd{Path: dir, Rest: []string{"stray"}}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected error for stray positional in pnbapp mode, got nil")
	}
	if !strings.Contains(err.Error(), "unexpected argument(s)") {
		t.Errorf("unexpected error: %v", err)
	}
}

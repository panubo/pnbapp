package cmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("failed to create parent directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write %s: %v", path, err)
	}
}

func newLocalTestApp(t *testing.T, chartYAML string) (repoDir, appDir string) {
	t.Helper()
	repoDir = t.TempDir()
	appDir = filepath.Join(repoDir, "apps", "myapp")
	writeTestFile(t, filepath.Join(appDir, "config.yaml"), "chart: mychart\n")
	writeTestFile(t, filepath.Join(repoDir, "charts", "mychart", "Chart.yaml"), chartYAML)
	return repoDir, appDir
}

func writeChartArchive(
	t *testing.T,
	dir, filename, chartName, chartYAML string,
) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("failed to create archive dir: %v", err)
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	content := []byte(chartYAML)
	if err := tw.WriteHeader(&tar.Header{
		Name: chartName + "/Chart.yaml",
		Mode: 0o600,
		Size: int64(len(content)),
	}); err != nil {
		t.Fatalf("failed to write tar header: %v", err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatalf("failed to write tar content: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("failed to close tar writer: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("failed to close gzip writer: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, filename), buf.Bytes(), 0o600); err != nil {
		t.Fatalf("failed to write chart archive: %v", err)
	}
}

func TestAppChartPrintsLocalChartVerbatim(t *testing.T) {
	content := "# a comment that must survive\napiVersion: v2\nname:   mychart\nversion: 0.1.0"
	repoDir, appDir := newLocalTestApp(t, content)

	testutil.NewStubRunner(t).On("git", func(...string) ([]byte, error) {
		return []byte(repoDir), nil
	}, "rev-parse", "--show-toplevel")

	var stdout bytes.Buffer
	cmd := &AppChartCmd{Path: appDir}
	if err := cmd.Run(&Globals{Stdout: &stdout, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stdout.String() != content {
		t.Errorf("expected verbatim Chart.yaml;\n got: %q\nwant: %q", stdout.String(), content)
	}
}

func TestAppChartPrintsRemoteChartVerbatim(t *testing.T) {
	content := "# original chart comment\napiVersion: v2\nname: mychart\nversion: 1.2.3\n"
	appDir := t.TempDir()
	writeTestFile(t, filepath.Join(appDir, "config.yaml"), `chart: mychart
repoURL: https://example.com/charts
targetRevision: 1.2.3
`)

	runner := testutil.NewStubRunner(t).On("helm", func(args ...string) ([]byte, error) {
		writeChartArchive(
			t,
			argAfter(args, "--destination"),
			"mychart-1.2.3.tgz",
			"mychart",
			content,
		)
		return nil, nil
	}, "pull")

	var stdout bytes.Buffer
	cmd := &AppChartCmd{Path: appDir}
	if err := cmd.Run(&Globals{Stdout: &stdout, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stdout.String() != content {
		t.Errorf("expected verbatim Chart.yaml;\n got: %q\nwant: %q", stdout.String(), content)
	}

	call, ok := runner.CallMatching("helm", "pull", "mychart")
	if !ok {
		t.Fatalf("expected helm pull call, got %+v", runner.Calls)
	}
	if !contains(call.Args, "--repo") || !contains(call.Args, "https://example.com/charts") {
		t.Errorf("expected --repo argument in helm pull call: %v", call.Args)
	}
	if !contains(call.Args, "--version") || !contains(call.Args, "1.2.3") {
		t.Errorf("expected --version argument in helm pull call: %v", call.Args)
	}
}

func TestAppChartLegacyRemoteChart(t *testing.T) {
	content := "# legacy remote chart\napiVersion: v2\nname: staticsite\nversion: 1.2.3\n"
	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "myapp")
	writeTestFile(t, filepath.Join(appDir, "config.sh"), `CHART_NAME="panubo/staticsite"
CHART_VERSION="1.2.3"
`)

	runner := testutil.NewStubRunner(t)
	runner.On("git", func(...string) ([]byte, error) {
		return []byte(repoDir), nil
	}, "rev-parse", "--show-toplevel")
	runner.On("helm", func(args ...string) ([]byte, error) {
		writeChartArchive(
			t, argAfter(args, "--destination"), "staticsite-1.2.3.tgz", "staticsite", content,
		)
		return nil, nil
	}, "pull")

	var stdout, stderr bytes.Buffer
	cmd := &AppChartCmd{Path: appDir}
	if err := cmd.Run(&Globals{Stdout: &stdout, Stderr: &stderr}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stdout.String() != content {
		t.Errorf("expected verbatim Chart.yaml;\n got: %q\nwant: %q", stdout.String(), content)
	}
	if !strings.Contains(stderr.String(), "Support for config.sh will be dropped") {
		t.Errorf("expected config.sh deprecation warning, got: %q", stderr.String())
	}

	call, ok := runner.CallMatching("helm", "pull", "panubo/staticsite")
	if !ok {
		t.Fatalf("expected helm pull for remote legacy chart, got %+v", runner.Calls)
	}
	if contains(call.Args, "--repo") {
		t.Errorf("did not expect --repo for a legacy repo/chart reference: %v", call.Args)
	}
}

func TestAppChartMissingConfig(t *testing.T) {
	cmd := &AppChartCmd{Path: t.TempDir()}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil ||
		!strings.Contains(err.Error(), "does not contain either config.yaml or config.sh") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAppChartRejectsFilePath(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, configPath, "chart: mychart\n")

	cmd := &AppChartCmd{Path: configPath}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAppChartLegacyConfig(t *testing.T) {
	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "myapp")
	writeTestFile(t, filepath.Join(appDir, "config.sh"), "CHART_VERSION=1.2.3\n")

	content := "# legacy chart\napiVersion: v2\nname: myapp\nversion: 1.2.3\n"
	writeTestFile(t, filepath.Join(repoDir, "charts", "myapp", "Chart.yaml"), content)

	testutil.NewStubRunner(t).On("git", func(...string) ([]byte, error) {
		return []byte(repoDir), nil
	}, "rev-parse", "--show-toplevel")

	var stdout, stderr bytes.Buffer
	cmd := &AppChartCmd{Path: appDir}
	if err := cmd.Run(&Globals{Stdout: &stdout, Stderr: &stderr}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stdout.String() != content {
		t.Errorf("expected verbatim Chart.yaml;\n got: %q\nwant: %q", stdout.String(), content)
	}
	if !strings.Contains(stderr.String(), "Support for config.sh will be dropped") {
		t.Errorf("expected config.sh deprecation warning, got: %q", stderr.String())
	}
}

func TestAppChartLegacyChartsRoot(t *testing.T) {
	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "myapp")
	writeTestFile(
		t,
		filepath.Join(appDir, "config.sh"),
		"CHART_NAME=\"${CHARTS_ROOT}/vendor-chart\"\n",
	)

	content := "# charts-root chart\napiVersion: v2\nname: vendor-chart\nversion: 1.2.3\n"
	writeTestFile(t, filepath.Join(repoDir, "charts", "vendor-chart", "Chart.yaml"), content)

	testutil.NewStubRunner(t).On("git", func(...string) ([]byte, error) {
		return []byte(repoDir), nil
	}, "rev-parse", "--show-toplevel")

	var stdout, stderr bytes.Buffer
	cmd := &AppChartCmd{Path: appDir}
	if err := cmd.Run(&Globals{Stdout: &stdout, Stderr: &stderr}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stdout.String() != content {
		t.Errorf("expected verbatim Chart.yaml;\n got: %q\nwant: %q", stdout.String(), content)
	}
	if !strings.Contains(stderr.String(), "Support for config.sh will be dropped") {
		t.Errorf("expected config.sh deprecation warning, got: %q", stderr.String())
	}
}

func TestAppImages(t *testing.T) {
	chartYAML := `apiVersion: v2
name: mychart
version: 0.1.0
annotations:
  artifacthub.io/images: |
    - name: privatebin
      image: privatebin/nginx-fpm-alpine:2.1.1
    - name: helper
      image: ghcr.io/example/helper:v2
`
	repoDir, appDir := newLocalTestApp(t, chartYAML)
	writeTestFile(t, filepath.Join(appDir, "values.yaml"), "replicaCount: 1\n")

	rendered := `---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: privatebin
spec:
  template:
    spec:
      containers:
        - name: web
          image: privatebin/nginx-fpm-alpine:2.1.1
        - name: duplicate
          image: privatebin/nginx-fpm-alpine:2.1.1
---
apiVersion: v1
kind: Pod
metadata:
  name: sidecar
spec:
  containers:
    - image: busybox:1.36
`

	runner := testutil.NewStubRunner(t).HelmGitDefaults(repoDir, "apps/myapp/")
	runner.On("helm", func(...string) ([]byte, error) {
		return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
	}, "version")
	helmTemplateStream(runner, rendered)

	var stdout bytes.Buffer
	cmd := &AppImagesCmd{Path: appDir, Kubeconform: false}
	if err := cmd.Run(&Globals{
		KubeVersion: "1.34",
		Stdout:      &stdout,
		Stderr:      io.Discard,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	call, ok := runner.CallMatching("helm", "template")
	if !ok {
		t.Fatalf("expected helm template call for configured chart, got %+v", runner.Calls)
	}
	valuesPassed := false
	for _, arg := range call.Args {
		if filepath.Base(arg) == "values.yaml" {
			valuesPassed = true
			break
		}
	}
	if !contains(call.Args, "-f") || !valuesPassed {
		t.Errorf("expected app values file to be passed to helm: %v", call.Args)
	}
	if !contains(call.Args, "--post-renderer") {
		t.Errorf("expected template post-renderer args in helm call: %v", call.Args)
	}

	output := stdout.String()
	for _, want := range []string{
		"IMAGE",
		"SOURCE",
		"privatebin/nginx-fpm-alpine:2.1.1",
		"Chart.yaml (artifacthub.io/images: privatebin)",
		"rendered manifest #1 (Deployment/privatebin)",
		"ghcr.io/example/helper:v2",
		"Chart.yaml (artifacthub.io/images: helper)",
		"busybox:1.36",
		"rendered manifest #2 (Pod/sidecar)",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}

	// The duplicate image in the same rendered resource is collapsed.
	if got := strings.Count(output, "rendered manifest #1 (Deployment/privatebin)"); got != 1 {
		t.Errorf("expected duplicate image to be collapsed, got %d occurrences:\n%s", got, output)
	}
}

func TestAppImagesLegacyConfig(t *testing.T) {
	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "myapp")
	writeTestFile(t, filepath.Join(appDir, "config.sh"), "CHART_VERSION=1.2.3\n")

	chartYAML := `apiVersion: v2
name: myapp
version: 1.2.3
annotations:
  artifacthub.io/images: |
    - name: legacy
      image: example/legacy:1.2.3
`
	writeTestFile(t, filepath.Join(repoDir, "charts", "myapp", "Chart.yaml"), chartYAML)

	rendered := `apiVersion: v1
kind: Pod
metadata:
  name: legacy
spec:
  containers:
    - image: example/legacy:1.2.3
`

	runner := testutil.NewStubRunner(t).HelmGitDefaults(repoDir, "apps/myapp/")
	runner.On("helm", func(...string) ([]byte, error) {
		return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
	}, "version")
	helmTemplateStream(runner, rendered)

	var stdout, stderr bytes.Buffer
	cmd := &AppImagesCmd{Path: appDir, Kubeconform: false}
	if err := cmd.Run(&Globals{
		KubeVersion: "1.34",
		Stdout:      &stdout,
		Stderr:      &stderr,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(stderr.String(), "Support for config.sh will be dropped") {
		t.Errorf("expected config.sh deprecation warning, got: %q", stderr.String())
	}
	output := stdout.String()
	for _, want := range []string{
		"example/legacy:1.2.3",
		"Chart.yaml (artifacthub.io/images: legacy)",
		"rendered manifest #1 (Pod/legacy)",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}

	call, ok := runner.CallMatching("helm", "template")
	if !ok {
		t.Fatalf("expected helm template call, got %+v", runner.Calls)
	}
	if !hasArgSuffix(call.Args, filepath.Join("charts", "myapp")) {
		t.Errorf("expected legacy default chart path in helm args: %v", call.Args)
	}
}

func TestAppImagesLegacyChartsRoot(t *testing.T) {
	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "myapp")
	writeTestFile(
		t,
		filepath.Join(appDir, "config.sh"),
		"CHART_NAME=\"${CHARTS_ROOT}/vendor-chart\"\nCHART_VERSION=1.2.3\n",
	)

	chartYAML := `apiVersion: v2
name: vendor-chart
version: 1.2.3
annotations:
  artifacthub.io/images: |
    - name: charts-root
      image: example/charts-root:1.2.3
`
	writeTestFile(t, filepath.Join(repoDir, "charts", "vendor-chart", "Chart.yaml"), chartYAML)

	rendered := `apiVersion: v1
kind: Pod
metadata:
  name: charts-root
spec:
  containers:
    - image: example/charts-root:1.2.3
`

	runner := testutil.NewStubRunner(t).HelmGitDefaults(repoDir, "apps/myapp/")
	helmTemplateStream(runner, rendered)

	var stdout, stderr bytes.Buffer
	cmd := &AppImagesCmd{Path: appDir, Kubeconform: false}
	if err := cmd.Run(&Globals{
		KubeVersion: "1.34",
		Stdout:      &stdout,
		Stderr:      &stderr,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(stderr.String(), "Support for config.sh will be dropped") {
		t.Errorf("expected config.sh deprecation warning, got: %q", stderr.String())
	}
	output := stdout.String()
	for _, want := range []string{
		"Chart.yaml (artifacthub.io/images: charts-root)",
		"rendered manifest #1 (Pod/charts-root)",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}

	call, ok := runner.CallMatching("helm", "template")
	if !ok {
		t.Fatalf("expected helm template call, got %+v", runner.Calls)
	}
	wantChartPath := filepath.Join(repoDir, "charts", "vendor-chart")
	if !contains(call.Args, wantChartPath) {
		t.Errorf("expected charts-root chart path %q in helm args: %v", wantChartPath, call.Args)
	}
}

func TestAppImagesLegacyRemoteChart(t *testing.T) {
	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "myapp")
	writeTestFile(t, filepath.Join(appDir, "config.sh"), `CHART_NAME="panubo/staticsite"
CHART_VERSION="1.2.3"
`)

	chartYAML := `apiVersion: v2
name: staticsite
version: 1.2.3
annotations:
  artifacthub.io/images: |
    - name: legacy-remote
      image: example/legacy-remote:1.2.3
`
	rendered := `apiVersion: v1
kind: Pod
metadata:
  name: legacy-remote
spec:
  containers:
    - image: example/legacy-remote:1.2.3
`

	runner := testutil.NewStubRunner(t).HelmGitDefaults(repoDir, "apps/myapp/")
	runner.On("helm", func(args ...string) ([]byte, error) {
		writeChartArchive(
			t, argAfter(args, "--destination"), "staticsite-1.2.3.tgz", "staticsite", chartYAML,
		)
		return nil, nil
	}, "pull")
	helmTemplateStream(runner, rendered)

	var stdout, stderr bytes.Buffer
	cmd := &AppImagesCmd{Path: appDir, Kubeconform: false}
	if err := cmd.Run(&Globals{
		KubeVersion: "1.34",
		Stdout:      &stdout,
		Stderr:      &stderr,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(stderr.String(), "Support for config.sh will be dropped") {
		t.Errorf("expected config.sh deprecation warning, got: %q", stderr.String())
	}
	output := stdout.String()
	for _, want := range []string{
		"example/legacy-remote:1.2.3",
		"Chart.yaml (artifacthub.io/images: legacy-remote)",
		"rendered manifest #1 (Pod/legacy-remote)",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}
}

func TestAppImagesNoImages(t *testing.T) {
	repoDir, appDir := newLocalTestApp(
		t,
		"apiVersion: v2\nname: mychart\nversion: 0.1.0\n",
	)

	runner := testutil.NewStubRunner(t).HelmGitDefaults(repoDir, "apps/myapp/")
	runner.On("helm", func(...string) ([]byte, error) {
		return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
	}, "version")
	helmTemplateStream(
		runner,
		"---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cfg\n",
	)

	var stdout bytes.Buffer
	cmd := &AppImagesCmd{Path: appDir, Kubeconform: false}
	if err := cmd.Run(&Globals{
		KubeVersion: "1.34",
		Stdout:      &stdout,
		Stderr:      io.Discard,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if output := stdout.String(); output != "IMAGE  SOURCE\n" {
		t.Errorf("unexpected output for app without images: %q", output)
	}
}

func TestAppImagesDryRun(t *testing.T) {
	repoDir, appDir := newLocalTestApp(
		t,
		"apiVersion: v2\nname: mychart\nversion: 0.1.0\n",
	)
	runner := testutil.NewStubRunner(t).HelmGitDefaults(repoDir, "apps/myapp/")
	runner.On("helm", func(...string) ([]byte, error) {
		return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
	}, "version")

	var stderr bytes.Buffer
	cmd := &AppImagesCmd{Path: appDir, Kubeconform: false}
	if err := cmd.Run(&Globals{
		DryRun:      true,
		KubeVersion: "1.34",
		Stdout:      io.Discard,
		Stderr:      &stderr,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(stderr.String(), "+ [Dryrun] helm") ||
		!strings.Contains(stderr.String(), "template") {
		t.Errorf("expected dryrun command in stderr, got %q", stderr.String())
	}
	if _, ok := runner.CallMatching("helm", "template"); ok {
		t.Error("did not expect helm template to run in dryrun mode")
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func argAfter(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func hasArgSuffix(args []string, suffix string) bool {
	for _, arg := range args {
		if strings.HasSuffix(arg, suffix) {
			return true
		}
	}
	return false
}

package cmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
	"gopkg.in/yaml.v3"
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

func TestAppChartLegacyRelativeChartPath(t *testing.T) {
	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "myapp")
	writeTestFile(
		t,
		filepath.Join(appDir, "config.sh"),
		"CHART_NAME=\"../../charts/vendor-chart\"\n",
	)

	content := "# relative chart\napiVersion: v2\nname: vendor-chart\nversion: 1.2.3\n"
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

func TestAppChartMissingChartYAML(t *testing.T) {
	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "myapp")
	writeTestFile(t, filepath.Join(appDir, "config.yaml"), "chart: mychart\n")
	if err := os.MkdirAll(filepath.Join(repoDir, "charts", "mychart"), 0o750); err != nil {
		t.Fatalf("failed to create chart dir: %v", err)
	}

	testutil.NewStubRunner(t).On("git", func(...string) ([]byte, error) {
		return []byte(repoDir), nil
	}, "rev-parse", "--show-toplevel")

	cmd := &AppChartCmd{Path: appDir}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "failed to read Chart.yaml for local chart") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAppChartMalformedChartYAMLIsReturnedVerbatim(t *testing.T) {
	content := "apiVersion: v2\nname: [unterminated\n"
	repoDir, appDir := newLocalTestApp(t, content)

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
	if stderr.Len() != 0 {
		t.Errorf("expected no warning, got: %q", stderr.String())
	}
}

func TestAppImagesMissingChartYAML(t *testing.T) {
	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "myapp")
	writeTestFile(t, filepath.Join(appDir, "config.yaml"), "chart: mychart\n")
	if err := os.MkdirAll(filepath.Join(repoDir, "charts", "mychart"), 0o750); err != nil {
		t.Fatalf("failed to create chart dir: %v", err)
	}

	testutil.NewStubRunner(t).On("git", func(...string) ([]byte, error) {
		return []byte(repoDir), nil
	}, "rev-parse", "--show-toplevel")

	cmd := &AppImagesCmd{Path: appDir, Kubeconform: false}
	err := cmd.Run(&Globals{KubeVersion: "1.34", Stdout: io.Discard, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "failed to read Chart.yaml for local chart") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAppImagesMalformedChartYAML(t *testing.T) {
	repoDir, appDir := newLocalTestApp(t, "apiVersion: v2\nname: [unterminated\n")
	testutil.NewStubRunner(t).On("git", func(...string) ([]byte, error) {
		return []byte(repoDir), nil
	}, "rev-parse", "--show-toplevel")

	var stdout, stderr bytes.Buffer
	cmd := &AppImagesCmd{Path: appDir, Kubeconform: false}
	err := cmd.Run(&Globals{
		KubeVersion: "1.34",
		Stdout:      &stdout,
		Stderr:      &stderr,
	})
	if err == nil || !strings.Contains(err.Error(), "failed to parse Chart.yaml") {
		t.Fatalf("unexpected error: %v", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("expected no stdout on Chart.yaml error, got: %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("expected no warning on Chart.yaml error, got: %q", stderr.String())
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

	// Both containers in the Deployment use the same image, but they are
	// distinct sources and therefore produce two rows in the table.
	if got := strings.Count(output, "rendered manifest #1 (Deployment/privatebin)"); got != 2 {
		t.Errorf("expected two container sources, got %d occurrences:\n%s", got, output)
	}
}

type appImagesReportTest struct {
	SchemaVersion int `json:"schemaVersion" yaml:"schemaVersion"`
	App           struct {
		Path         string `json:"path"         yaml:"path"`
		AbsolutePath string `json:"absolutePath" yaml:"absolutePath"`
		RepoRoot     string `json:"repoRoot"     yaml:"repoRoot"`
		ConfigFile   string `json:"configFile"   yaml:"configFile"`
		ConfigType   string `json:"configType"   yaml:"configType"`
	} `json:"app"           yaml:"app"`
	Chart struct {
		Name        string `json:"name"        yaml:"name"`
		Version     string `json:"version"     yaml:"version"`
		SourceType  string `json:"sourceType"  yaml:"sourceType"`
		Repository  string `json:"repository"  yaml:"repository"`
		Reference   string `json:"reference"   yaml:"reference"`
		ReleaseName string `json:"releaseName" yaml:"releaseName"`
		Namespace   string `json:"namespace"   yaml:"namespace"`
	} `json:"chart"         yaml:"chart"`
	Images []struct {
		Image   string `json:"image" yaml:"image"`
		Sources []struct {
			Type          string  `json:"type"          yaml:"type"`
			Annotation    string  `json:"annotation"    yaml:"annotation"`
			EntryName     string  `json:"entryName"     yaml:"entryName"`
			Document      int     `json:"document"      yaml:"document"`
			APIVersion    string  `json:"apiVersion"    yaml:"apiVersion"`
			Kind          string  `json:"kind"          yaml:"kind"`
			Namespace     *string `json:"namespace"     yaml:"namespace"`
			Name          string  `json:"name"          yaml:"name"`
			FieldPath     string  `json:"fieldPath"     yaml:"fieldPath"`
			ContainerType string  `json:"containerType" yaml:"containerType"`
			ContainerName string  `json:"containerName" yaml:"containerName"`
		} `json:"sources" yaml:"sources"`
	} `json:"images"        yaml:"images"`
	Warnings []string `json:"warnings"      yaml:"warnings"`
	Errors   []string `json:"errors"        yaml:"errors"`
}

func TestAppImagesStructuredOutput(t *testing.T) {
	chartYAML := `apiVersion: v2
name: mychart
version: 0.1.0
annotations:
  artifacthub.io/images: |
    - name: privatebin
      image: privatebin/nginx-fpm-alpine:2.1.1
`
	repoDir, appDir := newLocalTestApp(t, chartYAML)
	rendered := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: privatebin
spec:
  template:
    spec:
      containers:
        - name: privatebin
          image: privatebin/nginx-fpm-alpine:2.1.1
`

	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			runner := testutil.NewStubRunner(t).HelmGitDefaults(repoDir, "apps/myapp/")
			helmTemplateStream(runner, rendered)

			var stdout bytes.Buffer
			cmd := &AppImagesCmd{Path: appDir, Kubeconform: false, Output: format}
			if err := cmd.Run(&Globals{
				KubeVersion: "1.34",
				Stdout:      &stdout,
				Stderr:      io.Discard,
			}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			var report appImagesReportTest
			switch format {
			case "json":
				if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
					t.Fatalf("invalid JSON output: %v\n%s", err, stdout.String())
				}
			case "yaml":
				if err := yaml.Unmarshal(stdout.Bytes(), &report); err != nil {
					t.Fatalf("invalid YAML output: %v\n%s", err, stdout.String())
				}
			}

			if report.SchemaVersion != 1 {
				t.Errorf("schemaVersion = %d, want 1", report.SchemaVersion)
			}
			if report.App.Path != "apps/myapp" {
				t.Errorf("app.path = %q, want apps/myapp", report.App.Path)
			}
			absAppDir, _ := filepath.Abs(appDir)
			if report.App.AbsolutePath != absAppDir {
				t.Errorf("app.absolutePath = %q, want %q", report.App.AbsolutePath, absAppDir)
			}
			if report.App.RepoRoot != repoDir {
				t.Errorf("app.repoRoot = %q, want %q", report.App.RepoRoot, repoDir)
			}
			if report.App.ConfigFile != "apps/myapp/config.yaml" {
				t.Errorf("app.configFile = %q", report.App.ConfigFile)
			}
			if report.App.ConfigType != "yaml" {
				t.Errorf("app.configType = %q", report.App.ConfigType)
			}

			if report.Chart.Name != "mychart" || report.Chart.Version != "0.1.0" {
				t.Errorf("unexpected chart metadata: %+v", report.Chart)
			}
			if report.Chart.SourceType != "local" || report.Chart.Reference != "mychart" {
				t.Errorf("unexpected chart source: %+v", report.Chart)
			}
			if report.Chart.ReleaseName != "myapp-apps" || report.Chart.Namespace != "myapp-apps" {
				t.Errorf("unexpected chart identity: %+v", report.Chart)
			}

			if len(report.Images) != 1 || len(report.Images[0].Sources) != 2 {
				t.Fatalf("unexpected images: %+v", report.Images)
			}
			if report.Images[0].Image != "privatebin/nginx-fpm-alpine:2.1.1" {
				t.Errorf("unexpected image: %+v", report.Images[0])
			}

			chartSource := report.Images[0].Sources[0]
			if chartSource.Type != "chart.yaml" ||
				chartSource.Annotation != "artifacthub.io/images" ||
				chartSource.EntryName != "privatebin" {
				t.Errorf("unexpected chart source: %+v", chartSource)
			}

			manifestSource := report.Images[0].Sources[1]
			if manifestSource.Type != "manifest" ||
				manifestSource.Document != 1 ||
				manifestSource.APIVersion != "apps/v1" ||
				manifestSource.Kind != "Deployment" ||
				manifestSource.Namespace != nil ||
				manifestSource.Name != "privatebin" ||
				manifestSource.FieldPath != "spec.template.spec.containers[0].image" ||
				manifestSource.ContainerType != "containers" ||
				manifestSource.ContainerName != "privatebin" {
				t.Errorf("unexpected manifest source: %+v", manifestSource)
			}

			if len(report.Warnings) != 0 || len(report.Errors) != 0 {
				t.Errorf("expected empty warnings/errors: %+v %+v", report.Warnings, report.Errors)
			}
		})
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

func TestAppImagesLegacyRelativeChartPath(t *testing.T) {
	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "myapp")
	writeTestFile(
		t,
		filepath.Join(appDir, "config.sh"),
		"CHART_NAME=\"../../charts/vendor-chart\"\nCHART_VERSION=1.2.3\n",
	)

	chartYAML := `apiVersion: v2
name: vendor-chart
version: 1.2.3
annotations:
  artifacthub.io/images: |
    - name: relative
      image: example/relative:1.2.3
`
	writeTestFile(t, filepath.Join(repoDir, "charts", "vendor-chart", "Chart.yaml"), chartYAML)

	rendered := `apiVersion: v1
kind: Pod
metadata:
  name: relative
spec:
  containers:
    - image: example/relative:1.2.3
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
	if output := stdout.String(); !strings.Contains(output, "rendered manifest #1 (Pod/relative)") {
		t.Errorf("output missing rendered image source:\n%s", output)
	}

	call, ok := runner.CallMatching("helm", "template")
	if !ok {
		t.Fatalf("expected helm template call, got %+v", runner.Calls)
	}
	wantChartPath := filepath.Clean(filepath.Join(appDir, "../../charts/vendor-chart"))
	if !contains(call.Args, wantChartPath) {
		t.Errorf("expected relative chart path %q in helm args: %v", wantChartPath, call.Args)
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

	var stdout, stderr bytes.Buffer
	cmd := &AppImagesCmd{Path: appDir, Kubeconform: false}
	if err := cmd.Run(&Globals{
		KubeVersion: "1.34",
		Stdout:      &stdout,
		Stderr:      &stderr,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if output := stdout.String(); output != "IMAGE  SOURCE\n" {
		t.Errorf("unexpected output for app without images: %q", output)
	}
	if stderr.Len() != 0 {
		t.Errorf("missing annotation should not warn, got: %q", stderr.String())
	}
}

func TestAppImagesMalformedImagesAnnotation(t *testing.T) {
	chartYAML := `apiVersion: v2
name: mychart
version: 0.1.0
annotations:
  artifacthub.io/images: |
    - name: privatebin
      image: [unterminated
`
	repoDir, appDir := newLocalTestApp(t, chartYAML)
	testutil.NewStubRunner(t).On("git", func(...string) ([]byte, error) {
		return []byte(repoDir), nil
	}, "rev-parse", "--show-toplevel")

	var stdout, stderr bytes.Buffer
	cmd := &AppImagesCmd{Path: appDir, Kubeconform: false}
	err := cmd.Run(&Globals{
		KubeVersion: "1.34",
		Stdout:      &stdout,
		Stderr:      &stderr,
	})
	if err == nil || !strings.Contains(err.Error(), "failed to parse Chart.yaml annotation") {
		t.Fatalf("unexpected error: %v", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("expected no stdout on annotation error, got: %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("expected no warning on annotation error, got: %q", stderr.String())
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

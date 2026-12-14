package helm

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

type archiveEntry struct {
	name    string
	content string
}

func writeChartArchive(t *testing.T, dir, filename string, entries []archiveEntry) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("failed to create archive dir: %v", err)
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		content := []byte(entry.content)
		if err := tw.WriteHeader(&tar.Header{
			Name: entry.name,
			Mode: 0o600,
			Size: int64(len(content)),
		}); err != nil {
			t.Fatalf("failed to write tar header: %v", err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatalf("failed to write tar content: %v", err)
		}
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

func TestChartSourceReadChartYAMLLocal(t *testing.T) {
	chartDir := t.TempDir()
	content := "# original\napiVersion: v2\nname: mychart\n"
	writeFile(t, filepath.Join(chartDir, "Chart.yaml"), content)

	data, err := ChartSource{Local: true, Path: chartDir}.ReadChartYAML(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(data) != content {
		t.Errorf("expected verbatim Chart.yaml, got %q", string(data))
	}
}

func TestChartSourceReadChartYAMLLocalMissing(t *testing.T) {
	chartDir := t.TempDir()

	_, err := ChartSource{Local: true, Path: chartDir}.ReadChartYAML(context.Background())
	if err == nil || !strings.Contains(err.Error(), "failed to read Chart.yaml for local chart") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestChartSourceReadChartYAMLRemote(t *testing.T) {
	content := "# original\napiVersion: v2\nname: mychart\nversion: 1.2.3\n"
	runner := testutil.NewStubRunner(t).On("helm", func(args ...string) ([]byte, error) {
		writeChartArchive(t, argAfter(args, "--destination"), "mychart-1.2.3.tgz", []archiveEntry{
			{name: "mychart/Chart.yaml", content: content},
			{name: "mychart/charts/subchart/Chart.yaml", content: "name: subchart\n"},
		})
		return nil, nil
	}, "pull")

	src := ChartSource{
		Name:    "mychart",
		RepoURL: "https://example.com/charts",
		Version: "1.2.3",
	}
	data, err := src.ReadChartYAML(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(data) != content {
		t.Errorf("expected root Chart.yaml verbatim, got %q", string(data))
	}

	call, ok := runner.CallMatching("helm", "pull", "mychart")
	if !ok {
		t.Fatalf("expected helm pull call, got %+v", runner.Calls)
	}
	for _, want := range []string{
		"--repo", "https://example.com/charts", "--version", "1.2.3",
	} {
		if !hasArg(call.Args, want) {
			t.Errorf("expected %q in helm pull args: %v", want, call.Args)
		}
	}
}

func TestChartSourceReadChartYAMLRemoteHeadOmitsVersion(t *testing.T) {
	runner := testutil.NewStubRunner(t).On("helm", func(args ...string) ([]byte, error) {
		writeChartArchive(t, argAfter(args, "--destination"), "mychart-0.1.0.tgz", []archiveEntry{
			{name: "mychart/Chart.yaml", content: "name: mychart\n"},
		})
		return nil, nil
	}, "pull")

	src := ChartSource{Name: "mychart", Version: "HEAD"}
	if _, err := src.ReadChartYAML(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	call, ok := runner.CallMatching("helm", "pull", "mychart")
	if !ok {
		t.Fatalf("expected helm pull call, got %+v", runner.Calls)
	}
	if hasArg(call.Args, "--version") {
		t.Errorf("did not expect --version for HEAD, got %v", call.Args)
	}
}

func TestChartSourceReadChartYAMLArchiveWithoutChartYAML(t *testing.T) {
	testutil.NewStubRunner(t).On("helm", func(args ...string) ([]byte, error) {
		writeChartArchive(t, argAfter(args, "--destination"), "mychart-1.2.3.tgz", []archiveEntry{
			{name: "mychart/README.md", content: "# chart\n"},
			{name: "mychart/charts/subchart/Chart.yaml", content: "name: subchart\n"},
		})
		return nil, nil
	}, "pull")

	_, err := (ChartSource{Name: "mychart"}).ReadChartYAML(context.Background())
	if err == nil ||
		!strings.Contains(err.Error(), "chart archive does not contain a top-level Chart.yaml") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestChartSourceReadChartYAMLPullFailure(t *testing.T) {
	testutil.NewStubRunner(t).On("helm", func(...string) ([]byte, error) {
		return nil, errors.New("pull failed")
	}, "pull")

	_, err := (ChartSource{Name: "mychart"}).ReadChartYAML(context.Background())
	if err == nil || !strings.Contains(err.Error(), "failed to pull chart") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestChartSourceReadChartYAMLMissingArchive(t *testing.T) {
	testutil.NewStubRunner(t).On("helm", func(...string) ([]byte, error) {
		return nil, nil
	}, "pull")

	_, err := (ChartSource{Name: "mychart"}).ReadChartYAML(context.Background())
	if err == nil || !strings.Contains(err.Error(), "did not produce a single chart archive") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func hasArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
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

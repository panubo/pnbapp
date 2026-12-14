package helm

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/sys"
)

// ReadChartYAML returns the chart's original Chart.yaml content. Local charts
// are read directly from disk. Remote charts are downloaded with "helm pull"
// and the top-level Chart.yaml is extracted verbatim from the chart archive.
func (s ChartSource) ReadChartYAML(ctx context.Context) ([]byte, error) {
	if s.Local {
		yamlPath := filepath.Join(s.Path, "Chart.yaml")
		// #nosec G304 -- yamlPath is derived from the configured chart source
		data, err := os.ReadFile(yamlPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read Chart.yaml for local chart %s: %w", s.Path, err)
		}
		return data, nil
	}

	tmpDir, err := os.MkdirTemp("", "pnbapp-chart-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temporary directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	args := []string{"pull", s.Name, "--devel", "--destination", tmpDir}
	if s.RepoURL != "" {
		args = append(args, "--repo", s.RepoURL)
	}
	// HEAD means "latest available version"; passing it to helm pull as a
	// version is not useful, so only pass concrete versions.
	if s.Version != "" && s.Version != "HEAD" {
		args = append(args, "--version", s.Version)
	}

	if _, err := sys.Runner.Run(ctx, "helm", args...); err != nil {
		return nil, fmt.Errorf("failed to pull chart %s version %s: %w", s.Name, s.Version, err)
	}

	archives, err := filepath.Glob(filepath.Join(tmpDir, "*.tgz"))
	if err != nil {
		return nil, fmt.Errorf("failed to find downloaded chart archive: %w", err)
	}
	if len(archives) != 1 {
		return nil, fmt.Errorf(
			"helm pull did not produce a single chart archive (found %d)",
			len(archives),
		)
	}

	return chartYAMLFromArchive(archives[0])
}

func chartYAMLFromArchive(archivePath string) ([]byte, error) {
	// #nosec G304 -- archivePath is a file created by helm pull in a temp dir
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open chart archive: %w", err)
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("failed to read chart archive: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read chart archive: %w", err)
		}

		// The chart archive layout is <chart-name>/Chart.yaml; ignore
		// Chart.yaml files nested inside subcharts.
		name := path.Clean(header.Name)
		parts := strings.Split(name, "/")
		if len(parts) != 2 || parts[1] != "Chart.yaml" {
			continue
		}

		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("failed to read Chart.yaml from chart archive: %w", err)
		}
		return data, nil
	}

	return nil, fmt.Errorf("chart archive does not contain a top-level Chart.yaml")
}

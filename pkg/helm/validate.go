package helm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/app"
	"github.com/panubo/pnbapp/pkg/sys"
)

// ChartSource describes where a pnbapp's configured Helm chart comes from.
type ChartSource struct {
	// Name is the chart name for HTTP(S) repositories, the full oci://
	// reference for OCI registries, or the chart name for local charts.
	Name string
	// RepoURL is the HTTP(S) chart repository URL. It is empty for OCI and
	// local charts.
	RepoURL string
	// Version is the configured targetRevision, defaulting to HEAD to match
	// the template/install behaviour.
	Version string
	// Local reports whether the chart lives in the repository's charts/ dir.
	Local bool
	// Path is the local chart directory when Local is true.
	Path string
}

// helmArgs returns the chart arguments to append to a helm command.
func (s ChartSource) helmArgs() []string {
	switch {
	case s.RepoURL != "":
		return []string{"--repo", s.RepoURL, s.Name}
	case s.Local:
		return []string{s.Path}
	default:
		return []string{s.Name}
	}
}

// chartSourceFromRepo resolves the chart source from a repository's charts/
// directory. Remote sources do not use chartsDir; local charts are resolved
// beneath it.
func chartSourceFromRepo(chartsDir string, cfg *app.Config) (ChartSource, error) {
	version := cfg.TargetRevision
	if version == "" {
		version = "HEAD"
	}

	switch {
	case strings.HasPrefix(cfg.RepoURL, "http://") || strings.HasPrefix(cfg.RepoURL, "https://"):
		return ChartSource{Name: cfg.Chart, RepoURL: cfg.RepoURL, Version: version}, nil
	case cfg.RepoURL != "":
		// OCI registry
		return ChartSource{Name: "oci://" + cfg.RepoURL + "/" + cfg.Chart, Version: version}, nil
	default:
		localChartPath := filepath.Join(chartsDir, cfg.Chart)
		if _, err := os.Stat(localChartPath); err != nil {
			return ChartSource{}, fmt.Errorf(
				"target chart doesn't exist at local path: %s",
				localChartPath,
			)
		}
		return ChartSource{
			Name:    cfg.Chart,
			Version: version,
			Local:   true,
			Path:    localChartPath,
		}, nil
	}
}

// ResolveChartSource resolves the chart configured by cfg, including the git
// repository root when the chart is local (repoURL is unset).
func ResolveChartSource(ctx context.Context, appDir string, cfg *app.Config) (ChartSource, error) {
	// Remote repositories do not need a git checkout to be resolved.
	if cfg.RepoURL != "" {
		return chartSourceFromRepo("", cfg)
	}

	toplevelOut, err := sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ChartSource{}, fmt.Errorf("failed to resolve git toplevel: %w", err)
	}
	repoDir := strings.TrimSpace(string(toplevelOut))
	return chartSourceFromRepo(filepath.Join(repoDir, "charts"), cfg)
}

// LocalChartPath validates that path is a Helm chart directory containing
// Chart.yaml and returns its absolute path.
func LocalChartPath(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("failed to access path %s: %w", path, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("path %s is not a directory", path)
	}
	if _, err := os.Stat(filepath.Join(path, "Chart.yaml")); err != nil {
		return "", fmt.Errorf(
			"path %s does not appear to be a Helm chart (no Chart.yaml found)",
			path,
		)
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("failed to get absolute path for %s: %w", path, err)
	}
	return absPath, nil
}

// VerifyChartExists checks that the chart described by src exists. Local
// charts must be directories containing Chart.yaml. Remote charts are checked
// with "helm show chart", which resolves the repository and version without
// linting or rendering the chart.
func VerifyChartExists(ctx context.Context, src ChartSource) error {
	if src.Local {
		info, err := os.Stat(src.Path)
		if err != nil {
			return fmt.Errorf("target chart doesn't exist at local path: %s: %w", src.Path, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("local chart path is not a directory: %s", src.Path)
		}
		if _, err := os.Stat(filepath.Join(src.Path, "Chart.yaml")); err != nil {
			return fmt.Errorf("local chart is missing Chart.yaml: %s", src.Path)
		}
		return nil
	}

	args := []string{"show", "chart", src.Name, "--devel"}
	if src.RepoURL != "" {
		args = append(args, "--repo", src.RepoURL)
	}
	if src.Version != "" {
		args = append(args, "--version", src.Version)
	}
	if _, err := sys.Runner.Run(ctx, "helm", args...); err != nil {
		return fmt.Errorf(
			"chart %s version %s does not exist: %w",
			src.Name,
			src.Version,
			err,
		)
	}
	return nil
}

// ValuesFiles returns the values files configured for a pnbapp, in helm
// precedence order: values-base.yaml, values.yaml, secrets.yaml, then any
// extraValues. Missing standard files are skipped; missing extraValues files
// are an error.
func ValuesFiles(appDir string, cfg *app.Config) ([]string, error) {
	var files []string
	for _, item := range []string{"values-base.yaml", "values.yaml", "secrets.yaml"} {
		path := filepath.Join(appDir, item)
		if _, err := os.Stat(path); err == nil {
			files = append(files, path)
		}
	}
	for _, item := range cfg.ExtraValues {
		path := filepath.Join(appDir, item)
		if _, err := os.Stat(path); err != nil {
			return nil, fmt.Errorf("extraValues file does not exist: %s", path)
		}
		files = append(files, path)
	}
	return files, nil
}

// ExtrasFiles returns the raw YAML manifests in the app's extras/ directory
// when extrasDir is enabled. The template post-renderer only consumes
// first-level *.yaml files, so that is what is returned.
func ExtrasFiles(appDir string, cfg *app.Config) []string {
	if cfg.ExtrasDir == nil || !*cfg.ExtrasDir {
		return nil
	}
	files, err := filepath.Glob(filepath.Join(appDir, "extras", "*.yaml"))
	if err != nil {
		return nil
	}
	return files
}

package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	pathpkg "path"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/chart"
	"github.com/panubo/pnbapp/pkg/helm"
	"github.com/panubo/pnbapp/pkg/sys"
	"gopkg.in/yaml.v3"
)

const appImagesSchemaVersion = 1

type appImagesReport struct {
	SchemaVersion int           `json:"schemaVersion" yaml:"schemaVersion"`
	App           appReport     `json:"app"           yaml:"app"`
	Chart         chartReport   `json:"chart"         yaml:"chart"`
	Images        []chart.Image `json:"images"        yaml:"images"`
	Warnings      []string      `json:"warnings"      yaml:"warnings"`
	Errors        []string      `json:"errors"        yaml:"errors"`
}

type appReport struct {
	Path         string `json:"path"         yaml:"path"`
	AbsolutePath string `json:"absolutePath" yaml:"absolutePath"`
	RepoRoot     string `json:"repoRoot"     yaml:"repoRoot"`
	ConfigFile   string `json:"configFile"   yaml:"configFile"`
	ConfigType   string `json:"configType"   yaml:"configType"`
}

type chartReport struct {
	Name        string `json:"name"        yaml:"name"`
	Version     string `json:"version"     yaml:"version"`
	SourceType  string `json:"sourceType"  yaml:"sourceType"`
	Repository  string `json:"repository"  yaml:"repository"`
	Reference   string `json:"reference"   yaml:"reference"`
	ReleaseName string `json:"releaseName" yaml:"releaseName"`
	Namespace   string `json:"namespace"   yaml:"namespace"`
}

func writeStructuredAppImages(
	ctx context.Context,
	w io.Writer,
	cfg appConfig,
	src helm.ChartSource,
	metadata *chart.Metadata,
	images []chart.Image,
	format string,
) error {
	report, err := buildAppImagesReport(ctx, cfg, src, metadata, images)
	if err != nil {
		return err
	}

	switch format {
	case "json":
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal JSON report: %w", err)
		}
		data = append(data, '\n')
		if _, err := w.Write(data); err != nil {
			return fmt.Errorf("failed to write JSON report: %w", err)
		}
		return nil
	case "yaml":
		data, err := yaml.Marshal(report)
		if err != nil {
			return fmt.Errorf("failed to marshal YAML report: %w", err)
		}
		if _, err := w.Write(data); err != nil {
			return fmt.Errorf("failed to write YAML report: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("unsupported output format %q", format)
	}
}

func buildAppImagesReport(
	ctx context.Context,
	cfg appConfig,
	src helm.ChartSource,
	metadata *chart.Metadata,
	images []chart.Image,
) (appImagesReport, error) {
	absAppPath, err := filepath.Abs(cfg.Dir)
	if err != nil {
		return appImagesReport{}, fmt.Errorf("failed to get absolute app path: %w", err)
	}
	absConfigPath, err := filepath.Abs(cfg.ConfigPath)
	if err != nil {
		return appImagesReport{}, fmt.Errorf("failed to get absolute config path: %w", err)
	}

	repoRootOut, err := sys.Runner.Run(ctx, "git", "-C", cfg.Dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return appImagesReport{}, fmt.Errorf("failed to resolve git toplevel: %w", err)
	}
	repoRoot := strings.TrimSpace(string(repoRootOut))

	appPath, err := filepath.Rel(repoRoot, absAppPath)
	if err != nil {
		return appImagesReport{}, fmt.Errorf(
			"failed to resolve app path relative to repo root: %w",
			err,
		)
	}
	configFile, err := filepath.Rel(repoRoot, absConfigPath)
	if err != nil {
		return appImagesReport{}, fmt.Errorf(
			"failed to resolve config path relative to repo root: %w",
			err,
		)
	}

	releaseName, namespace, err := resolveAppIdentity(ctx, cfg)
	if err != nil {
		return appImagesReport{}, err
	}

	if images == nil {
		images = make([]chart.Image, 0)
	}

	return appImagesReport{
		SchemaVersion: appImagesSchemaVersion,
		App: appReport{
			Path:         filepath.ToSlash(appPath),
			AbsolutePath: absAppPath,
			RepoRoot:     repoRoot,
			ConfigFile:   filepath.ToSlash(configFile),
			ConfigType:   cfg.ConfigType,
		},
		Chart: chartReport{
			Name:        metadata.Name,
			Version:     metadata.Version,
			SourceType:  chartSourceType(src),
			Repository:  chartRepository(cfg, src),
			Reference:   chartReference(cfg, src),
			ReleaseName: releaseName,
			Namespace:   namespace,
		},
		Images:   images,
		Warnings: make([]string, 0),
		Errors:   make([]string, 0),
	}, nil
}

func resolveAppIdentity(ctx context.Context, cfg appConfig) (string, string, error) {
	if cfg.Legacy != nil {
		absAppDir, err := filepath.Abs(cfg.Dir)
		if err != nil {
			return "", "", fmt.Errorf("failed to get absolute app path: %w", err)
		}
		defaultName := filepath.Base(absAppDir) + "-" + filepath.Base(filepath.Dir(absAppDir))

		releaseName := cfg.Legacy.DeploymentName
		if releaseName == "" {
			releaseName = defaultName
		}
		namespace := cfg.Legacy.Namespace
		if namespace == "" {
			namespace = defaultName
		}
		return releaseName, namespace, nil
	}

	absAppDir, err := filepath.Abs(cfg.Dir)
	if err != nil {
		return "", "", fmt.Errorf("failed to get absolute app path: %w", err)
	}

	prefixOut, err := sys.Runner.Run(ctx, "git", "-C", cfg.Dir, "rev-parse", "--show-prefix")
	if err != nil {
		return "", "", fmt.Errorf("failed to resolve git relative prefix: %w", err)
	}
	valuesDir := strings.TrimSpace(string(prefixOut))
	var pathSegments []string
	if valuesDir != "" {
		pathSegments = strings.Split(strings.TrimSuffix(valuesDir, "/"), "/")
	}

	defaultName, err := helm.GenerateDefaultName(absAppDir, pathSegments)
	if err != nil {
		return "", "", err
	}

	releaseName := cfg.Modern.ReleaseName
	if releaseName == "" {
		releaseName = defaultName
	}
	namespace := cfg.Modern.DestNamespace
	if namespace == "" {
		namespace = defaultName
	}
	return releaseName, namespace, nil
}

func chartSourceType(src helm.ChartSource) string {
	if src.Local {
		return "local"
	}
	if src.RepoURL != "" {
		lower := strings.ToLower(src.RepoURL)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			return "http"
		}
		return "oci"
	}

	lower := strings.ToLower(src.Name)
	switch {
	case strings.HasPrefix(lower, "oci://"):
		return "oci"
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"):
		return "http"
	case strings.Contains(src.Name, "/"):
		return "helm-repo"
	default:
		return "unknown"
	}
}

func chartRepository(cfg appConfig, src helm.ChartSource) string {
	if src.Local {
		return ""
	}
	if src.RepoURL != "" {
		if strings.HasPrefix(strings.ToLower(src.RepoURL), "http://") ||
			strings.HasPrefix(strings.ToLower(src.RepoURL), "https://") {
			return src.RepoURL
		}
		return "oci://" + strings.TrimSuffix(src.RepoURL, "/")
	}

	if strings.HasPrefix(strings.ToLower(src.Name), "oci://") {
		return pathpkg.Dir(src.Name)
	}
	if strings.HasPrefix(strings.ToLower(src.Name), "http://") ||
		strings.HasPrefix(strings.ToLower(src.Name), "https://") {
		return src.Name
	}
	if strings.Contains(src.Name, "/") {
		return strings.SplitN(src.Name, "/", 2)[0]
	}
	return ""
}

func chartReference(cfg appConfig, src helm.ChartSource) string {
	if src.Local {
		if cfg.Modern != nil {
			return cfg.Modern.Chart
		}
		if cfg.Legacy != nil && cfg.Legacy.ChartName != "" {
			return cfg.Legacy.ChartName
		}
		return filepath.Base(src.Path)
	}

	if strings.HasPrefix(strings.ToLower(src.Name), "oci://") ||
		strings.HasPrefix(strings.ToLower(src.Name), "http://") ||
		strings.HasPrefix(strings.ToLower(src.Name), "https://") {
		return pathpkg.Base(src.Name)
	}
	if src.RepoURL != "" {
		return src.Name
	}
	if strings.Contains(src.Name, "/") {
		return strings.SplitN(src.Name, "/", 2)[1]
	}
	return src.Name
}

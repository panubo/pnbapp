package helm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/config"
	"github.com/panubo/pnbapp/pkg/sys"
)

// DefaultK8sVersion is the default Kubernetes api version for rendering templates.
const DefaultK8sVersion = "1.34"

// DefaultAPIVersions are the capabilities API versions.
var DefaultAPIVersions = []string{
	"monitoring.coreos.com/v1",
}

// VerifyVersion checks that helm v3 is installed and available.
func VerifyVersion(ctx context.Context) error {
	out, err := sys.Runner.Run(ctx, "helm", "version")
	if err != nil {
		return fmt.Errorf("helm binary not found or failed to execute: %w", err)
	}
	if !strings.Contains(string(out), "Version:\"v3.") {
		return fmt.Errorf("unsupported helm version (only helm v3 is supported): %s", string(out))
	}
	return nil
}

// IsSopsFile returns true if the YAML file contains a top-level "sops" key.
func IsSopsFile(filePath string) bool {
	data, err := os.ReadFile(filepath.Clean(filePath))
	if err != nil {
		return false
	}
	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		if strings.TrimSpace(line) == "sops:" {
			return true
		}
	}
	return false
}

// GenerateDefaultName replicates the shell formula for naming namespaces/releases.
func GenerateDefaultName(valuesDir string, pathSegments []string) string {
	if len(pathSegments) < 2 {
		clean := strings.ReplaceAll(valuesDir, "/", "-")
		clean = strings.TrimSuffix(clean, "-")
		if clean == "" {
			return "default"
		}
		return clean
	}

	seg0 := pathSegments[0]
	seg1 := pathSegments[1]
	var seg2 string
	if len(pathSegments) > 2 {
		seg2 = pathSegments[2]
	}

	prefix := seg0 + "/" + seg1 + "/" + seg2 + "/"

	var rest string
	if strings.HasPrefix(valuesDir, prefix) {
		rest = strings.TrimPrefix(valuesDir, prefix)
	} else {
		rest = valuesDir
	}
	combined := rest + seg2

	combined = strings.ReplaceAll(combined, "/", "-")
	combined = strings.TrimSuffix(combined, "-")
	if combined == "" {
		return "default"
	}
	return combined
}

// BuildTemplateArgs constructs the slice of command-line arguments to pass to `helm template`.
func BuildTemplateArgs(
	ctx context.Context,
	appDir string,
	cfg *config.Config,
	kubeVersion string,
	sops bool,
) ([]string, error) {
	// Resolve git information
	toplevelOut, err := sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("failed to resolve git toplevel: %w", err)
	}
	repoDir := strings.TrimSpace(string(toplevelOut))

	prefixOut, err := sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, fmt.Errorf("failed to resolve git relative prefix: %w", err)
	}
	valuesDir := strings.TrimSpace(string(prefixOut))

	// Path segments
	var pathSegments []string
	if valuesDir != "" {
		trimmed := strings.TrimSuffix(valuesDir, "/")
		pathSegments = strings.Split(trimmed, "/")
	}
	chartsDir := filepath.Join(repoDir, "charts")

	var args []string

	// Resolve namespace
	namespace := cfg.DestNamespace
	if namespace == "" {
		namespace = GenerateDefaultName(valuesDir, pathSegments)
	}
	args = append(args, "--namespace", namespace)

	// Subcommand
	args = append(args, "template")

	// Skip CRDs checking
	skipCrds := false
	if cfg.AdditionalHelmOptions != nil && cfg.AdditionalHelmOptions.SkipCrds != nil {
		skipCrds = *cfg.AdditionalHelmOptions.SkipCrds
	}
	if !skipCrds {
		args = append(args, "--include-crds")
	}

	// Common helm parameters
	if kubeVersion == "" {
		kubeVersion = DefaultK8sVersion
	}
	args = append(args, "--skip-tests", "--devel", "--kube-version", kubeVersion)

	// Values files
	stdValues := []string{
		"values-base.yaml",
		"values.yaml",
		"secrets.yaml",
	}

	for _, item := range stdValues {
		path := filepath.Join(appDir, item)
		if _, err := os.Stat(path); err == nil {
			if IsSopsFile(path) && sops {
				args = append(args, "-f", "secrets://"+path)
			} else {
				args = append(args, "-f", path)
			}
		}
	}

	// Target revision / version
	targetRevision := cfg.TargetRevision
	if targetRevision == "" {
		targetRevision = "HEAD"
	}
	args = append(args, "--version", targetRevision)

	// API versions
	for _, api := range DefaultAPIVersions {
		args = append(args, "--api-versions", api)
	}

	// Release name
	releaseName := cfg.ReleaseName
	if releaseName == "" {
		releaseName = GenerateDefaultName(valuesDir, pathSegments)
	}
	args = append(args, releaseName)

	// Chart / Repo URL parsing
	switch {
	case strings.HasPrefix(cfg.RepoURL, "http://") || strings.HasPrefix(cfg.RepoURL, "https://"):
		args = append(args, "--repo", cfg.RepoURL, cfg.Chart)
	case cfg.RepoURL != "":
		// OCI registry
		args = append(args, "oci://"+cfg.RepoURL+"/"+cfg.Chart)
	default:
		// Local chart
		localChartPath := filepath.Join(chartsDir, cfg.Chart)
		if _, err := os.Stat(localChartPath); err != nil {
			return nil, fmt.Errorf("target chart doesn't exist at local path: %s", localChartPath)
		}
		args = append(args, localChartPath)
	}

	return args, nil
}

// BuildLegacyTemplateArgs constructs the slice of command-line arguments to pass to `helm template` for legacy config.sh.
func BuildLegacyTemplateArgs(
	ctx context.Context,
	appDir string,
	cfg *config.LegacyConfig,
	kubeVersion string,
	sops bool,
) ([]string, error) {
	// Resolve git information for repo root
	toplevelOut, err := sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("failed to resolve git toplevel: %w", err)
	}
	repoDir := strings.TrimSpace(string(toplevelOut))

	appName := filepath.Base(appDir)
	appEnv := filepath.Base(filepath.Dir(appDir))

	var args []string

	// Resolve namespace
	namespace := cfg.Namespace
	if namespace == "" {
		namespace = appName + "-" + appEnv
	}
	args = append(args, "--namespace", namespace)

	// Subcommand
	args = append(args, "template")

	// Standard legacy options include crds by default
	args = append(args, "--include-crds")

	// Common helm parameters
	if kubeVersion == "" {
		kubeVersion = DefaultK8sVersion
	}
	args = append(args, "--release-name", "--skip-tests", "--devel", "--kube-version", kubeVersion)

	// Values files values*.yaml
	valuesPattern := filepath.Join(appDir, "values*.yaml")
	valuesFiles, _ := filepath.Glob(valuesPattern)
	for _, path := range valuesFiles {
		if IsSopsFile(path) && sops {
			args = append(args, "-f", "secrets://"+path)
		} else {
			args = append(args, "-f", path)
		}
	}

	// Secrets files secrets*.yaml
	secretsPattern := filepath.Join(appDir, "secrets*.yaml")
	secretsFiles, _ := filepath.Glob(secretsPattern)
	for _, path := range secretsFiles {
		if sops {
			args = append(args, "-f", "secrets://"+path)
		} else {
			args = append(args, "-f", path)
		}
	}

	// Target revision / version
	if cfg.ChartVersion != "" {
		args = append(args, "--version", cfg.ChartVersion)
	}

	// API versions
	for _, api := range DefaultAPIVersions {
		args = append(args, "--api-versions", api)
	}

	// Deployment / Release name
	deploymentName := cfg.DeploymentName
	if deploymentName == "" {
		deploymentName = appName + "-" + appEnv
	}
	args = append(args, deploymentName)

	// Chart name
	if cfg.ChartName != "" {
		args = append(args, cfg.ChartName)
	} else {
		chartsDir := filepath.Join(repoDir, "charts")
		argChartName := filepath.Join(chartsDir, appName)
		args = append(args, argChartName)
	}

	return args, nil
}

package helm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/app"
	"github.com/panubo/pnbapp/pkg/sops"
	"github.com/panubo/pnbapp/pkg/sys"
)

// DefaultK8sVersion is the default Kubernetes api version for rendering templates.
const DefaultK8sVersion = "1.34"

// DefaultAPIVersions are the capabilities API versions.
var DefaultAPIVersions = []string{
	"monitoring.coreos.com/v1",
}

// BuildChartTemplateArgs constructs the helm template arguments for a raw
// chart directory. The release name defaults to the chart directory base name
// and can be overridden by the caller's extra arguments.
func BuildChartTemplateArgs(
	chartPath, kubeVersion string,
	debug bool,
	extraArgs []string,
) ([]string, error) {
	absPath, err := filepath.Abs(chartPath)
	if err != nil {
		return nil, fmt.Errorf("failed to get absolute path for %s: %w", chartPath, err)
	}

	args := []string{
		"template",
		"--skip-tests",
		"--devel",
	}
	if kubeVersion != "" {
		args = append(args, "--kube-version", kubeVersion)
	}
	for _, api := range DefaultAPIVersions {
		args = append(args, "--api-versions", api)
	}
	args = append(args, filepath.Base(absPath), absPath)

	if debug {
		args = append(args, "--debug")
	}

	// Caller-supplied arguments are appended last so they can override the
	// defaults above.
	return append(args, extraArgs...), nil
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

// VerifySecretsPlugin checks that the helm secrets plugin is installed.
func VerifySecretsPlugin(ctx context.Context) error {
	out, err := sys.Runner.Run(ctx, "helm", "plugin", "list")
	if err != nil {
		return fmt.Errorf("failed to list helm plugins: %w", err)
	}

	lines := strings.Split(string(out), "\n")
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == "secrets" {
			return nil
		}
	}
	return fmt.Errorf(
		"helm 'secrets' plugin is not installed (required for secure values decryption)",
	)
}

// VerifySopsDependencies checks that both the sops binary and the helm secrets
// plugin are installed. They are checked together because helm-secrets invokes
// sops to decrypt encrypted values.
func VerifySopsDependencies(ctx context.Context) error {
	var errs []error
	if _, err := sys.Runner.Run(ctx, "sops", "--version"); err != nil {
		errs = append(errs, fmt.Errorf("sops binary not found or failed to execute: %w", err))
	}
	if err := VerifySecretsPlugin(ctx); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// VerifyDiffPlugin checks that the helm diff plugin (version 3.7.0 or newer) is installed.
func VerifyDiffPlugin(ctx context.Context) error {
	out, err := sys.Runner.Run(ctx, "helm", "plugin", "list")
	if err != nil {
		return fmt.Errorf("failed to list helm plugins: %w", err)
	}

	lines := strings.Split(string(out), "\n")
	var foundDiff bool
	var version string
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) > 1 && fields[0] == "diff" {
			foundDiff = true
			version = fields[1]
			break
		}
	}

	if !foundDiff {
		return fmt.Errorf(
			"helm 'diff' plugin is not installed (required for running diff commands)",
		)
	}

	minVersion := "3.7.0"
	if !compareSemver(version, minVersion) {
		return fmt.Errorf(
			"helm 'diff' plugin version %s is not supported: version %s or newer is required",
			version,
			minVersion,
		)
	}

	return nil
}

// compareSemver returns true if v1 >= v2 (using semver logic).
func compareSemver(v1, v2 string) bool {
	v1 = strings.TrimPrefix(v1, "v")
	v2 = strings.TrimPrefix(v2, "v")

	parts1 := strings.Split(v1, ".")
	parts2 := strings.Split(v2, ".")

	for i := 0; i < 3; i++ {
		var p1, p2 int
		if i < len(parts1) {
			_, _ = fmt.Sscanf(parts1[i], "%d", &p1)
		}
		if i < len(parts2) {
			_, _ = fmt.Sscanf(parts2[i], "%d", &p2)
		}
		if p1 > p2 {
			return true
		}
		if p1 < p2 {
			return false
		}
	}
	return true
}

// GenerateDefaultName replicates the naming logic for namespaces and releases.
func GenerateDefaultName(appDir string, pathSegments []string) (string, error) {
	// Helper to clean segments
	cleanSegments := []string{}
	for _, seg := range pathSegments {
		if s := strings.TrimSpace(seg); s != "" {
			cleanSegments = append(cleanSegments, s)
		}
	}

	// Tier 1: Apps-prefixed layouts (starts with "apps")
	// Expected layout: apps/<cluster>/<appProject>/[optional subdir]/<service>/
	if len(cleanSegments) >= 3 && cleanSegments[0] == "apps" {
		// segment index 2 is <appProject>
		appProject := cleanSegments[2]
		service := cleanSegments[len(cleanSegments)-1]

		var optionalSubdir string
		if len(cleanSegments) > 4 {
			optionalSubdir = strings.Join(cleanSegments[3:len(cleanSegments)-1], "-")
		}

		if optionalSubdir != "" {
			return optionalSubdir + "-" + service + "-" + appProject, nil
		}
		// If there is no subdirectory but has at least service and project
		if len(cleanSegments) >= 4 {
			return service + "-" + appProject, nil
		}
		// If only 3 segments (e.g. apps/prod/myproject/), fallback to appProject
		return appProject, nil
	}

	// Tier 2: General layered layouts (not starting with "apps" but at least 2 directories deep)
	// e.g. values/timdev/cert-manager/
	if len(cleanSegments) >= 2 {
		service := cleanSegments[len(cleanSegments)-1]
		parentDir := cleanSegments[len(cleanSegments)-2]
		return service + "-" + parentDir, nil
	}

	// Tier 3: Flat layout fallback (uses the base name of the directory itself)
	base := filepath.Base(appDir)
	if base == "." || base == "/" || base == "" {
		return "", fmt.Errorf(
			"failed to generate default name: directory path %s is the filesystem root",
			appDir,
		)
	}
	return base, nil
}

// sopsValuesArg returns the argument to pass after "-f" for a values file that
// is known to exist. If the file is SOPS-encrypted and SOPS decryption is
// enabled, it is passed via the helm secrets plugin (secrets:// scheme). If
// decryption is disabled, the file is fake-cleaned into a temp file (tracked in
// tempFiles for cleanup); on any failure it falls back to the original path.
func sopsValuesArg(path string, sopsEnabled bool, tempFiles *[]string) string {
	if !sops.IsSopsFile(path) {
		return path
	}
	if sopsEnabled {
		return "secrets://" + path
	}

	cleanedData, err := sops.CleanFakeFile(path)
	if err != nil {
		// Fallback if cleaning fails
		return path
	}
	tmpF, err := os.CreateTemp("", "pnbapp-sops-clean-*.yaml")
	if err != nil {
		return path
	}
	_ = tmpF.Close()
	if os.WriteFile(tmpF.Name(), cleanedData, 0600) != nil {
		_ = os.Remove(tmpF.Name())
		return path
	}
	*tempFiles = append(*tempFiles, tmpF.Name())
	return tmpF.Name()
}

// appendValuesFile appends the "-f" argument for an existing values file and
// returns true if the file is SOPS-encrypted but decryption is disabled.
func appendValuesFile(args *[]string, path string, sopsEnabled bool, tempFiles *[]string) bool {
	sopsRequired := sops.IsSopsFile(path) && !sopsEnabled
	*args = append(*args, "-f", sopsValuesArg(path, sopsEnabled, tempFiles))
	return sopsRequired
}

// BuildTemplateArgs constructs the slice of command-line arguments to pass to `helm template`.
func BuildTemplateArgs(
	ctx context.Context,
	appDir string,
	cfg *app.Config,
	kubeVersion string,
	sopsEnabled bool,
) ([]string, []string, bool, error) {
	// Resolve git information
	toplevelOut, err := sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to resolve git toplevel: %w", err)
	}
	repoDir := strings.TrimSpace(string(toplevelOut))

	prefixOut, err := sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to resolve git relative prefix: %w", err)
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
	var tempFiles []string
	var sopsRequired bool

	// Resolve namespace
	namespace := cfg.DestNamespace
	if namespace == "" {
		var err error
		namespace, err = GenerateDefaultName(appDir, pathSegments)
		if err != nil {
			return nil, nil, false, err
		}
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
			sopsRequired = appendValuesFile(&args, path, sopsEnabled, &tempFiles) || sopsRequired
		}
	}

	// Extra values files
	for _, item := range cfg.ExtraValues {
		path := filepath.Join(appDir, item)
		if _, err := os.Stat(path); err == nil {
			sopsRequired = appendValuesFile(&args, path, sopsEnabled, &tempFiles) || sopsRequired
		} else {
			return nil, nil, false, fmt.Errorf("extraValues file does not exist: %s", path)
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
		var err error
		releaseName, err = GenerateDefaultName(appDir, pathSegments)
		if err != nil {
			return nil, nil, false, err
		}
	}
	args = append(args, releaseName)

	src, err := chartSourceFromRepo(chartsDir, cfg)
	if err != nil {
		return nil, nil, false, err
	}
	args = append(args, src.helmArgs()...)

	return args, tempFiles, sopsRequired, nil
}

// legacyChartPath returns the chart reference used by a legacy config.sh.
// An explicit local CHART_NAME wins (with relative paths resolved against the
// app directory); otherwise the chart defaults to
// <repo>/charts/<app-directory-name>, matching the historical behaviour.
func legacyChartPath(repoDir, appDir string, cfg *app.LegacyConfig) (string, error) {
	if cfg.ChartName != "" {
		return resolveLegacyChartPath(appDir, cfg.ChartName)
	}

	absAppDir, err := filepath.Abs(appDir)
	if err != nil {
		return "", fmt.Errorf("failed to get absolute path of %s: %w", appDir, err)
	}
	return filepath.Join(repoDir, "charts", filepath.Base(absAppDir)), nil
}

// resolveLegacyChartPath resolves a legacy CHART_NAME reference. Local relative
// paths are resolved against the app directory so behaviour does not depend on
// the process working directory. Remote references are returned unchanged.
func resolveLegacyChartPath(appDir, ref string) (string, error) {
	if !isLocalLegacyChartReference(appDir, ref) {
		return ref, nil
	}
	if filepath.IsAbs(ref) {
		return filepath.Clean(ref), nil
	}

	absAppDir, err := filepath.Abs(appDir)
	if err != nil {
		return "", fmt.Errorf("failed to get absolute path of %s: %w", appDir, err)
	}
	return filepath.Clean(filepath.Join(absAppDir, ref)), nil
}

// isLocalLegacyChartReference reports whether a legacy CHART_NAME value refers
// to a local chart path rather than a remote Helm reference. Legacy config.sh
// passes CHART_NAME straight to Helm, so repo/chart references (using a local
// Helm repository alias), OCI references, and chart URLs are all supported.
func isLocalLegacyChartReference(appDir, ref string) bool {
	lower := strings.ToLower(ref)
	if strings.HasPrefix(lower, "oci://") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") {
		return false
	}

	if filepath.IsAbs(ref) || strings.HasPrefix(ref, ".") || !strings.Contains(ref, "/") {
		return true
	}

	info, err := os.Stat(filepath.Join(appDir, ref))
	return err == nil && info.IsDir()
}

// ResolveLegacyChartSource resolves the chart configured by a legacy config.sh.
// An empty CHART_NAME defaults to the local <repo>/charts/<app-directory-name>.
// Local relative paths are resolved against the app directory; repo/chart
// references, OCI references, and chart URLs remain remote charts.
func ResolveLegacyChartSource(
	ctx context.Context,
	appDir string,
	cfg *app.LegacyConfig,
) (ChartSource, error) {
	if cfg.ChartName != "" && !isLocalLegacyChartReference(appDir, cfg.ChartName) {
		return ChartSource{
			Name:    cfg.ChartName,
			Version: cfg.ChartVersion,
		}, nil
	}

	toplevelOut, err := sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ChartSource{}, fmt.Errorf("failed to resolve git toplevel: %w", err)
	}
	repoDir := strings.TrimSpace(string(toplevelOut))

	chartPath, err := legacyChartPath(repoDir, appDir, cfg)
	if err != nil {
		return ChartSource{}, err
	}

	return ChartSource{
		Name:    chartPath,
		Version: cfg.ChartVersion,
		Local:   true,
		Path:    chartPath,
	}, nil
}

// BuildLegacyTemplateArgs constructs the slice of command-line arguments to pass to `helm template` for legacy config.sh.
func BuildLegacyTemplateArgs(
	ctx context.Context,
	appDir string,
	cfg *app.LegacyConfig,
	kubeVersion string,
	sopsEnabled bool,
) ([]string, []string, bool, error) {
	// Resolve git information for repo root
	toplevelOut, err := sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to resolve git toplevel: %w", err)
	}
	repoDir := strings.TrimSpace(string(toplevelOut))

	absAppDir, err := filepath.Abs(appDir)
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to get absolute path of %s: %w", appDir, err)
	}
	appName := filepath.Base(absAppDir)
	appEnv := filepath.Base(filepath.Dir(absAppDir))

	var args []string
	var tempFiles []string
	var sopsRequired bool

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
		sopsRequired = appendValuesFile(&args, path, sopsEnabled, &tempFiles) || sopsRequired
	}

	// Secrets files secrets*.yaml
	secretsPattern := filepath.Join(appDir, "secrets*.yaml")
	secretsFiles, _ := filepath.Glob(secretsPattern)
	for _, path := range secretsFiles {
		sopsRequired = appendForcedSecretsFile(&args, path, sopsEnabled, &tempFiles) || sopsRequired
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

	// Chart path
	chartPath, err := legacyChartPath(repoDir, appDir, cfg)
	if err != nil {
		return nil, nil, false, err
	}
	args = append(args, chartPath)

	return args, tempFiles, sopsRequired, nil
}

// appendForcedSecretsFile appends the "-f" argument for a legacy secrets*.yaml
// file, which is always treated as SOPS-encrypted regardless of its content. It
// returns true if SOPS decryption is disabled.
func appendForcedSecretsFile(
	args *[]string,
	path string,
	sopsEnabled bool,
	tempFiles *[]string,
) bool {
	if sopsEnabled {
		*args = append(*args, "-f", "secrets://"+path)
		return false
	}

	// --no-sops is passed! Perform fake sops cleaning!
	cleanedData, err := sops.CleanFakeFile(path)
	if err != nil {
		*args = append(*args, "-f", path)
		return true
	}
	tmpF, err := os.CreateTemp("", "pnbapp-sops-clean-*.yaml")
	if err == nil {
		_ = tmpF.Close()
		if os.WriteFile(tmpF.Name(), cleanedData, 0600) == nil {
			*tempFiles = append(*tempFiles, tmpF.Name())
			*args = append(*args, "-f", tmpF.Name())
			return true
		}
		_ = os.Remove(tmpF.Name())
	}
	*args = append(*args, "-f", path)
	return true
}

// BuildInstallArgs constructs the slice of command-line arguments to pass to `helm upgrade --install`.
func BuildInstallArgs(
	ctx context.Context,
	appDir string,
	cfg *app.Config,
	sopsEnabled bool,
	diffMode bool,
	createNamespace bool,
) ([]string, []string, bool, error) {
	// Resolve git information
	toplevelOut, err := sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to resolve git toplevel: %w", err)
	}
	repoDir := strings.TrimSpace(string(toplevelOut))

	prefixOut, err := sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to resolve git relative prefix: %w", err)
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
	var tempFiles []string
	var sopsRequired bool

	// Resolve namespace
	namespace := cfg.DestNamespace
	if namespace == "" {
		var err error
		namespace, err = GenerateDefaultName(appDir, pathSegments)
		if err != nil {
			return nil, nil, false, err
		}
	}
	args = append(args, "--namespace", namespace)

	// Subcommands
	if diffMode {
		args = append(args, "diff", "upgrade", "--install")
	} else {
		args = append(args, "upgrade", "--install")
	}

	// Devel flag
	args = append(args, "--devel")

	// Create namespace flag (only if not in diffMode)
	if createNamespace && !diffMode {
		args = append(args, "--create-namespace")
	}

	// Values files
	stdValues := []string{
		"values-base.yaml",
		"values.yaml",
		"secrets.yaml",
	}

	for _, item := range stdValues {
		path := filepath.Join(appDir, item)
		if _, err := os.Stat(path); err == nil {
			sopsRequired = appendValuesFile(&args, path, sopsEnabled, &tempFiles) || sopsRequired
		}
	}

	// Extra values files
	for _, item := range cfg.ExtraValues {
		path := filepath.Join(appDir, item)
		if _, err := os.Stat(path); err == nil {
			sopsRequired = appendValuesFile(&args, path, sopsEnabled, &tempFiles) || sopsRequired
		} else {
			return nil, nil, false, fmt.Errorf("extraValues file does not exist: %s", path)
		}
	}

	// Target revision / version
	targetRevision := cfg.TargetRevision
	if targetRevision == "" {
		targetRevision = "HEAD"
	}
	args = append(args, "--version", targetRevision)

	// Release name
	releaseName := cfg.ReleaseName
	if releaseName == "" {
		var err error
		releaseName, err = GenerateDefaultName(appDir, pathSegments)
		if err != nil {
			return nil, nil, false, err
		}
	}
	args = append(args, releaseName)

	src, err := chartSourceFromRepo(chartsDir, cfg)
	if err != nil {
		return nil, nil, false, err
	}
	args = append(args, src.helmArgs()...)

	return args, tempFiles, sopsRequired, nil
}

// BuildLegacyInstallArgs constructs the slice of command-line arguments to pass to `helm upgrade --install` for legacy config.sh.
func BuildLegacyInstallArgs(
	ctx context.Context,
	appDir string,
	cfg *app.LegacyConfig,
	sopsEnabled bool,
	diffMode bool,
	createNamespace bool,
) ([]string, []string, bool, error) {
	toplevelOut, err := sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to resolve git toplevel: %w", err)
	}
	repoDir := strings.TrimSpace(string(toplevelOut))

	absAppDir, err := filepath.Abs(appDir)
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to get absolute path of %s: %w", appDir, err)
	}
	appName := filepath.Base(absAppDir)
	appEnv := filepath.Base(filepath.Dir(absAppDir))

	var args []string
	var tempFiles []string
	var sopsRequired bool

	// Resolve namespace
	namespace := cfg.Namespace
	if namespace == "" {
		namespace = appName + "-" + appEnv
	}
	args = append(args, "--namespace", namespace)

	// Subcommands
	if diffMode {
		args = append(args, "diff", "upgrade", "--install")
	} else {
		args = append(args, "upgrade", "--install")
	}

	// Legacy options include devel and reset-values
	args = append(args, "--devel", "--reset-values")

	// Create namespace flag (only if not in diffMode)
	if createNamespace && !diffMode {
		args = append(args, "--create-namespace")
	}

	// Values files values*.yaml
	valuesPattern := filepath.Join(appDir, "values*.yaml")
	valuesFiles, _ := filepath.Glob(valuesPattern)
	for _, path := range valuesFiles {
		if sops.IsSopsFile(path) {
			if sopsEnabled {
				args = append(args, "-f", "secrets://"+path)
			} else {
				sopsRequired = true
				// --no-sops is passed! Perform fake sops cleaning!
				cleanedData, err := sops.CleanFakeFile(path)
				if err == nil {
					if tmpF, err := os.CreateTemp("", "pnbapp-sops-clean-*.yaml"); err == nil {
						_ = tmpF.Close()
						if os.WriteFile(tmpF.Name(), cleanedData, 0600) == nil {
							tempFiles = append(tempFiles, tmpF.Name())
							args = append(args, "-f", tmpF.Name())
							continue
						}
					}
				}
				args = append(args, "-f", path)
			}
		} else {
			args = append(args, "-f", path)
		}
	}

	// Secrets files secrets*.yaml
	// Legacy semantics: every secrets*.yaml is assumed SOPS-encrypted, so it is
	// always passed via the secrets:// scheme (or flagged required) regardless
	// of its content.
	secretsPattern := filepath.Join(appDir, "secrets*.yaml")
	secretsFiles, _ := filepath.Glob(secretsPattern)
	for _, path := range secretsFiles {
		sopsRequired = appendForcedSecretsFile(&args, path, sopsEnabled, &tempFiles) || sopsRequired
	}

	// Target revision / version
	if cfg.ChartVersion != "" {
		args = append(args, "--version", cfg.ChartVersion)
	}

	// Deployment / Release name
	deploymentName := cfg.DeploymentName
	if deploymentName == "" {
		deploymentName = appName + "-" + appEnv
	}
	args = append(args, deploymentName)

	// Chart path
	chartPath, err := legacyChartPath(repoDir, appDir, cfg)
	if err != nil {
		return nil, nil, false, err
	}
	args = append(args, chartPath)

	return args, tempFiles, sopsRequired, nil
}

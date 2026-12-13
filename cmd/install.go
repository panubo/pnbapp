package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/app"
	"github.com/panubo/pnbapp/pkg/helm"
	"github.com/panubo/pnbapp/pkg/sys"
)

// InstallCmd implements the install subcommand.
type InstallCmd struct {
	Path            string `arg:"" optional:"" default:"."    help:"Path to the pnbapp directory containing config.yaml or config.sh."`
	ImageTag        string `                                  help:"Docker image tag to inject."                                       name:"image-tag"`
	CreateNamespace bool   `                   default:"true" help:"Create target namespace if it does not exist."                     name:"create-namespace" negatable:""`
	Diff            bool   `                                  help:"Use 'helm diff' plugin instead of executing upgrade/install."      name:"diff"`
	Reinstall       bool   `                                  help:"Lookup current image tag in-cluster and redeploy with same tag."   name:"reinstall"`
	AdditionalArgs  string `                                  help:"Additional arguments directly passed to helm upgrade."             name:"additional-args"`
	ServerCheck     *bool  `                   default:"true" help:"Verify target Kubernetes cluster name matches configured values."  name:"server-check"     negatable:""`
}

// Help provides the long-form manual displayed on "pnbapp install --help".
func (c *InstallCmd) Help() string {
	return `Description:
  (LEGACY) Performs a helm upgrade --install on a pnbapp directory
  (supporting both a modern config.yaml and a legacy config.sh). By default
  it creates the target namespace and verifies the target cluster name
  matches the configured values. It can preview the change with the helm diff
  plugin instead of applying it, and can redeploy using the image tag already
  installed in cluster.

Prerequisites:
  - helm v3 on PATH (validated at start; Helm v4 is not supported)
  - helm 'diff' plugin v3.7.0 or newer (validated at start)
  - git (the app directory must be inside a git repository)
  - helm 'secrets' plugin and sops on PATH when encrypted values are
    actually decrypted (--sops, default: enabled); both are validated
    together only when needed

Examples:
  # Install (or upgrade) the pnbapp in the current directory
  pnbapp install

  # Install a specific app with an injected image tag
  pnbapp install examples/argocd --image-tag 1.2.3

  # Preview the change with helm diff instead of applying it
  pnbapp install examples/argocd --diff`
}

// Run executes the install subcommand.
func (c *InstallCmd) Run(g *Globals) error {
	ctx := context.Background()

	// Perform Helm version and diff plugin validations before anything else
	if err := helm.VerifyVersion(ctx); err != nil {
		return err
	}
	if err := helm.VerifyDiffPlugin(ctx); err != nil {
		return err
	}

	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	// Verify target directory exists
	info, err := os.Stat(c.Path)
	if err != nil {
		return fmt.Errorf("failed to access path %s: %w", c.Path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("path %s is not a directory", c.Path)
	}

	// Resolve absolute path
	absPath, err := filepath.Abs(c.Path)
	if err != nil {
		return fmt.Errorf("failed to resolve absolute path for %s: %w", c.Path, err)
	}

	appName := filepath.Base(absPath)
	appEnv := filepath.Base(filepath.Dir(absPath))

	// Determine git information relative prefix
	_, err = sys.Runner.Run(ctx, "git", "-C", absPath, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("directory is not inside a git repository: %w", err)
	}

	prefixOut, err := sys.Runner.Run(ctx, "git", "-C", absPath, "rev-parse", "--show-prefix")
	if err != nil {
		return fmt.Errorf("failed to resolve git relative prefix: %w", err)
	}
	valuesDir := strings.TrimSpace(string(prefixOut))

	var pathSegments []string
	if valuesDir != "" {
		trimmed := strings.TrimSuffix(valuesDir, "/")
		pathSegments = strings.Split(trimmed, "/")
	}

	// Detect if config.yaml or config.sh exists
	yamlPath := filepath.Join(c.Path, "config.yaml")
	shPath := filepath.Join(c.Path, "config.sh")

	_, yamlErr := os.Stat(yamlPath)
	_, shErr := os.Stat(shPath)

	if yamlErr != nil && shErr != nil {
		return fmt.Errorf("no config.yaml or config.sh found in %s", c.Path)
	}

	var namespace string
	var releaseName string
	var imageTagPath string
	var extrasDirEnabled bool
	var args []string
	var tempFiles []string
	var sopsRequired bool

	imageTag := c.ImageTag

	defer func() {
		for _, f := range tempFiles {
			_ = os.Remove(f)
		}
	}()

	serverCheckEnabled := true
	if c.ServerCheck != nil {
		serverCheckEnabled = *c.ServerCheck
	}

	if yamlErr == nil {
		// --- Modern Config ---
		cfg, err := app.ReadFile(yamlPath)
		if err != nil {
			return fmt.Errorf("failed to read config: %w", err)
		}
		if err = cfg.Validate(); err != nil {
			return fmt.Errorf("config validation failed: %w", err)
		}

		// Perform cluster name check if set
		if serverCheckEnabled {
			var expectedCluster string
			if val, ok := cfg.Extensions["x-k8s-server"]; ok {
				expectedCluster, _ = val.(string)
			}
			if expectedCluster != "" {
				err = checkCurrentK8sClusterName(ctx, expectedCluster)
				if err != nil {
					return err
				}
			}
		}

		// Resolve namespace and release name
		namespace = cfg.DestNamespace
		if namespace == "" {
			namespace, err = helm.GenerateDefaultName(absPath, pathSegments)
			if err != nil {
				return err
			}
		}
		releaseName = cfg.ReleaseName
		if releaseName == "" {
			releaseName, err = helm.GenerateDefaultName(absPath, pathSegments)
			if err != nil {
				return err
			}
		}

		if val, ok := cfg.Extensions["x-image-tag-path"]; ok {
			imageTagPath, _ = val.(string)
		}

		if cfg.ExtrasDir != nil && *cfg.ExtrasDir {
			extrasDirEnabled = true
		}

		// Handle reinstall lookup
		if c.Reinstall {
			if imageTagPath == "" {
				return fmt.Errorf(
					"x-image-tag-path not configured in config.yaml but --reinstall specified",
				)
			}
			imageTag, err = getInClusterImageTag(ctx, namespace, releaseName, imageTagPath)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(stderr, ">> Reinstalling %s with tag: %s\n", releaseName, imageTag)
		}

		// Build arguments
		args, tempFiles, sopsRequired, err = helm.BuildInstallArgs(
			ctx,
			c.Path,
			cfg,
			g.Sops,
			c.Diff,
			c.CreateNamespace,
		)
		if err != nil {
			return fmt.Errorf("failed to build helm install arguments: %w", err)
		}

	} else {
		// --- Legacy Config ---
		legacyCfg, err := app.ParseLegacyConfigFile(shPath)
		if err != nil {
			return fmt.Errorf("failed to parse legacy config: %w", err)
		}

		// Perform K8S_CONTEXT check if set (verifying the cluster name associated with that context)
		if serverCheckEnabled && legacyCfg.K8sContext != "" {
			err = checkCurrentK8sClusterName(ctx, legacyCfg.K8sContext)
			if err != nil {
				return err
			}
		}

		// Resolve namespace and release name
		namespace = legacyCfg.Namespace
		if namespace == "" {
			namespace = appName + "-" + appEnv
		}
		releaseName = legacyCfg.DeploymentName
		if releaseName == "" {
			releaseName = appName + "-" + appEnv
		}

		imageTagPath = legacyCfg.ImageTagPath

		extrasPath := filepath.Join(c.Path, "extras")
		if info, err = os.Stat(extrasPath); err == nil && info.IsDir() {
			extrasDirEnabled = true
		}

		// Handle reinstall lookup
		if c.Reinstall {
			if imageTagPath == "" {
				return fmt.Errorf("IMAGE_TAG_PATH not found in config.sh but --reinstall specified")
			}
			imageTag, err = getInClusterImageTag(ctx, namespace, releaseName, imageTagPath)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(stderr, ">> Reinstalling %s with tag: %s\n", releaseName, imageTag)
		}

		// Build arguments
		args, tempFiles, sopsRequired, err = helm.BuildLegacyInstallArgs(
			ctx,
			c.Path,
			legacyCfg,
			g.Sops,
			c.Diff,
			c.CreateNamespace,
		)
		if err != nil {
			return fmt.Errorf("failed to build legacy helm install arguments: %w", err)
		}
	}

	// Propagate Image Tag
	if imageTagPath != "" {
		if imageTag == "" {
			return fmt.Errorf("%w while image tag path is configured", ErrImageTagRequired)
		}
		args = append(args, "--set", fmt.Sprintf("%s=%s", imageTagPath, imageTag))
	}

	// Append post-renderer arguments
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to get current executable path: %w", err)
	}

	args = append(
		args,
		"--post-renderer",
		executable,
		"--post-renderer-args",
		"_post_renderer",
		"--post-renderer-args",
		absPath,
	)
	if extrasDirEnabled {
		args = append(args, "--post-renderer-args", "--extras")
	}

	// Propagate additional args (only if not in diff mode)
	if c.AdditionalArgs != "" && !c.Diff {
		args = append(args, strings.Fields(c.AdditionalArgs)...)
	}

	// sops and helm-secrets are only required when encrypted values are
	// actually passed to helm.
	if err := verifySopsDeps(ctx, argsNeedSops(args)); err != nil {
		return err
	}

	// Run helm execution
	err = sys.Runner.RunStream(ctx, stdout, stderr, nil, "helm", args...)

	// Final sops required determination
	if extrasDirEnabled && !g.Sops && hasSopsInExtras(c.Path) {
		sopsRequired = true
	}

	if err != nil {
		if sopsRequired {
			_, _ = fmt.Fprintln(
				stderr,
				"WARNING: SOPS decryption was required but SOPS is disabled.",
			)
		}
		return fmt.Errorf("helm execution failed: %w", err)
	}

	if sopsRequired {
		_, _ = fmt.Fprintln(stderr, "WARNING: SOPS decryption was required but SOPS is disabled.")
	}

	return nil
}

func getInClusterImageTag(
	ctx context.Context,
	namespace, releaseName, imageTagPath string,
) (string, error) {
	out, err := sys.Runner.Run(
		ctx,
		"helm",
		"get",
		"values",
		"--namespace",
		namespace,
		releaseName,
		"-o",
		"json",
	)
	if err != nil {
		return "", fmt.Errorf("failed to get in-cluster helm values: %w", err)
	}

	var m map[string]interface{}
	if err = json.Unmarshal(out, &m); err != nil {
		return "", fmt.Errorf("failed to parse in-cluster helm values JSON: %w", err)
	}

	parts := strings.Split(imageTagPath, ".")
	var current interface{} = m
	for _, part := range parts {
		if curMap, ok := current.(map[string]interface{}); ok {
			current = curMap[part]
		} else {
			return "", fmt.Errorf(
				"image tag path %q not found in-cluster for release %s",
				imageTagPath,
				releaseName,
			)
		}
	}

	if val, ok := current.(string); ok {
		return val, nil
	}
	if current == nil {
		return "", fmt.Errorf(
			"image tag path %q resolved to nil in-cluster for release %s",
			imageTagPath,
			releaseName,
		)
	}
	return fmt.Sprintf("%v", current), nil
}

func checkCurrentK8sClusterName(ctx context.Context, expectedCluster string) error {
	out, err := sys.Runner.Run(ctx, "kubectl", "config", "view", "--minify", "-o", "json")
	if err != nil {
		return fmt.Errorf("failed to get current kubernetes config: %w", err)
	}

	var k8sConfig struct {
		Clusters []struct {
			Name string `json:"name"`
		} `json:"clusters"`
	}
	if err = json.Unmarshal(out, &k8sConfig); err != nil {
		return fmt.Errorf("failed to parse current kubernetes config: %w", err)
	}
	if len(k8sConfig.Clusters) == 0 {
		return fmt.Errorf("no cluster configuration found in current context")
	}

	currentCluster := k8sConfig.Clusters[0].Name
	if currentCluster != expectedCluster {
		return fmt.Errorf(
			"current kubernetes cluster %q does not match configured cluster %q",
			currentCluster,
			expectedCluster,
		)
	}
	return nil
}

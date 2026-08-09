package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/config"
	"github.com/panubo/pnbapp/pkg/helm"
	"github.com/panubo/pnbapp/pkg/sys"
)

// NOTE TO DEVELOPERS:
// When implementing commands like "template" that output raw data (e.g. Kubernetes manifests) to stdout,
// any debug, trace, or verbose logging must be printed strictly to os.Stderr.
// This is critical because users commonly pipe the stdout of these commands directly to other tools
// (e.g., `pnbapp template apps/prod/mychart | kubectl apply -f -`), and any stdout contamination will break parsing.

// TemplateCmd implements the template subcommand.
type TemplateCmd struct {
	Path string `arg:"" optional:"" default:"." help:"Path to the pnbapp directory containing config.yaml."`
}

// Run executes the template subcommand.
func (c *TemplateCmd) Run(g *Globals) error {
	ctx := context.Background()

	// Verify target directory exists
	info, err := os.Stat(c.Path)
	if err != nil {
		return fmt.Errorf("failed to access path %s: %w", c.Path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("path %s is not a directory", c.Path)
	}

	// Check if config.yaml or config.sh exists
	yamlPath := filepath.Join(c.Path, "config.yaml")
	shPath := filepath.Join(c.Path, "config.sh")

	_, yamlErr := os.Stat(yamlPath)
	_, shErr := os.Stat(shPath)

	if yamlErr != nil && shErr == nil {
		fmt.Println("NOT IMPLEMENTED: Legacy config.sh is not yet supported")
		return nil
	}

	if yamlErr != nil {
		return fmt.Errorf("directory %s does not contain a config.yaml", c.Path)
	}

	// Parse and validate config.yaml
	cfg, err := config.ReadFile(yamlPath)
	if err != nil {
		return fmt.Errorf("failed to read config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("config validation failed: %w", err)
	}

	// Verify helm version
	if err := helm.VerifyVersion(ctx); err != nil {
		return err
	}

	// Build helm arguments
	args, err := helm.BuildTemplateArgs(ctx, c.Path, cfg, g.KubeVersion, g.Sops)
	if err != nil {
		return fmt.Errorf("failed to build helm template arguments: %w", err)
	}

	// Get absolute path of c.Path for APP_VALUES_PATH
	absPath, err := filepath.Abs(c.Path)
	if err != nil {
		return fmt.Errorf("failed to get absolute path for %s: %w", c.Path, err)
	}

	// Append post-renderer arguments to helm template call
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
	if cfg.ExtrasDir != nil && *cfg.ExtrasDir {
		args = append(args, "--post-renderer-args", "--extras")
	}

	if g.DryRun {
		fmt.Fprintf(os.Stderr, "+ [Dryrun] helm %s\n", strings.Join(args, " "))
		return nil
	}

	if g.Verbose {
		fmt.Fprintf(os.Stderr, "+ helm %s\n", strings.Join(args, " "))
	}

	// Run helm template streaming stdout/stderr
	err = sys.Runner.RunStream(ctx, os.Stdout, os.Stderr, nil, "helm", args...)
	if err != nil {
		return fmt.Errorf("helm template execution failed: %w", err)
	}

	return nil
}

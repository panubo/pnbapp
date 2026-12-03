package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/panubo/pnbapp/pkg/app"
	"github.com/panubo/pnbapp/pkg/helm"
)

// ValidateCmd implements the validate subcommand.
type ValidateCmd struct {
	Path       string `arg:"" optional:"" default:"." help:"Path to a config.yaml file or a directory containing config.yaml."`
	ConfigOnly bool   `                               help:"Only validate config.yaml; do not verify the chart or check YAML files." name:"config-only"`
}

// Help provides the long-form manual displayed on "pnbapp validate --help".
func (c *ValidateCmd) Help() string {
	return `Description:
  Validates a pnbapp config.yaml for correct structure and field values.
  The path may point at a config.yaml file directly or at a directory
  containing one (in which case <dir>/config.yaml is used).

  By default the command also performs lightweight checks on the rest of the
  pnbapp:
    1. The chart exists at the configured repoURL/chart/targetRevision (or
       at <repo>/charts/<chart> when repoURL is unset).
    2. The values files (values-base.yaml, values.yaml, secrets.yaml and
       extraValues) and extras/*.yaml files are syntactically valid YAML.

  Use --config-only for a fast, offline check that only validates
  config.yaml and runs no external binaries.

Prerequisites:
  - none with --config-only.
  - helm v3 on PATH for the full check.
  - git for charts that live in the repository's charts/ directory.

Examples:
  # Validate config.yaml, the chart reference, and YAML files
  pnbapp validate

  # Validate only config.yaml (no network access or helm required)
  pnbapp validate --config-only

  # Validate a specific app directory
  pnbapp validate examples/argocd

  # Validate an explicit config file
  pnbapp validate examples/argocd/config.yaml`
}

// Run executes the validate subcommand.
//
// Validation intentionally stops at config.yaml structure, chart existence,
// and YAML syntax. helm lint is not used because it also enforces chart lint
// rules; a valid pnbapp could then fail for unrelated chart issues.
// values.schema.json validation is left to "pnbapp template", which performs
// a real render.
func (c *ValidateCmd) Run(g *Globals) error {
	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	targetPath := c.Path

	// Stat the path to check if it's a directory or a file.
	info, err := os.Stat(targetPath)
	if err != nil {
		return fmt.Errorf("failed to access path %s: %w", targetPath, err)
	}

	if info.IsDir() {
		// If it's a directory, append "config.yaml"
		targetPath = filepath.Join(targetPath, "config.yaml")
		_, err = os.Stat(targetPath)
		if err != nil {
			return fmt.Errorf("config.yaml not found in directory %s: %w", c.Path, err)
		}
	}

	if g.Verbose {
		_, _ = fmt.Fprintf(stdout, "Reading and validating configuration file: %s\n", targetPath)
	}

	cfg, err := app.ReadFile(targetPath)
	if err != nil {
		return fmt.Errorf("invalid config file format: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("config validation failed: %w", err)
	}

	if c.ConfigOnly {
		_, _ = fmt.Fprintf(stdout, "Config file %s is valid.\n", targetPath)
		return nil
	}

	ctx := context.Background()
	if err := helm.VerifyVersion(ctx); err != nil {
		return err
	}

	appDir := filepath.Dir(targetPath)
	src, err := helm.ResolveChartSource(ctx, appDir, cfg)
	if err != nil {
		return fmt.Errorf("chart validation failed: %w", err)
	}
	if err := helm.VerifyChartExists(ctx, src); err != nil {
		return fmt.Errorf("chart validation failed: %w", err)
	}
	if src.Local {
		_, _ = fmt.Fprintf(stdout, "Chart %s exists.\n", src.Path)
	} else {
		_, _ = fmt.Fprintf(stdout, "Chart %s version %s exists.\n", src.Name, src.Version)
	}

	files, err := helm.ValuesFiles(appDir, cfg)
	if err != nil {
		return fmt.Errorf("values files validation failed: %w", err)
	}
	files = append(files, helm.ExtrasFiles(appDir, cfg)...)
	for _, path := range files {
		if err := app.ValidateYAMLFile(path); err != nil {
			return fmt.Errorf("YAML validation failed for %s: %w", path, err)
		}
	}
	if len(files) > 0 {
		_, _ = fmt.Fprintf(stdout, "YAML files are valid (%d checked).\n", len(files))
	} else {
		_, _ = fmt.Fprintln(
			stdout,
			"No values or extras YAML files found; skipping YAML validation.",
		)
	}

	_, _ = fmt.Fprintf(stdout, "Config file %s is valid.\n", targetPath)
	return nil
}

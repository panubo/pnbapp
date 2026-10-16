package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/panubo/pnbapp/pkg/app"
)

// ValidateCmd implements the validate subcommand.
type ValidateCmd struct {
	Path string `arg:"" optional:"" default:"." help:"Path to a config.yaml file or a directory containing config.yaml."`
}

// Help provides the long-form manual displayed on "pnbapp validate --help".
func (c *ValidateCmd) Help() string {
	return `Description:
  Validates a pnbapp config.yaml for correct structure and field values.
  The path may point at a config.yaml file directly or at a directory
  containing one (in which case <dir>/config.yaml is used).

Prerequisites:
  - none; this is a pure config check and runs no external binaries.

Examples:
  # Validate the pnbapp in the current directory
  pnbapp validate

  # Validate a specific app directory
  pnbapp validate examples/argocd

  # Validate an explicit config file
  pnbapp validate examples/argocd/config.yaml`
}

// Run executes the validate subcommand.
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

	_, _ = fmt.Fprintf(stdout, "Config file %s is valid.\n", targetPath)
	return nil
}

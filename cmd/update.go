package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/panubo/pnbapp/pkg/app"
)

// UpdateCmd implements the "update" subcommand.
type UpdateCmd struct {
	Path string `arg:"" help:"Path to the pnbapp directory to update (or its config.yaml file)."`
	Ref  string `       help:"Path to the reference source (e.g. a checked-out reference-kubernetes repository)." name:"ref" required:""`
}

// Help provides the long-form manual displayed on "pnbapp update --help".
func (c *UpdateCmd) Help() string {
	return `Description:
  Updates a pnbapp from a reference source. The reference app is located via
  the x-pnb-ref extension in the target pnbapp's config.yaml: <ref>/<x-pnb-ref>
  must be a directory containing the upstream copy of the app.

  Two files are updated:
    1. config.yaml — deep-merged with <ref>/<x-pnb-ref>/config.yaml; on any
       conflict the reference value takes priority. The merged result is
       validated (same checks as "pnbapp validate") before it is written;
       if it fails validation nothing is written.
    2. values-base.yaml — replaced with the reference copy when the reference
       app has one; if the reference app does not have a values-base.yaml the
       local copy is left untouched.

Prerequisites:
  - none; this command only reads and writes local files.

Examples:
  # Update the pnbapp in the current directory
  pnbapp update --ref ~/panubo/reference-kubernetes

  # Update a specific app directory
  pnbapp update apps/argocd --ref ~/panubo/reference-kubernetes

  # Preview the merged config.yaml without writing anything
  pnbapp update --dryrun --ref ~/panubo/reference-kubernetes`
}

// Run executes the update subcommand.
func (c *UpdateCmd) Run(g *Globals) error {
	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	// Resolve <path> to a pnbapp directory containing a config.yaml (mirrors validate).
	configPath := c.Path
	info, err := os.Stat(configPath)
	if err != nil {
		return fmt.Errorf("failed to access path %s: %w", configPath, err)
	}
	if info.IsDir() {
		configPath = filepath.Join(configPath, "config.yaml")
		if _, err := os.Stat(configPath); err != nil {
			return fmt.Errorf("config.yaml not found in directory %s: %w", c.Path, err)
		}
	}
	appDir := filepath.Dir(configPath)

	// Resolve the x-pnb-ref extension to locate the reference app.
	cfg, err := app.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", configPath, err)
	}
	pnbRef, ok := app.PnbRef(cfg)
	if !ok {
		return fmt.Errorf("no x-pnb-ref found in %s; cannot resolve a reference app", configPath)
	}

	refDir := filepath.Join(c.Ref, pnbRef)
	refInfo, err := os.Stat(refDir)
	if err != nil || !refInfo.IsDir() {
		return fmt.Errorf("reference app %q not found under --ref %q", pnbRef, c.Ref)
	}

	refConfigPath := filepath.Join(refDir, "config.yaml")
	refConfigBytes, err := os.ReadFile(filepath.Clean(refConfigPath))
	if err != nil {
		return fmt.Errorf("failed to read reference config %s: %w", refConfigPath, err)
	}

	localBytes, err := os.ReadFile(filepath.Clean(configPath))
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", configPath, err)
	}

	merged, err := app.Merge(localBytes, refConfigBytes)
	if err != nil {
		return fmt.Errorf("failed to merge config.yaml: %w", err)
	}

	// Validate the merged result before writing it, mirroring "pnbapp validate":
	// strict decoding (unknown fields and non x- extensions are rejected) plus
	// semantic checks (e.g. required 'chart' key). (The local config was already
	// strictly decoded by app.ReadFile above.)
	mergedCfg, err := app.Read(bytes.NewReader(merged))
	if err != nil {
		return fmt.Errorf("merged config.yaml failed validation: %w", err)
	}
	if err := mergedCfg.Validate(); err != nil {
		return fmt.Errorf("merged config.yaml failed validation: %w", err)
	}

	configChanged := !app.YAMLEqual(localBytes, merged)

	// values-base.yaml is optional in the reference: only refresh it when the
	// reference app actually ships one.
	refBasePath := filepath.Join(refDir, "values-base.yaml")
	refBase, refBaseErr := os.ReadFile(filepath.Clean(refBasePath))
	if refBaseErr != nil && !os.IsNotExist(refBaseErr) {
		return fmt.Errorf("failed to read %s: %w", refBasePath, refBaseErr)
	}
	localBasePath := filepath.Join(appDir, "values-base.yaml")
	var localBase []byte
	if refBaseErr == nil {
		localBase, _ = os.ReadFile(filepath.Clean(localBasePath))
		// (A missing local file simply means the file will be written.)
	}
	baseChanged := refBaseErr == nil && !bytes.Equal(localBase, refBase)

	if g.DryRun {
		if !configChanged && !baseChanged {
			_, _ = fmt.Fprintln(stderr, "+ [Dryrun] No changes required.")
			return nil
		}
		if configChanged {
			_, _ = fmt.Fprintf(
				stderr, "+ [Dryrun] Would write merged config.yaml to %s:\n", configPath)
			_, _ = fmt.Fprintln(stderr, "---")
			_, _ = stderr.Write(merged)
		}
		if baseChanged {
			_, _ = fmt.Fprintf(
				stderr,
				"\n+ [Dryrun] Would replace %s with %s:\n",
				localBasePath,
				refBasePath,
			)
			_, _ = fmt.Fprintln(stderr, "---")
			_, _ = stderr.Write(refBase)
		}
		return nil
	}

	if configChanged {
		if err := writePreserveMode(configPath, merged); err != nil {
			return fmt.Errorf("failed to write %s: %w", configPath, err)
		}
		_, _ = fmt.Fprintf(stdout, "Updated %s from reference %s\n", configPath, refConfigPath)
	} else {
		_, _ = fmt.Fprintf(stdout, "%s is already up to date\n", configPath)
	}

	switch {
	case refBaseErr != nil:
		_, _ = fmt.Fprintf(
			stdout,
			"Reference has no values-base.yaml; leaving %s unchanged\n",
			localBasePath,
		)
	case baseChanged:
		if err := writePreserveMode(localBasePath, refBase); err != nil {
			return fmt.Errorf("failed to write %s: %w", localBasePath, err)
		}
		_, _ = fmt.Fprintf(stdout, "Replaced %s from reference %s\n", localBasePath, refBasePath)
	default:
		_, _ = fmt.Fprintf(stdout, "%s is already up to date\n", localBasePath)
	}

	return nil
}

// writePreserveMode writes data to path, preserving the file mode of an
// existing file and defaulting to 0644 for new files.
func writePreserveMode(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	// #nosec G703 -- path is a user-supplied CLI argument and cleaned.
	return os.WriteFile(filepath.Clean(path), data, mode)
}

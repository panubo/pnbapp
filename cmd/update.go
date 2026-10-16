package cmd

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/panubo/pnbapp/pkg/app"
)

// UpdateCmd implements the "update" subcommand.
type UpdateCmd struct {
	Paths     []string `arg:"" name:"path"      required:"" help:"Path to a pnbapp directory (or its config.yaml file) to update. Multiple paths may be given."`
	Ref       string   `       name:"ref"       required:"" help:"Path to the reference source (e.g. a checked-out reference-kubernetes repository)."`
	Recursive bool     `       name:"recursive"             help:"Recursively search each path for pnbapp directories; the search stops descending into any directory that contains a config.yaml." short:"r"`
}

// Help provides the long-form manual displayed on "pnbapp update --help".
func (c *UpdateCmd) Help() string {
	return `Description:
  Updates one or more pnbapps from a reference source. The reference app is
  located via the x-pnb-ref extension in each target pnbapp's config.yaml:
  <ref>/<x-pnb-ref> must be a directory containing the upstream copy of the
  app.

  Two files are updated per pnbapp:
    1. config.yaml — deep-merged with <ref>/<x-pnb-ref>/config.yaml; on any
       conflict the reference value takes priority. The merged result is
       validated (same checks as "pnbapp validate") before it is written;
       if it fails validation nothing is written for that pnbapp.
    2. values-base.yaml — replaced with the reference copy when the reference
       app has one; if the reference app does not have a values-base.yaml the
       local copy is left untouched.

  Each pnbapp is processed independently. An error in one pnbapp (e.g. an
  invalid merged config.yaml) is reported, the remaining pnbapps are still
  processed, and the command exits non-zero if any pnbapp fails.

  With -r, each path is treated as a search root instead of a pnbapp itself:
  every directory containing a config.yaml is updated, and the search stops
  descending once such a directory is found.

Prerequisites:
  - none; this command only reads and writes local files.

Examples:
  # Update the pnbapp in the current directory
  pnbapp update . --ref ~/panubo/reference-kubernetes

  # Update multiple pnbapps
  pnbapp update apps/cert-manager apps/prometheus --ref ~/panubo/reference-kubernetes

  # Recursively find and update all pnbapps under cluster directories
  pnbapp update -r apps/cluster1 apps/cluster2 --ref ~/panubo/reference-kubernetes

  # Preview the merged config.yaml without writing anything
  pnbapp update . --dryrun --ref ~/panubo/reference-kubernetes`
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

	targets, err := c.collectTargets()
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return fmt.Errorf("no pnbapps found under: %s", strings.Join(c.Paths, ", "))
	}

	var failures int
	for _, configPath := range targets {
		if len(targets) > 1 {
			_, _ = fmt.Fprintf(stdout, "Working on %s\n", filepath.Dir(configPath))
		}
		if err := c.updateApp(g, stdout, stderr, configPath); err != nil {
			if len(targets) == 1 {
				// Single pnbapp: surface the detailed error directly.
				return err
			}
			_, _ = fmt.Fprintf(stderr, "ERROR: %s: %v\n", filepath.Dir(configPath), err)
			failures++
		}
	}

	if failures > 0 {
		return fmt.Errorf("%d of %d app(s) failed to update", failures, len(targets))
	}
	return nil
}

// collectTargets resolves each positional path into the config.yaml file(s)
// of the pnbapps to update. Without -r, every path must itself be a pnbapp
// directory (or a config.yaml file). With -r, each path is searched
// recursively: every directory containing a config.yaml is a pnbapp, and the
// search does not descend any deeper into such a directory (so pnbapp-internal
// subdirectories such as extras/ are never scanned).
func (c *UpdateCmd) collectTargets() ([]string, error) {
	var targets []string

	for _, path := range c.Paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("failed to access path %s: %w", path, err)
		}

		if !c.Recursive || !info.IsDir() {
			// Non-recursive (or an explicit config.yaml file): the path must
			// be a pnbapp itself.
			configPath := path
			if info.IsDir() {
				configPath = filepath.Join(path, "config.yaml")
				if _, err := os.Stat(configPath); err != nil {
					return nil, fmt.Errorf("config.yaml not found in directory %s", path)
				}
			}
			targets = append(targets, configPath)
			continue
		}

		// Recursive search; stop descending once a pnbapp directory is found.
		walkErr := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return nil
			}
			// Skip hidden directories (e.g. .git).
			if p != path && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			configPath := filepath.Join(p, "config.yaml")
			if _, err := os.Stat(configPath); err == nil {
				targets = append(targets, configPath)
				return filepath.SkipDir // found a pnbapp: do not descend deeper
			}
			return nil
		})
		if walkErr != nil {
			return nil, fmt.Errorf("failed to search for pnbapps under %s: %w", path, walkErr)
		}
	}

	sort.Strings(targets)
	return targets, nil
}

// updateApp updates a single pnbapp identified by its config.yaml path.
func (c *UpdateCmd) updateApp(g *Globals, stdout, stderr io.Writer, configPath string) error {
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

package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/panubo/pnbapp/pkg/app"
	"github.com/panubo/pnbapp/pkg/gitref"
)

// UpdateCmd implements the "update" subcommand.
type UpdateCmd struct {
	Paths     []string `arg:"" name:"path"      required:"" help:"Path to a pnbapp directory (or its config.yaml file) to update. Multiple paths may be given."`
	Ref       string   `       name:"ref"       required:"" help:"Reference source: a local path to a checked-out reference repository, or a git URL (git@, git://, ssh://, http://, https://) which is cloned into (or refreshed from) the reference cache."`
	RefCache  string   `       name:"ref-cache"             help:"Cache directory for git reference sources (default: the OS user cache dir + pnbapp, e.g. ~/.cache/pnbapp)."                                                                                 env:"PNBAPP_REF_CACHE"`
	Recursive bool     `       name:"recursive"             help:"Recursively search each path for pnbapp directories; the search stops descending into any directory that contains a config.yaml."                                                                                  short:"r"`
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

  The --ref argument is normally a local path to a checked-out reference
  repository. It may also be a git repository URL (git@, git://, ssh://,
  http://, https://): the repository is then cloned into the reference cache
  (by default <user cache dir>/pnbapp/<repo>; override the location with
  --ref-cache) and that cached checkout is used as the reference source. The
  user cache dir is OS dependent:
    - Unix:    $XDG_CACHE_HOME if non-empty, else $HOME/.cache  (~/.cache/pnbapp)
    - macOS:   $HOME/Library/Caches                            (~/Library/Caches/pnbapp)
    - Windows: %LocalAppData%                                  (%LocalAppData%/pnbapp)
    - Plan 9:  $home/lib/cache                                 ($home/lib/cache/pnbapp)
  An existing cached clone is reused and refreshed (git fetch + pull
  --ff-only) instead of re-cloned. Git authentication uses the host's
  credentials (SSH keys, credential helpers, ...).

  Each pnbapp is processed independently. An error in one pnbapp (e.g. an
  invalid merged config.yaml) is reported, the remaining pnbapps are still
  processed, and the command exits non-zero if any pnbapp fails.
  Single-pnbapp invocations fail immediately with the detailed error.
  Pnbapps without an x-pnb-ref extension are skipped (status "skipped");
  they are not counted as failures.

  With -r, each path is treated as a search root instead of a pnbapp itself:
  every directory containing a config.yaml is updated, and the search stops
  descending once such a directory is found.

  Output: one line per pnbapp, with paths relative to the enclosing git
  repository root (falling back to the current directory outside a
  repository). Example:

    apps/cluster1/argocd      ok      up to date
    apps/cluster1/prometheus  ok      config.yaml updated, values-base.yaml replaced
    apps/cluster1/local-only  skipped no x-pnb-ref found in config.yaml
    apps/cluster1/legacy      FAILED  reference app "apps/legacy" not found in reference

  A summary line is always printed, prefixed with the run outcome:

    Success: 3 app(s) — 1 updated, 1 up to date, 1 skipped, 0 failed
    FAILED: 4 app(s) — 0 updated, 1 up to date, 0 skipped, 3 failed

  A failed run exits non-zero.

Prerequisites:
  - none for a local --ref path (the command only reads and writes local
    files); the "git" binary when --ref is a git URL.

Examples:
  # Update the pnbapp in the current directory
  pnbapp update . --ref ~/panubo/reference-kubernetes

  # Update multiple pnbapps
  pnbapp update apps/cert-manager apps/prometheus --ref ~/panubo/reference-kubernetes

  # Recursively find and update all pnbapps under cluster directories
  pnbapp update -r apps/cluster1 apps/cluster2 --ref ~/panubo/reference-kubernetes

  # Preview the merged config.yaml without writing anything
  pnbapp update . --dryrun --ref ~/panubo/reference-kubernetes

  # Use a git repository as the reference source; it is cloned into the
  # reference cache (e.g. ~/.cache/pnbapp/reference-kubernetes on Linux, or
  # --ref-cache) and refreshed on subsequent runs
  pnbapp update -r apps --ref git@github.com:panubo/reference-kubernetes.git`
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

	// A --ref that is a git URL is resolved to a cached local checkout.
	refRoot, err := c.resolveRef()
	if err != nil {
		return err
	}
	c.Ref = refRoot

	targets, err := c.collectTargets()
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return fmt.Errorf("no pnbapps found under: %s", strings.Join(c.Paths, ", "))
	}

	// All reported paths are relative to the enclosing git repository root.
	rel := newRelPath()

	type appResult struct {
		status  string // "ok" or "skipped" (empty when err != nil)
		dir     string
		changed bool
		details string
		err     error
	}
	var results []appResult

	for _, configPath := range targets {
		dir := rel(filepath.Dir(configPath))
		status, updated, details, err := c.updateApp(g, stdout, stderr, rel, configPath)
		results = append(results, appResult{
			status:  status,
			dir:     dir,
			changed: updated,
			details: details,
			err:     err,
		})
	}

	// Print one aligned line per pnbapp. Column widths are derived from the
	// data so dir, status and detail always line up.
	type line struct {
		dir, status, detail string
	}
	lines := make([]line, 0, len(results))
	var updated, unchanged, skipped, failed int
	for _, r := range results {
		l := line{dir: r.dir}
		switch {
		case r.err != nil:
			failed++
			l.status, l.detail = "FAILED", r.err.Error()
		case r.status == "skipped":
			skipped++
			l.status, l.detail = r.status, r.details
		default:
			if r.changed {
				updated++
			} else {
				unchanged++
			}
			l.status = r.status
			l.detail = r.details
			if !r.changed {
				l.detail = "up to date"
			}
		}
		lines = append(lines, l)
	}
	var dirW, statusW int
	for _, l := range lines {
		if len(l.dir) > dirW {
			dirW = len(l.dir)
		}
		if len(l.status) > statusW {
			statusW = len(l.status)
		}
	}
	for _, l := range lines {
		_, _ = fmt.Fprintf(stdout, "%-*s  %-*s  %s\n", dirW+2, l.dir, statusW+2, l.status, l.detail)
	}

	// Always print a summary line, prefixed with the run outcome.
	label := "Success"
	if failed > 0 {
		label = "FAILED"
	}
	changedLabel := "updated"
	if g.DryRun {
		changedLabel = "would be updated"
	}
	_, _ = fmt.Fprintf(
		stdout,
		"\n%s: %d app(s) — %d %s, %d up to date, %d skipped, %d failed\n",
		label, len(results), updated, changedLabel, unchanged, skipped, failed,
	)

	if failed > 0 {
		// The FAILED summary above already reports the failure; exit
		// non-zero without printing another error line.
		return SilentExit{}
	}
	return nil
}

// newRelPath returns a function that renders paths relative to the enclosing
// git repository root (the nearest ancestor containing a .git entry). Outside
// a repository it falls back to paths relative to the current working
// directory, or the absolute path when that would escape it.
func newRelPath() func(string) string {
	repoRoot := findRepoRoot(".")
	base := repoRoot
	if base == "" {
		if cwd, err := os.Getwd(); err == nil {
			base = cwd
		}
	}
	return func(p string) string {
		abs, err := filepath.Abs(p)
		if err != nil {
			return p
		}
		if base != "" {
			if r, err := filepath.Rel(base, abs); err == nil && !strings.HasPrefix(r, "..") {
				return r
			}
		}
		return abs
	}
}

// findRepoRoot walks up from dir (inclusive) looking for a .git entry
// (directory or file, the latter for worktrees/submodules). It returns the
// repository root, or "" when none is found.
func findRepoRoot(dir string) string {
	d, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

// resolveRef returns the local directory to use as the reference source:
// plain paths are returned unchanged, git URLs are cloned (or refreshed,
// when already cached) under the reference cache directory using the host's
// git credentials.
func (c *UpdateCmd) resolveRef() (string, error) {
	if !gitref.IsURL(c.Ref) {
		return c.Ref, nil
	}
	cacheDir := c.RefCache
	if cacheDir == "" {
		d, err := os.UserCacheDir()
		if err != nil {
			return "", fmt.Errorf("failed to determine cache directory: %w", err)
		}
		cacheDir = filepath.Join(d, "pnbapp")
	}
	return gitref.Resolve(context.Background(), c.Ref, cacheDir)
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

// updateApp updates a single pnbapp identified by its config.yaml path. It
// reports the per-file outcome as details (e.g. "config.yaml updated") and
// whether any file was changed. rel renders paths for user-facing messages.
func (c *UpdateCmd) updateApp(
	g *Globals,
	stdout, stderr io.Writer,
	rel func(string) string,
	configPath string,
) (string, bool, string, error) {
	appDir := filepath.Dir(configPath)
	relConfig := rel(configPath)

	// Resolve the x-pnb-ref extension to locate the reference app.
	cfg, err := app.ReadFile(configPath)
	if err != nil {
		if errors.Is(err, app.ErrDecode) {
			// Summarise detailed YAML decode errors (duplicate keys, unknown
			// fields, ...) into a short pointer to the validate subcommand.
			return "", false, "", errors.New(
				"failed validation (check config.yaml with pnbapp validate)",
			)
		}
		return "", false, "", fmt.Errorf("failed to read %s: %w", relConfig, err)
	}
	pnbRef, ok := app.PnbRef(cfg)
	if !ok {
		// No x-pnb-ref: this pnbapp is not tracked by the reference source.
		// Skip it rather than failing the run.
		return "skipped", false, "no x-pnb-ref found in config.yaml", nil
	}

	// The reference app is valid only when the directory exists AND contains
	// a config.yaml; both cases produce the same user-facing error.
	refDir := filepath.Join(c.Ref, pnbRef)
	refConfigPath := filepath.Join(refDir, "config.yaml")
	refInfo, refErr := os.Stat(refDir)
	_, refCfgErr := os.Stat(refConfigPath)
	if refErr != nil || !refInfo.IsDir() || refCfgErr != nil {
		return "", false, "", fmt.Errorf("reference app %q not found in reference", pnbRef)
	}

	refConfigBytes, err := os.ReadFile(filepath.Clean(refConfigPath))
	if err != nil {
		return "", false, "", fmt.Errorf(
			"failed to read reference config %s: %w",
			refConfigPath,
			err,
		)
	}

	localBytes, err := os.ReadFile(filepath.Clean(configPath))
	if err != nil {
		return "", false, "", fmt.Errorf("failed to read %s: %w", relConfig, err)
	}

	merged, err := app.Merge(localBytes, refConfigBytes)
	if err != nil {
		return "", false, "", fmt.Errorf("failed to merge config.yaml: %w", err)
	}

	// Validate the merged result before writing it, mirroring "pnbapp validate":
	// strict decoding (unknown fields and non x- extensions are rejected) plus
	// semantic checks (e.g. required 'chart' key). (The local config was already
	// strictly decoded by app.ReadFile above.)
	mergedCfg, err := app.Read(bytes.NewReader(merged))
	if err != nil {
		return "", false, "", fmt.Errorf("merged config.yaml failed validation: %w", err)
	}
	if err := mergedCfg.Validate(); err != nil {
		return "", false, "", fmt.Errorf("merged config.yaml failed validation: %w", err)
	}

	configChanged := !app.YAMLEqual(localBytes, merged)

	// values-base.yaml is optional in the reference: only refresh it when the
	// reference app actually ships one.
	refBasePath := filepath.Join(refDir, "values-base.yaml")
	refBase, refBaseErr := os.ReadFile(filepath.Clean(refBasePath))
	if refBaseErr != nil && !os.IsNotExist(refBaseErr) {
		return "", false, "", fmt.Errorf("failed to read %s: %w", refBasePath, refBaseErr)
	}
	localBasePath := filepath.Join(appDir, "values-base.yaml")
	var localBase []byte
	if refBaseErr == nil {
		localBase, _ = os.ReadFile(filepath.Clean(localBasePath))
		// (A missing local file simply means the file will be written.)
	}
	baseChanged := refBaseErr == nil && !bytes.Equal(localBase, refBase)

	configDetail := "config.yaml unchanged"
	if configChanged {
		configDetail = "config.yaml updated"
	}
	baseDetail := "values-base.yaml unchanged"
	switch {
	case refBaseErr != nil:
		baseDetail = "values-base.yaml skipped (not in reference)"
	case baseChanged:
		baseDetail = "values-base.yaml replaced"
	}
	if g.DryRun && configChanged {
		configDetail = "config.yaml would be updated"
	}
	if g.DryRun && baseChanged {
		baseDetail = "values-base.yaml would be replaced"
	}

	details := strings.Join([]string{configDetail, baseDetail}, ", ")

	if g.DryRun {
		if !configChanged && !baseChanged {
			_, _ = fmt.Fprintf(stderr, "+ [Dryrun] %s: no changes required\n", rel(appDir))
			return "ok", false, details, nil
		}
		if configChanged {
			_, _ = fmt.Fprintf(
				stderr, "+ [Dryrun] Would write merged config.yaml to %s:\n", relConfig)
			_, _ = fmt.Fprintln(stderr, "---")
			_, _ = stderr.Write(merged)
		}
		if baseChanged {
			_, _ = fmt.Fprintf(
				stderr,
				"\n+ [Dryrun] Would replace %s with %s:\n",
				rel(localBasePath),
				refBasePath,
			)
			_, _ = fmt.Fprintln(stderr, "---")
			_, _ = stderr.Write(refBase)
		}
		return "ok", configChanged || baseChanged, details, nil
	}

	if configChanged {
		if err := writePreserveMode(configPath, merged); err != nil {
			return "", false, "", fmt.Errorf("failed to write %s: %w", relConfig, err)
		}
	}
	if refBaseErr == nil && baseChanged {
		if err := writePreserveMode(localBasePath, refBase); err != nil {
			return "", false, "", fmt.Errorf("failed to write %s: %w", rel(localBasePath), err)
		}
	}

	return "ok", configChanged || baseChanged, details, nil
}

// SilentExit is a marker error: the command has already reported the
// failure in its own output, so the CLI should exit non-zero without
// printing an additional error line. main.go special-cases it.
type SilentExit struct{}

func (SilentExit) Error() string { return "" }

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

package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/panubo/pnbapp/pkg/helmdiff/diff"
	"github.com/panubo/pnbapp/pkg/helmdiff/manifest"
	"github.com/panubo/pnbapp/pkg/sys"
)

// DiffCmd holds the comparison commands.
type DiffCmd struct {
	Dir DiffDirCmd `cmd:"" help:"Compares two pnbapp directories or raw manifest files."              name:"dir"`
	Git DiffGitCmd `cmd:"" help:"Compares a pnbapp directory or raw manifest file against a git ref." name:"git"`
}

// Help provides the long-form manual displayed on "pnbapp diff --help".
func (c *DiffCmd) Help() string {
	return `Description:
  Compares manifests from two sources and diffs the results, either as a
  plain unified diff or via the built-in helm-diff engine (which groups
  the change by resource).

  Each source may be a pnbapp directory (rendered with helm template)
  or a single file containing raw Kubernetes manifests (used verbatim,
  no helm templating). File paths allow helmdiffing large pre-rendered
  manifests in the same way as helm charts/releases.

Subcommands:
  dir   Diff two pnbapp directories (or manifest files) against each other.
  git   Diff the app in the current working tree against another git ref
        (default: main). Uses a temporary git worktree for the base ref.

Prerequisites:
  - helm v3 on PATH when a source is a pnbapp directory (validated before
    rendering; Helm v4 is not supported)
  - helm 'secrets' plugin and sops on PATH when encrypted values are actually
    decrypted (--sops, default: enabled); both are validated together only
    when needed
  - kubeconform on PATH when --kubeconform is enabled (default: enabled)
  - git for 'diff git' (the path must be inside a git repository)

Examples:
  # Diff the current app against the main branch (helm-diff mode)
  pnbapp diff git

  # Diff a raw Kubernetes manifest file against its version on the main
  # branch (no helm templating involved)
  pnbapp diff git prod/manifests.yaml

  # Diff without decrypting SOPS-encrypted values, so no access to the
  # secrets (e.g. SOPS/KMS credentials) is required
  pnbapp diff git --no-sops

  # Diff two directories against each other
  pnbapp diff dir examples/argocd examples/argocd-staging

  # Diff two raw manifest files against each other
  pnbapp diff dir prod/manifests.yaml staging/manifests.yaml`
}

// renderSide renders one side of a diff into g.Stdout.
//
// A file path is used verbatim as raw Kubernetes manifests (no helm
// templating involved), which allows helmdiffing large pre-rendered
// manifests. A directory path is treated as a pnbapp app directory and
// rendered with helm template as usual.
//
// It reports whether SOPS decryption was required but disabled.
func renderSide(g *Globals, path, imageTag string, kubeconform bool) (bool, error) {
	ctx := context.Background()

	info, err := os.Stat(path)
	if err != nil {
		return false, fmt.Errorf("path %s does not exist or is inaccessible: %w", path, err)
	}

	// Raw manifest mode: use the file contents verbatim, no helm involved.
	if !info.IsDir() {
		// #nosec G304 -- file path comes from the user's CLI argument
		data, err := os.ReadFile(path)
		if err != nil {
			return false, fmt.Errorf("failed to read manifest file %s: %w", path, err)
		}

		stdout := g.Stdout
		if stdout == nil {
			stdout = os.Stdout
		}
		stderr := g.Stderr
		if stderr == nil {
			stderr = os.Stderr
		}

		if _, err := stdout.Write(data); err != nil {
			return false, err
		}

		if kubeconform {
			kcOut, kcErr := runKubeconform(ctx, g.kubeconformOptions(true), data)
			if kcOut != "" {
				_, _ = fmt.Fprint(stderr, kcOut)
			}
			if kcErr != nil {
				return false, fmt.Errorf("kubeconform validation failed for %s: %w", path, kcErr)
			}
		}

		return false, nil
	}

	// Pnbapp app directory mode: helm template (which verifies helm itself).
	cmd := &TemplateCmd{
		Path:        path,
		ImageTag:    imageTag,
		Kubeconform: kubeconform,
	}
	if err := cmd.Run(g); err != nil {
		return false, err
	}

	return cmd.SopsRequired, nil
}

// DiffGitCmd implements the "diff git" subcommand.
type DiffGitCmd struct {
	Base        string `name:"base"        help:"Git ref/branch to compare against."                                             default:"main"`
	Path        string `                   help:"Path to the app directory or a raw Kubernetes manifest file."                   default:"."         arg:"" optional:""`
	ImageTag    string `name:"image-tag"   help:"Docker image tag to inject when rendering a pnbapp directory."`
	Kubeconform bool   `name:"kubeconform" help:"Validate YAML output with kubeconform."                                         default:"true"                         negatable:""`
	DiffMode    string `name:"diff-mode"   help:"Diff mode to use (diff, helm-diff)."                                            default:"helm-diff"                                 enum:"diff,helm-diff"`
	Compact     int    `name:"compact"     help:"Compact helm-diff output; repeat (--compact --compact, -cc) for extra compact."                                                                           short:"c" type:"counter"`
}

// Help provides the long-form manual displayed on "pnbapp diff git --help".
func (d *DiffGitCmd) Help() string {
	return `Description:
  Renders a pnbapp directory (or reads a raw Kubernetes manifest file) from
  the current working tree and from a git ref, then diffs the two outputs.
  The git ref is checked out in a temporary worktree, so the current working
  tree stays as it is.

  --diff-mode helm-diff (default) prints one section per changed resource.
  --diff-mode diff prints a plain unified diff of the full manifests.
  --compact prints only changed resources with three lines of context and
  their YAML path. Repeat the flag (-cc) for extra compact output: only
  changed lines, and deleted objects reduced to their identity metadata.

Prerequisites:
  - git, with the path inside a git repository
  - helm v3 when the path is a pnbapp directory (Helm v4 is not supported)
  - helm 'secrets' plugin and sops when encrypted values are actually
    decrypted (--sops, default: enabled); both are validated together only
    when needed
  - kubeconform on PATH when --kubeconform is enabled (default: enabled)

Examples:
  # Diff the current app against main
  pnbapp diff git

  # Diff against another branch
  pnbapp diff git --base develop

  # Diff a raw manifest file against its version on main
  pnbapp diff git prod/manifests.yaml

  # Print a plain unified diff of the full manifests
  pnbapp diff git --diff-mode diff`
}

// Run executes the git diff.
func (d *DiffGitCmd) Run(g *Globals) error {
	if g.DryRun {
		return fmt.Errorf("--dryrun is not supported for diff subcommands")
	}

	ctx := context.Background()

	// Resolve absolute path of d.Path
	localPath, err := filepath.Abs(d.Path)
	if err != nil {
		return fmt.Errorf("failed to get absolute path for %s: %w", d.Path, err)
	}

	// A file path is diffed as raw Kubernetes manifests; a directory path is a
	// pnbapp app directory. Git operations always run in a directory, so when
	// a file is given we use its parent directory and re-join the base name.
	localInfo, err := os.Stat(localPath)
	if err != nil {
		return fmt.Errorf("path %s does not exist or is inaccessible: %w", d.Path, err)
	}
	gitDir := localPath
	if !localInfo.IsDir() {
		gitDir = filepath.Dir(localPath)
	}

	// Resolve git top level
	_, err = sys.Runner.Run(ctx, "git", "-C", gitDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("directory is not inside a git repository: %w", err)
	}

	// Resolve relative prefix from git root
	prefixOut, err := sys.Runner.Run(ctx, "git", "-C", gitDir, "rev-parse", "--show-prefix")
	if err != nil {
		return fmt.Errorf("failed to get git relative path: %w", err)
	}
	relPath := strings.TrimSpace(string(prefixOut))
	if !localInfo.IsDir() {
		relPath = filepath.Join(relPath, filepath.Base(localPath))
	}

	// Verify base ref exists in Git
	_, err = sys.Runner.Run(ctx, "git", "-C", gitDir, "rev-parse", "--verify", d.Base)
	if err != nil {
		return fmt.Errorf("invalid base git ref/branch %s: %w", d.Base, err)
	}

	// Create a secure temp directory to hold the worktree
	tmpDir, err := os.MkdirTemp("", "pnbapp-diff-*")
	if err != nil {
		return fmt.Errorf("failed to create temporary directory: %w", err)
	}

	// Register clean-up block
	defer func() {
		// Remove git worktree
		_, _ = sys.Runner.Run(
			context.Background(),
			"git",
			"-C",
			gitDir,
			"worktree",
			"remove",
			"--force",
			tmpDir,
		)
		// Delete temp dir
		_ = os.RemoveAll(tmpDir)
	}()

	// Add detached worktree checking out d.Base
	_, err = sys.Runner.Run(ctx, "git", "-C", gitDir, "worktree", "add", "--detach", tmpDir, d.Base)
	if err != nil {
		return fmt.Errorf("failed to create temporary git worktree for ref %s: %w", d.Base, err)
	}

	// Target path inside the worktree
	worktreePath := filepath.Join(tmpDir, relPath)
	if _, err := os.Stat(worktreePath); err != nil {
		return fmt.Errorf("path %s does not exist on base ref %s", relPath, d.Base)
	}

	var baseBuf bytes.Buffer
	var baseStderrBuf bytes.Buffer
	var localBuf bytes.Buffer
	var localStderrBuf bytes.Buffer
	var baseErr error
	var localErr error

	var wg sync.WaitGroup
	wg.Add(2)

	var baseSops bool
	var localSops bool

	// Goroutine A: Render Base/Worktree version
	go func() {
		defer wg.Done()
		globalsBase := &Globals{
			Sops:                       g.Sops,
			KubeVersion:                g.KubeVersion,
			KubeconformCRDs:            g.KubeconformCRDs,
			KubeconformSchemaLocations: g.KubeconformSchemaLocations,
			KubeconformCache:           g.KubeconformCache,
			KubeconformCacheDir:        g.KubeconformCacheDir,
			Stdout:                     &baseBuf,
			Stderr:                     &baseStderrBuf,
		}
		baseSops, baseErr = renderSide(globalsBase, worktreePath, d.ImageTag, d.Kubeconform)
	}()

	// Goroutine B: Render Local/Working version
	go func() {
		defer wg.Done()
		globalsLocal := &Globals{
			Sops:                       g.Sops,
			KubeVersion:                g.KubeVersion,
			KubeconformCRDs:            g.KubeconformCRDs,
			KubeconformSchemaLocations: g.KubeconformSchemaLocations,
			KubeconformCache:           g.KubeconformCache,
			KubeconformCacheDir:        g.KubeconformCacheDir,
			Stdout:                     &localBuf,
			Stderr:                     &localStderrBuf,
		}
		localSops, localErr = renderSide(globalsLocal, localPath, d.ImageTag, d.Kubeconform)
	}()

	wg.Wait()

	// Check parallel rendering errors
	if baseErr != nil {
		if baseStderrBuf.Len() > 0 {
			return fmt.Errorf(
				"failed to template base ref version: %w\n%s",
				baseErr,
				strings.TrimSpace(baseStderrBuf.String()),
			)
		}
		return fmt.Errorf("failed to template base ref version: %w", baseErr)
	}
	if localErr != nil {
		if localStderrBuf.Len() > 0 {
			return fmt.Errorf(
				"failed to template local version: %w\n%s",
				localErr,
				strings.TrimSpace(localStderrBuf.String()),
			)
		}
		return fmt.Errorf("failed to template local version: %w", localErr)
	}

	// Execute diff based on DiffMode
	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	if d.DiffMode == "helm-diff" {
		// Use native helm-diff manifest-based comparison
		oldIndex := manifest.Parse(baseBuf.Bytes(), "default", true)
		newIndex := manifest.Parse(localBuf.Bytes(), "default", true)

		options := &diff.Options{
			OutputContext: -1,
			Compact:       d.Compact,
			ShowSecrets:   false,
		}

		diff.Manifests(oldIndex, newIndex, options, stdout)
	} else {
		// Existing system diff mode (using tmpDir files)
		baseOutPath := filepath.Join(tmpDir, "base_template_output.yaml")
		localOutPath := filepath.Join(tmpDir, "local_template_output.yaml")

		err = os.WriteFile(baseOutPath, baseBuf.Bytes(), 0600)
		if err != nil {
			return fmt.Errorf("failed to write base template output: %w", err)
		}

		err = os.WriteFile(localOutPath, localBuf.Bytes(), 0600)
		if err != nil {
			return fmt.Errorf("failed to write local template output: %w", err)
		}

		// #nosec G204 -- system diff is run against controlled temp files inside a secure temp directory
		_ = sys.Runner.RunStream(
			ctx,
			stdout,
			stderr,
			nil,
			"diff",
			"--color",
			"-u",
			baseOutPath,
			localOutPath,
		)
	}

	if baseSops || localSops {
		_, _ = fmt.Fprintln(stderr, "WARNING: SOPS decryption was required but SOPS is disabled.")
	}

	return nil
}

// DiffDirCmd implements the "diff dir" subcommand.
type DiffDirCmd struct {
	Dir1        string `arg:"" help:"First pnbapp directory or raw Kubernetes manifest file to diff."`
	Dir2        string `arg:"" help:"Second pnbapp directory or raw Kubernetes manifest file to diff."`
	ImageTag    string `       help:"Docker image tag to inject when rendering a pnbapp directory."                  name:"image-tag"`
	Kubeconform bool   `       help:"Validate YAML output with kubeconform."                                         name:"kubeconform" default:"true"      negatable:""`
	DiffMode    string `       help:"Diff mode to use (diff, helm-diff)."                                            name:"diff-mode"   default:"helm-diff"              enum:"diff,helm-diff"`
	Compact     int    `       help:"Compact helm-diff output; repeat (--compact --compact, -cc) for extra compact." name:"compact"                                                            short:"c" type:"counter"`
}

// Help provides the long-form manual displayed on "pnbapp diff dir --help".
func (d *DiffDirCmd) Help() string {
	return `Description:
  Renders both inputs and diffs the results. Each input may be a pnbapp
  directory (rendered with helm template) or a raw Kubernetes manifest file
  (used verbatim); directory and file inputs can be mixed.

  --diff-mode helm-diff (default) prints one section per changed resource.
  --diff-mode diff prints a plain unified diff of the full manifests.
  --compact prints only changed resources with three lines of context and
  their YAML path. Repeat the flag (-cc) for extra compact output: only
  changed lines, and deleted objects reduced to their identity metadata.

Prerequisites:
  - helm v3 when an input is a pnbapp directory (Helm v4 is not supported)
  - helm 'secrets' plugin and sops when encrypted values are actually
    decrypted (--sops, default: enabled); both are validated together only
    when needed
  - kubeconform on PATH when --kubeconform is enabled (default: enabled)

Examples:
  # Diff two pnbapp directories
  pnbapp diff dir examples/argocd examples/argocd-staging

  # Diff two raw manifest files
  pnbapp diff dir prod/manifests.yaml staging/manifests.yaml

  # Print a plain unified diff of the full manifests
  pnbapp diff dir --diff-mode diff examples/argocd examples/argocd-staging`
}

// Run executes the directory diff.
func (d *DiffDirCmd) Run(g *Globals) error {
	if g.DryRun {
		return fmt.Errorf("--dryrun is not supported for diff subcommands")
	}

	ctx := context.Background()

	// Resolve absolute paths
	absDir1, err := filepath.Abs(d.Dir1)
	if err != nil {
		return fmt.Errorf("failed to get absolute path for %s: %w", d.Dir1, err)
	}
	absDir2, err := filepath.Abs(d.Dir2)
	if err != nil {
		return fmt.Errorf("failed to get absolute path for %s: %w", d.Dir2, err)
	}

	// Verify both exist (files are treated as raw Kubernetes manifests, see
	// renderSide)
	if _, err := os.Stat(absDir1); err != nil {
		return fmt.Errorf("path %s does not exist or is inaccessible: %w", d.Dir1, err)
	}
	if _, err := os.Stat(absDir2); err != nil {
		return fmt.Errorf("path %s does not exist or is inaccessible: %w", d.Dir2, err)
	}

	// Create a secure temp directory to hold the output files
	tmpDir, err := os.MkdirTemp("", "pnbapp-diff-*")
	if err != nil {
		return fmt.Errorf("failed to create temporary directory: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	var dir1Buf bytes.Buffer
	var dir1StderrBuf bytes.Buffer
	var dir2Buf bytes.Buffer
	var dir2StderrBuf bytes.Buffer
	var dir1Err error
	var dir2Err error

	var wg sync.WaitGroup
	wg.Add(2)

	var dir1Sops bool
	var dir2Sops bool

	// Goroutine A: Render Dir1 version
	go func() {
		defer wg.Done()
		globals1 := &Globals{
			Sops:                       g.Sops,
			KubeVersion:                g.KubeVersion,
			KubeconformCRDs:            g.KubeconformCRDs,
			KubeconformSchemaLocations: g.KubeconformSchemaLocations,
			KubeconformCache:           g.KubeconformCache,
			KubeconformCacheDir:        g.KubeconformCacheDir,
			Stdout:                     &dir1Buf,
			Stderr:                     &dir1StderrBuf,
		}
		dir1Sops, dir1Err = renderSide(globals1, absDir1, d.ImageTag, d.Kubeconform)
	}()

	// Goroutine B: Render Dir2 version
	go func() {
		defer wg.Done()
		globals2 := &Globals{
			Sops:                       g.Sops,
			KubeVersion:                g.KubeVersion,
			KubeconformCRDs:            g.KubeconformCRDs,
			KubeconformSchemaLocations: g.KubeconformSchemaLocations,
			KubeconformCache:           g.KubeconformCache,
			KubeconformCacheDir:        g.KubeconformCacheDir,
			Stdout:                     &dir2Buf,
			Stderr:                     &dir2StderrBuf,
		}
		dir2Sops, dir2Err = renderSide(globals2, absDir2, d.ImageTag, d.Kubeconform)
	}()

	wg.Wait()

	// Check parallel rendering errors
	if dir1Err != nil {
		if dir1StderrBuf.Len() > 0 {
			return fmt.Errorf(
				"failed to template directory %s: %w\n%s",
				d.Dir1,
				dir1Err,
				strings.TrimSpace(dir1StderrBuf.String()),
			)
		}
		return fmt.Errorf("failed to template directory %s: %w", d.Dir1, dir1Err)
	}
	if dir2Err != nil {
		if dir2StderrBuf.Len() > 0 {
			return fmt.Errorf(
				"failed to template directory %s: %w\n%s",
				d.Dir2,
				dir2Err,
				strings.TrimSpace(dir2StderrBuf.String()),
			)
		}
		return fmt.Errorf("failed to template directory %s: %w", d.Dir2, dir2Err)
	}

	// Execute diff based on DiffMode
	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	if d.DiffMode == "helm-diff" {
		// Use native helm-diff manifest-based comparison
		oldIndex := manifest.Parse(dir1Buf.Bytes(), "default", true)
		newIndex := manifest.Parse(dir2Buf.Bytes(), "default", true)

		options := &diff.Options{
			OutputContext: -1,
			Compact:       d.Compact,
			ShowSecrets:   false,
		}

		diff.Manifests(oldIndex, newIndex, options, stdout)
	} else {
		// Existing system diff mode (using tmpDir files)
		outPath1 := filepath.Join(tmpDir, "dir1_template_output.yaml")
		outPath2 := filepath.Join(tmpDir, "dir2_template_output.yaml")

		err = os.WriteFile(outPath1, dir1Buf.Bytes(), 0600)
		if err != nil {
			return fmt.Errorf("failed to write dir1 template output: %w", err)
		}

		err = os.WriteFile(outPath2, dir2Buf.Bytes(), 0600)
		if err != nil {
			return fmt.Errorf("failed to write dir2 template output: %w", err)
		}

		// #nosec G204 -- system diff is run against controlled temp files inside a secure temp directory
		_ = sys.Runner.RunStream(
			ctx,
			stdout,
			stderr,
			nil,
			"diff",
			"--color",
			"-u",
			outPath1,
			outPath2,
		)
	}

	if dir1Sops || dir2Sops {
		_, _ = fmt.Fprintln(stderr, "WARNING: SOPS decryption was required but SOPS is disabled.")
	}

	return nil
}

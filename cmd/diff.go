package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/panubo/pnbapp/pkg/helm"
	"github.com/panubo/pnbapp/pkg/helmdiff/diff"
	"github.com/panubo/pnbapp/pkg/helmdiff/manifest"
	"github.com/panubo/pnbapp/pkg/sys"
)

// DiffCmd holds the comparison commands.
type DiffCmd struct {
	Git DiffGitCmd `cmd:"" help:"Performs a diff compared to a specified git branch." name:"git"`
	Dir DiffDirCmd `cmd:"" help:"Performs a diff compared to another directory."      name:"dir"`
}

// Help provides the long-form manual displayed on "pnbapp diff --help".
func (c *DiffCmd) Help() string {
	return `Description:
  Compares templated outputs. Each variant renders the manifests for two
  sources and diffs the results, either as a plain unified diff or via the
  helm diff plugin (which groups the change by resource).

Subcommands:
  git   Diff the app in the current working tree against another git ref
        (default: main). Uses a temporary git worktree for the base ref.
  dir   Diff two pnbapp directories against each other.

Prerequisites:
  - helm v3 on PATH (validated at start)
  - helm 'secrets' plugin (validated at start)
  - kubeconform on PATH when --kubeconform is enabled (default: enabled)
  - helm 'diff' plugin when --diff-mode is helm-diff (default: helm-diff)
  - git (only for 'diff git'; the app directory must be inside a git repo)
  - sops on PATH when the values are encrypted and --sops is enabled
    (default: enabled)

  Note: --dryrun is not supported for the diff subcommands.

Examples:
  # Diff the current app against the main branch (helm-diff mode)
  pnbapp diff git

  # Diff without decrypting SOPS-encrypted values, so no access to the
  # secrets (e.g. SOPS/KMS credentials) is required
  pnbapp diff git --no-sops

  # Diff two directories against each other
  pnbapp diff dir examples/argocd examples/argocd-staging`
}

// DiffGitCmd implements the "diff git" subcommand.
type DiffGitCmd struct {
	Base        string `name:"base"        help:"Git ref/branch to compare against."     default:"main"`
	Path        string `                   help:"Path to the app directory."             default:"."         arg:"" optional:""`
	ImageTag    string `name:"image-tag"   help:"Docker image tag to inject."`
	Kubeconform bool   `name:"kubeconform" help:"Validate YAML output with kubeconform." default:"true"                         negatable:""`
	DiffMode    string `name:"diff-mode"   help:"Diff mode to use (diff, helm-diff)."    default:"helm-diff"                                 enum:"diff,helm-diff"`
}

// Run executes the git diff.
func (d *DiffGitCmd) Run(g *Globals) error {
	if g.DryRun {
		return fmt.Errorf("--dryrun is not supported for diff subcommands")
	}

	ctx := context.Background()

	if err := helm.VerifySecretsPlugin(ctx); err != nil {
		return err
	}

	// Resolve absolute path of d.Path
	appDir, err := filepath.Abs(d.Path)
	if err != nil {
		return fmt.Errorf("failed to get absolute path for %s: %w", d.Path, err)
	}

	// Resolve git top level
	_, err = sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("directory is not inside a git repository: %w", err)
	}

	// Resolve relative prefix from git root
	prefixOut, err := sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--show-prefix")
	if err != nil {
		return fmt.Errorf("failed to get git relative path: %w", err)
	}
	relDir := strings.TrimSpace(string(prefixOut))

	// Verify base ref exists in Git
	_, err = sys.Runner.Run(ctx, "git", "-C", appDir, "rev-parse", "--verify", d.Base)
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
			appDir,
			"worktree",
			"remove",
			"--force",
			tmpDir,
		)
		// Delete temp dir
		_ = os.RemoveAll(tmpDir)
	}()

	// Add detached worktree checking out d.Base
	_, err = sys.Runner.Run(ctx, "git", "-C", appDir, "worktree", "add", "--detach", tmpDir, d.Base)
	if err != nil {
		return fmt.Errorf("failed to create temporary git worktree for ref %s: %w", d.Base, err)
	}

	// Target app directory inside the worktree
	worktreeAppDir := filepath.Join(tmpDir, relDir)
	if _, err := os.Stat(worktreeAppDir); err != nil {
		return fmt.Errorf("directory %s does not exist on base ref %s", relDir, d.Base)
	}

	var baseBuf bytes.Buffer
	var baseStderrBuf bytes.Buffer
	var localBuf bytes.Buffer
	var localStderrBuf bytes.Buffer
	var baseErr error
	var localErr error

	var wg sync.WaitGroup
	wg.Add(2)

	var cmdBase *TemplateCmd
	var cmdLocal *TemplateCmd

	// Goroutine A: Render Base/Worktree version
	go func() {
		defer wg.Done()
		globalsBase := &Globals{
			Sops:        g.Sops,
			KubeVersion: g.KubeVersion,
			Stdout:      &baseBuf,
			Stderr:      &baseStderrBuf,
		}
		cmdBase = &TemplateCmd{
			Path:        worktreeAppDir,
			ImageTag:    d.ImageTag,
			Kubeconform: d.Kubeconform,
		}
		baseErr = cmdBase.Run(globalsBase)
	}()

	// Goroutine B: Render Local/Working directory version
	go func() {
		defer wg.Done()
		globalsLocal := &Globals{
			Sops:        g.Sops,
			KubeVersion: g.KubeVersion,
			Stdout:      &localBuf,
			Stderr:      &localStderrBuf,
		}
		cmdLocal = &TemplateCmd{
			Path:        appDir,
			ImageTag:    d.ImageTag,
			Kubeconform: d.Kubeconform,
		}
		localErr = cmdLocal.Run(globalsLocal)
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

	if cmdBase.SopsRequired || cmdLocal.SopsRequired {
		_, _ = fmt.Fprintln(stderr, "WARNING: SOPS decryption was required but SOPS is disabled.")
	}

	return nil
}

// DiffDirCmd implements the "diff dir" subcommand.
type DiffDirCmd struct {
	Dir1        string `arg:"" help:"First directory to template."`
	Dir2        string `arg:"" help:"Second directory to template."`
	ImageTag    string `       help:"Docker image tag to inject."            name:"image-tag"`
	Kubeconform bool   `       help:"Validate YAML output with kubeconform." name:"kubeconform" default:"true"      negatable:""`
	DiffMode    string `       help:"Diff mode to use (diff, helm-diff)."    name:"diff-mode"   default:"helm-diff"              enum:"diff,helm-diff"`
}

// Run executes the directory diff.
func (d *DiffDirCmd) Run(g *Globals) error {
	if g.DryRun {
		return fmt.Errorf("--dryrun is not supported for diff subcommands")
	}

	ctx := context.Background()

	if err := helm.VerifySecretsPlugin(ctx); err != nil {
		return err
	}

	// Resolve absolute paths
	absDir1, err := filepath.Abs(d.Dir1)
	if err != nil {
		return fmt.Errorf("failed to get absolute path for %s: %w", d.Dir1, err)
	}
	absDir2, err := filepath.Abs(d.Dir2)
	if err != nil {
		return fmt.Errorf("failed to get absolute path for %s: %w", d.Dir2, err)
	}

	// Verify both exist and are directories
	info1, err := os.Stat(absDir1)
	if err != nil {
		return fmt.Errorf("path %s does not exist or is inaccessible: %w", d.Dir1, err)
	}
	if !info1.IsDir() {
		return fmt.Errorf("path %s is not a directory", d.Dir1)
	}

	info2, err := os.Stat(absDir2)
	if err != nil {
		return fmt.Errorf("path %s does not exist or is inaccessible: %w", d.Dir2, err)
	}
	if !info2.IsDir() {
		return fmt.Errorf("path %s is not a directory", d.Dir2)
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

	var cmd1 *TemplateCmd
	var cmd2 *TemplateCmd

	// Goroutine A: Render Dir1 version
	go func() {
		defer wg.Done()
		globals1 := &Globals{
			Sops:        g.Sops,
			KubeVersion: g.KubeVersion,
			Stdout:      &dir1Buf,
			Stderr:      &dir1StderrBuf,
		}
		cmd1 = &TemplateCmd{
			Path:        absDir1,
			ImageTag:    d.ImageTag,
			Kubeconform: d.Kubeconform,
		}
		dir1Err = cmd1.Run(globals1)
	}()

	// Goroutine B: Render Dir2 version
	go func() {
		defer wg.Done()
		globals2 := &Globals{
			Sops:        g.Sops,
			KubeVersion: g.KubeVersion,
			Stdout:      &dir2Buf,
			Stderr:      &dir2StderrBuf,
		}
		cmd2 = &TemplateCmd{
			Path:        absDir2,
			ImageTag:    d.ImageTag,
			Kubeconform: d.Kubeconform,
		}
		dir2Err = cmd2.Run(globals2)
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

	if cmd1.SopsRequired || cmd2.SopsRequired {
		_, _ = fmt.Fprintln(stderr, "WARNING: SOPS decryption was required but SOPS is disabled.")
	}

	return nil
}

package cmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/panubo/pnbapp/pkg/bundle"
)

// ErrNoBundleTag is returned when a bundle repository contains no integer tags.
var ErrNoBundleTag = errors.New("no tag found")

// BundleCmd holds the bundle subcommands.
type BundleCmd struct {
	Push  BundlePushCmd  `cmd:"" help:"Bundle a directory of pnbapps and push to the configured OCI repo." name:"push"`
	Pull  BundlePullCmd  `cmd:"" help:"Pull the latest bundle from the configured OCI repo and apply it."  name:"pull"`
	Watch BundleWatchCmd `cmd:"" help:"Pull in a loop, watching the repo for new bundle versions."         name:"watch"`
	Info  BundleInfoCmd  `cmd:"" help:"Show bundle config and current version information."                name:"info"`
}

// BundlePushCmd implements the "bundle push" subcommand.
type BundlePushCmd struct {
	Path                    string `arg:"" help:"Path to the directory containing .pnbapp-bundle.yaml and the pnbapps to bundle."`
	ConfigPath              string `       help:"Path to the bundle config file (defaults to <path>/.pnbapp-bundle.yaml)."        name:"config"`
	ImageTag                string `       help:"Docker image tag to inject when rendering pnbapps."                              name:"image-tag"`
	Kubeconform             bool   `       help:"Validate rendered YAML with kubeconform."                                        name:"kubeconform"               default:"true" negatable:""`
	AllowUnencryptedSecrets bool   `       help:"Allow pushing a bundle containing secrets without encryption."                   name:"allow-unencrypted-secrets"`
}

// BundlePullCmd implements the "bundle pull" subcommand.
type BundlePullCmd struct {
	ConfigPath  string `help:"Path to the bundle config file (defaults to ./.pnbapp-bundle.yaml)."             name:"config"`
	Dest        string `help:"Destination directory for the bundle manifests (overrides config pull.destDir)." name:"dest"`
	VersionFile string `help:"File to write the pulled bundle version to (overrides config pull.versionFile)." name:"version-file"`
}

// BundleWatchCmd implements the "bundle watch" subcommand.
type BundleWatchCmd struct {
	ConfigPath  string `help:"Path to the bundle config file (defaults to ./.pnbapp-bundle.yaml)."             name:"config"`
	Dest        string `help:"Destination directory for the bundle manifests (overrides config pull.destDir)." name:"dest"`
	VersionFile string `help:"File to write the pulled bundle version to (overrides config pull.versionFile)." name:"version-file"`
	Interval    string `help:"Poll interval (overrides config pull.watchInterval, default 10s)."               name:"interval"`
}

// BundleInfoCmd implements the "bundle info" subcommand.
type BundleInfoCmd struct {
	ConfigPath string `help:"Path to the bundle config file (defaults to <path>/.pnbapp-bundle.yaml)." name:"config"`
	Path       string `help:"Path used to locate the bundle config file."                                            arg:"" optional:"" default:"."`
}

// defaultBundleConfigPath resolves the bundle config file location. An
// explicit --config path always wins; otherwise .pnbapp-bundle.yaml is
// looked up at the given base path.
func defaultBundleConfigPath(configPath, base string) string {
	if configPath != "" {
		return configPath
	}
	return filepath.Join(base, bundle.ConfigFileName)
}

// bundleLogf builds the progress logger used by the bundle commands.
// It honors the injected stderr writer so tests can capture it; nil falls
// back to os.Stderr.
func bundleLogf(stderr io.Writer) bundle.Logf {
	if stderr == nil {
		stderr = os.Stderr
	}
	return func(format string, args ...any) {
		_, _ = fmt.Fprintf(stderr, format+"\n", args...)
	}
}

// readBundleConfig loads and validates the bundle config from a file.
func readBundleConfig(path string) (*bundle.Config, error) {
	return bundle.ReadFile(path)
}

// pullSettings holds the resolved pull-side settings.
type pullSettings struct {
	cfg         *bundle.Config
	dest        string
	versionFile string
}

// resolvePullSettings merges pull flags (which override config) and validates
// the result.
func resolvePullSettings(
	cfg *bundle.Config,
	configPath string,
	dest, versionFile string,
) (*pullSettings, error) {
	if dest == "" {
		dest = cfg.Pull.DestDir
	}
	if dest == "" {
		return nil, fmt.Errorf(
			"dest dir is required: set pull.destDir in %s or pass --dest",
			filepath.Base(configPath),
		)
	}
	if versionFile == "" {
		versionFile = cfg.Pull.VersionFile
	}
	if versionFile == "" {
		return nil, fmt.Errorf(
			"version file is required: set pull.versionFile in %s or pass --version-file",
			filepath.Base(configPath),
		)
	}
	return &pullSettings{cfg: cfg, dest: dest, versionFile: versionFile}, nil
}

// newAppRenderer returns a Renderer that runs the in-process template
// pipeline for one pnbapp, mirroring how the diff subcommands render their
// sides. Non-verbose stderr is discarded to keep progress output clean.
func newAppRenderer(
	g *Globals,
	imageTag string,
	kubeconform bool,
) bundle.Renderer {
	return func(appDir string) ([]byte, error) {
		var outBuf bytes.Buffer
		cmd := &TemplateCmd{
			Path:        appDir,
			ImageTag:    imageTag,
			Kubeconform: kubeconform,
		}
		// NOTE: DryRun is deliberately NOT propagated to the renderer. A
		// bundle dryrun renders (and encrypts) the full bundle and writes a
		// local tarball; only the oras push is skipped. This matches the
		// bash reference, where DRYRUN is only consulted in push().
		globals := &Globals{
			Sops:        g.Sops,
			KubeVersion: g.KubeVersion,
			Verbose:     g.Verbose,
			DryRun:      false,
			Stdout:      &outBuf,
			Stderr:      os.Stderr,
		}
		if err := cmd.Run(globals); err != nil {
			return nil, err
		}
		return outBuf.Bytes(), nil
	}
}

func (c *BundlePushCmd) Run(g *Globals) error {
	ctx := context.Background()
	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	logf := bundleLogf(stderr)

	cfg, err := readBundleConfig(defaultBundleConfigPath(c.ConfigPath, c.Path))
	if err != nil {
		return err
	}

	scratch, paths, cleanup, err := bundle.Gather(
		c.Path,
		newAppRenderer(g, c.ImageTag, c.Kubeconform),
		logf,
	)
	if err != nil {
		return err
	}
	defer cleanup()

	// Security guard: refuse to push unencrypted secrets by default.
	if !cfg.EncryptionEnabled() {
		withSecrets, err := bundle.FilesWithSecrets(paths)
		if err != nil {
			return err
		}
		if len(withSecrets) > 0 && !c.AllowUnencryptedSecrets {
			return fmt.Errorf(
				"bundle contains k8s secrets but encryption is disabled (%s); "+
					"configure encryption in %s or pass --allow-unencrypted-secrets to override",
				strings.Join(withSecrets, ", "), bundle.ConfigFileName,
			)
		}
	}

	// Encrypt secrets when encryption is configured.
	if cfg.EncryptionEnabled() {
		if err := bundle.ProcessDir(
			ctx, bundle.ManifestsDir(scratch), bundle.EncryptMode, cfg.SopsArgs(), logf,
		); err != nil {
			return err
		}
	}

	// Resolve the next tag. In dryrun mode the repo may be unreachable; fall
	// back to an untagged tarball in that case.
	nextTag, err := bundle.LatestTag(ctx, cfg.Repo)
	if err != nil {
		if g.DryRun {
			_, _ = fmt.Fprintf(stderr, "WARNING: %v (dryrun: writing untagged tarball)\n", err)
			nextTag = 0
		} else {
			return fmt.Errorf("failed to list tags for %s: %w", cfg.Repo, err)
		}
	}
	nextTag++

	if g.DryRun {
		tarball, err := writeBundleTarball(nextTag, scratch)
		if err != nil {
			return err
		}
		logf(">> DRYRUN (Not) Pushing %s (tarball written to %s)", cfg.Repo, tarball)
		return nil
	}

	if err := bundle.Push(ctx, cfg.Repo, nextTag, scratch); err != nil {
		return err
	}
	logf(">> Pushing %s:%d", cfg.Repo, nextTag)
	logf(">> Done.")
	return nil
}

func (c *BundlePullCmd) Run(g *Globals) error {
	ctx := context.Background()
	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	cfg, err := readBundleConfig(defaultBundleConfigPath(c.ConfigPath, "."))
	if err != nil {
		return err
	}
	settings, err := resolvePullSettings(cfg, c.ConfigPath, c.Dest, c.VersionFile)
	if err != nil {
		return err
	}
	_, err = doPull(ctx, settings, bundleLogf(stderr))
	return err
}

func (c *BundleWatchCmd) Run(g *Globals) error {
	ctx := context.Background()
	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	logf := bundleLogf(stderr)

	cfg, err := readBundleConfig(defaultBundleConfigPath(c.ConfigPath, "."))
	if err != nil {
		return err
	}
	settings, err := resolvePullSettings(cfg, c.ConfigPath, c.Dest, c.VersionFile)
	if err != nil {
		return err
	}

	interval := c.Interval
	if interval == "" {
		interval = cfg.Pull.WatchInterval
	}
	if interval == "" {
		interval = "10s"
	}
	d, err := time.ParseDuration(interval)
	if err != nil {
		return fmt.Errorf("--interval %q is not a valid duration: %w", interval, err)
	}

	return bundle.Watch(ctx, &bundle.WatchOptions{
		Repo:     cfg.Repo,
		Interval: d,
		Pull:     func(ctx context.Context) (int, error) { return doPull(ctx, settings, logf) },
		Logf:     logf,
	})
}

// doPull performs a single pull: resolve latest tag, download, decrypt,
// write the version file, and apply to the destination.
func doPull(ctx context.Context, settings *pullSettings, logf bundle.Logf) (int, error) {
	latest, err := bundle.LatestTag(ctx, settings.cfg.Repo)
	if err != nil {
		return 0, fmt.Errorf("failed to list tags for %s: %w", settings.cfg.Repo, err)
	}
	if latest <= 0 {
		return 0, ErrNoBundleTag
	}

	scratch, cleanup, err := bundle.CreateScratch()
	if err != nil {
		return 0, err
	}
	defer cleanup()

	if err := bundle.Pull(ctx, settings.cfg.Repo, latest, scratch); err != nil {
		return 0, err
	}

	// Decrypt secrets when the bundle was encrypted.
	if settings.cfg.EncryptionEnabled() {
		if err := bundle.ProcessDir(
			ctx, bundle.ManifestsDir(scratch), bundle.DecryptMode, settings.cfg.SopsArgs(), logf,
		); err != nil {
			return 0, err
		}
	}

	// #nosec G306 -- version file holds a single integer tag
	if err := os.WriteFile(
		settings.versionFile,
		[]byte(fmt.Sprintf("%d\n", latest)),
		0o600,
	); err != nil {
		return 0, fmt.Errorf("failed to write version file %s: %w", settings.versionFile, err)
	}

	if err := bundle.Apply(bundle.ManifestsDir(scratch), settings.dest, logf); err != nil {
		return 0, err
	}
	logf(">> Pull complete (tag %d, applied to %s)", latest, settings.dest)
	logf(">> Done.")
	return latest, nil
}

func (c *BundleInfoCmd) Run(g *Globals) error {
	ctx := context.Background()

	configPath := defaultBundleConfigPath(c.ConfigPath, c.Path)
	cfg, err := readBundleConfig(configPath)
	if err != nil {
		return err
	}

	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	warn := func(format string, args ...any) {
		_, _ = fmt.Fprintf(os.Stderr, "WARNING: "+format+"\n", args...)
	}

	if !bundle.TagToolingAvailable() {
		warn("neither crane nor skopeo found on PATH; latest tag cannot be resolved")
	}

	latestStr := "unknown"
	if n, err := bundle.LatestTag(ctx, cfg.Repo); err == nil {
		latestStr = fmt.Sprintf("%d", n)
	}

	currentStr := ""
	if cfg.Pull.VersionFile != "" {
		// #nosec G304 -- version file path comes from the bundle config
		if data, err := os.ReadFile(cfg.Pull.VersionFile); err == nil {
			currentStr = strings.TrimSpace(string(data))
		} else {
			warn("version file %s is set but does not exist", cfg.Pull.VersionFile)
		}
	}

	destStr := cfg.Pull.DestDir
	if destStr != "" {
		if info, err := os.Stat(destStr); err != nil || !info.IsDir() {
			warn("dest dir %s is set but does not exist or is not a directory", destStr)
		}
	}

	printRow(stdout, "Config file", configPath)
	printRow(stdout, "Repo", cfg.Repo)
	printRow(stdout, "Latest tag/version", latestStr)
	printRow(stdout, "Current version", currentStr)
	printRow(stdout, "Manifests dir", destStr)
	printRow(stdout, "Encryption", fmt.Sprintf("%v", cfg.EncryptionEnabled()))
	return nil
}

func printRow(w io.Writer, key, value string) {
	_, _ = fmt.Fprintf(w, "%-20s %s\n", key+":", value)
}

// writeBundleTarball writes a gzipped tar of the scratch dir to the current
// working directory. With tag > 0 the file is named manifests-<tag>.tar.gz,
// matching the bash reference; otherwise it is manifests.tar.gz.
func writeBundleTarball(tag int, scratch string) (string, error) {
	name := "manifests.tar.gz"
	if tag > 0 {
		name = fmt.Sprintf("manifests-%d.tar.gz", tag)
	}
	// #nosec G304 -- tarball name is derived from the integer tag
	file, err := os.Create(name)
	if err != nil {
		return "", fmt.Errorf("failed to create tarball: %w", err)
	}
	defer func() { _ = file.Close() }()

	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	walkErr := filepath.WalkDir(scratch, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(scratch, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		header := &tar.Header{
			Name:    filepath.ToSlash(rel),
			Mode:    0o600,
			Size:    info.Size(),
			ModTime: info.ModTime(),
		}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		// #nosec G304,G122 -- path is inside the freshly-created scratch dir
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		_, err = io.Copy(tw, in)
		return err
	})
	if walkErr != nil {
		return "", fmt.Errorf("failed to write tarball: %w", walkErr)
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}
	return name, nil
}

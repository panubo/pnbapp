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
	"strconv"
	"strings"
	"time"

	"github.com/panubo/pnbapp/pkg/bundle"
)

// ErrNoBundleTag is returned when a bundle repository contains no integer tags.
var ErrNoBundleTag = errors.New("no tag found")

// BundleCmd holds the bundle subcommands.
type BundleCmd struct {
	Info  BundleInfoCmd  `cmd:"" help:"Show bundle config and current version information."                name:"info"`
	Pull  BundlePullCmd  `cmd:"" help:"Pull the latest bundle from the configured OCI repo and apply it."  name:"pull"`
	Push  BundlePushCmd  `cmd:"" help:"Bundle a directory of pnbapps and push to the configured OCI repo." name:"push"`
	Watch BundleWatchCmd `cmd:"" help:"Pull in a loop, watching the repo for new bundle versions."         name:"watch"`
}

// Help provides the long-form manual displayed on "pnbapp bundle --help".
func (c *BundleCmd) Help() string {
	return `Description:
  The bundle subsystem packages a directory of pnbapps (plus any raw
  first-level Kubernetes manifests) into an OCI artifact that can be pushed
  to a registry, then pulled and applied on an appliance. Embedded secrets
  can be encrypted with SOPS. Bundles are tagged with auto-incrementing
  integer tags: on push, the highest existing integer tag is found
  (ignoring non-integer tags such as v1.0 or latest) and incremented by one.

  The bundle subcommands additionally require oras on PATH (validated
  lazily); sops and the helm 'secrets' plugin are required together when
  encryption is configured and validated only when SOPS processing is needed.

Subcommands:
  info    Show the bundle config, latest remote tag, and current applied
          version.
  pull    Pull the latest bundle, write its version to the version file, and
          copy the manifests to the destination directory.
  push    Render the pnbapps under a directory and push the result as a new
          bundle tag to the configured OCI repo.
  watch   Like pull, but in a loop, polling the repo for new bundle versions.

Config file (.pnbapp-bundle.yaml):
  # The OCI repo that bundles are pushed to and pulled from (required).
  repo: ghcr.io/example/org/appliance-bundles

  # Optional SOPS encryption for embedded secrets. When this whole block is
  # absent the bundle is pushed unencrypted; pushing a bundle containing
  # kind: Secret without encryption is an error unless --allow-unencrypted-secrets
  # is passed to push.
  encryption:
    sops:
      kms_key: "aws:us-east-1:123456789012:key/01234567-89ab-cdef-0123-456789abcdef"
      age_keys:
        - "age1qqq599fqc3z6p56zr7p6vmd89wqtg8z3zr3w2q9wvmd89wqtg8z3zr3w2q9wv"
      encryption_context: "environment=prod"

  # Pull-side defaults; CLI flags override these values.
  pull:
    destDir: /opt/pnbapps/bundle
    versionFile: /opt/pnbapps/bundle-version.txt
    watchInterval: 60s` +
		`

Examples:
  # Create a new bundle from the apps in ./bundle-src and push it
  pnbapp bundle push ./bundle-src

  # Pull and apply the latest bundle to a custom destination
  pnbapp bundle pull --dest /opt/pnbapps/bundle --version-file /opt/pnbapps/bundle-version.txt

  # Continuously watch the repo and apply new bundles (poll every 30s)
  pnbapp bundle watch --interval 30s

  # Inspect the current bundle configuration and versions
  pnbapp bundle info ./bundle-src`
}

// BundlePushCmd implements the "bundle push" subcommand.
type BundlePushCmd struct {
	Path                    string `arg:"" help:"Path to the directory containing .pnbapp-bundle.yaml and the pnbapps to bundle."`
	ConfigPath              string `       help:"Path to the bundle config file (defaults to <path>/.pnbapp-bundle.yaml)."        name:"config"`
	Kubeconform             bool   `       help:"Validate rendered YAML with kubeconform."                                        name:"kubeconform"               default:"true" negatable:""`
	AllowUnencryptedSecrets bool   `       help:"Allow pushing a bundle containing secrets without encryption."                   name:"allow-unencrypted-secrets"`
}

// Help provides the long-form manual displayed on "pnbapp bundle push --help".
func (c *BundlePushCmd) Help() string {
	return `Description:
  Bundles the pnbapps and raw manifests under <path> into an OCI artifact
  and pushes it to the repo in .pnbapp-bundle.yaml. Each first-level
  subdirectory containing a config.yaml or config.sh is rendered through
  the template pipeline (SOPS values, extrasDir, namespace injection, and
  kubeconform validation); each first-level *.yaml/*.yml file is copied
  verbatim. When encryption.sops is configured, kind: Secret documents are
  encrypted with SOPS.

  Bundles use auto-incrementing integer tags: the highest existing integer
  tag is found and incremented by one. With --dryrun the full render and
  encryption pipeline runs and a local manifests-<tag>.tar.gz is written
  instead of pushing.

Prerequisites:
  - oras on PATH to access the OCI repo
  - helm v3 for the template pipeline (Helm v4 is not supported)
  - kubeconform on PATH when --kubeconform is enabled (default: enabled)
  - sops and the helm 'secrets' plugin on PATH when encryption is configured
    (both are validated together only when SOPS processing is needed)

Examples:
  # Bundle and push the apps under ./bundle-src
  pnbapp bundle push ./bundle-src

  # Render, encrypt, and write a local tarball without pushing
  pnbapp bundle push ./bundle-src --dryrun`
}

// BundlePullCmd implements the "bundle pull" subcommand.
type BundlePullCmd struct {
	ConfigPath  string `help:"Path to the bundle config file (defaults to ./.pnbapp-bundle.yaml)."             name:"config"`
	Dest        string `help:"Destination directory for the bundle manifests (overrides config pull.destDir)." name:"dest"`
	VersionFile string `help:"File to write the pulled bundle version to (overrides config pull.versionFile)." name:"version-file"`
}

// Help provides the long-form manual displayed on "pnbapp bundle pull --help".
func (c *BundlePullCmd) Help() string {
	return `Description:
  Pulls the latest bundle (the highest integer tag) from the configured OCI
  repo, decrypts any encrypted Secret documents, writes the tag to the
  version file, and copies the manifests into the destination directory.
  Files present in the previously applied bundle but absent from the new one
  are truncated to zero bytes, and the applied file list is recorded in
  <dest>/pnbapp-bundle-list.txt.

Prerequisites:
  - oras on PATH to access the OCI repo
  - sops and the helm 'secrets' plugin on PATH when the bundle is encrypted
    (both are validated together only when SOPS processing is needed)
  - a destination directory and version file, from the config or --dest and
    --version-file

Examples:
  # Pull and apply the latest bundle
  pnbapp bundle pull

  # Apply to a custom destination and version file
  pnbapp bundle pull --dest /opt/pnbapps/bundle --version-file /opt/pnbapps/bundle-version.txt`
}

// BundleWatchCmd implements the "bundle watch" subcommand.
type BundleWatchCmd struct {
	ConfigPath  string `help:"Path to the bundle config file (defaults to ./.pnbapp-bundle.yaml)."             name:"config"`
	Dest        string `help:"Destination directory for the bundle manifests (overrides config pull.destDir)." name:"dest"`
	VersionFile string `help:"File to write the pulled bundle version to (overrides config pull.versionFile)." name:"version-file"`
	Interval    string `help:"Poll interval (overrides config pull.watchInterval, default 60s)."               name:"interval"`
}

// Help provides the long-form manual displayed on "pnbapp bundle watch --help".
func (c *BundleWatchCmd) Help() string {
	return `Description:
  Polls the configured OCI repo and pulls whenever a newer integer tag
  appears. At startup it pulls once unless the version file already records
  the latest published tag, so restarting on an already-current appliance
  keeps the current manifests. Pull failures are logged and retried on the
  next interval.

Prerequisites:
  - oras on PATH to access the OCI repo
  - sops and the helm 'secrets' plugin on PATH when the bundle is encrypted
    (both are validated together only when SOPS processing is needed)
  - a destination directory and version file, from the config or --dest and
    --version-file

Examples:
  # Watch the repo, polling every 60s (default)
  pnbapp bundle watch

  # Poll every 30 seconds
  pnbapp bundle watch --interval 30s`
}

// BundleInfoCmd implements the "bundle info" subcommand.
type BundleInfoCmd struct {
	ConfigPath string `help:"Path to the bundle config file (defaults to <path>/.pnbapp-bundle.yaml)." name:"config"`
	Path       string `help:"Path used to locate the bundle config file."                                            arg:"" optional:"" default:"."`
}

// Help provides the long-form manual displayed on "pnbapp bundle info --help".
func (c *BundleInfoCmd) Help() string {
	return `Description:
  Prints the bundle config file path, repo, latest remote tag, current
  version recorded in the version file, destination directory, and whether
  encryption is configured. Missing paths are reported as warnings on stderr.

Prerequisites:
  - oras on PATH to resolve the latest remote tag

Examples:
  # Show status for the config in the current directory
  pnbapp bundle info

  # Show status for a bundle source directory
  pnbapp bundle info ./bundle-src`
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

// watchTimeLayout is the timestamp format prepended to every line of
// `bundle watch` output.
const watchTimeLayout = "2006-01-02 15:04:05"

// timestamped wraps a bundle logger, prefixing every line with the current
// time in brackets. Used by `bundle watch`, which runs for a long time, so
// each line can be located in logs.
func timestamped(logf bundle.Logf) bundle.Logf {
	return func(format string, args ...any) {
		logf("["+time.Now().Format(watchTimeLayout)+"] "+format, args...)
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
	kubeconform bool,
) bundle.Renderer {
	return func(appDir string) ([]byte, error) {
		var outBuf bytes.Buffer
		cmd := &TemplateCmd{
			Path:        appDir,
			Kubeconform: kubeconform,
		}
		// NOTE: DryRun is deliberately NOT propagated to the renderer. A
		// bundle dryrun renders (and encrypts) the full bundle and writes a
		// local tarball; only the oras push is skipped. This matches the
		// bash reference, where DRYRUN is only consulted in push().
		globals := &Globals{
			Sops:                       g.Sops,
			KubeVersion:                g.KubeVersion,
			KubeconformCRDs:            g.KubeconformCRDs,
			KubeconformSchemaLocations: g.KubeconformSchemaLocations,
			KubeconformCache:           g.KubeconformCache,
			KubeconformCacheDir:        g.KubeconformCacheDir,
			Verbose:                    g.Verbose,
			DryRun:                     false,
			Stdout:                     &outBuf,
			Stderr:                     os.Stderr,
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

	// Access check up front: listing tags verifies we can reach the repo
	// (denied access fails here instead of after an expensive render).
	// In dryrun mode the repo may be unreachable; fall back to an untagged
	// tarball in that case.
	latest := 0
	if !bundle.TagToolingAvailable() {
		if g.DryRun {
			_, _ = fmt.Fprintf(
				stderr,
				"WARNING: oras not found on PATH; assuming empty repo (dryrun: writing untagged tarball)\n",
			)
		} else {
			return fmt.Errorf(
				"oras not found on PATH; required to access the OCI repo %s",
				cfg.Repo,
			)
		}
	} else {
		n, err := bundle.LatestTag(ctx, cfg.Repo)
		if err != nil {
			if g.DryRun {
				_, _ = fmt.Fprintf(stderr, "WARNING: %v (dryrun: writing untagged tarball)\n", err)
			} else {
				return fmt.Errorf(
					"cannot access OCI repo %s (access denied or unreachable?): %w",
					cfg.Repo,
					err,
				)
			}
		}
		latest = n
	}
	nextTag := latest + 1

	scratch, paths, cleanup, err := bundle.Gather(
		c.Path,
		newAppRenderer(g, c.Kubeconform),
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
		if err := verifySopsDeps(ctx, true); err != nil {
			return err
		}
		if err := bundle.ProcessDir(
			ctx, bundle.ManifestsDir(scratch), bundle.EncryptMode, cfg.SopsArgs(), logf,
		); err != nil {
			return err
		}
	}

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
	logf := timestamped(bundleLogf(stderr))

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
		interval = "60s"
	}
	d, err := time.ParseDuration(interval)
	if err != nil {
		return fmt.Errorf("--interval %q is not a valid duration: %w", interval, err)
	}

	initialVersion, _ := readVersionFile(settings.versionFile)

	return bundle.Watch(ctx, &bundle.WatchOptions{
		Repo:           cfg.Repo,
		Interval:       d,
		InitialVersion: initialVersion,
		Pull:           func(ctx context.Context) (int, error) { return doPull(ctx, settings, logf) },
		Logf:           logf,
	})
}

// readVersionFile returns the tag recorded in the version file. It returns
// the read error when the file cannot be read, and 0 without an error when
// the file holds no single integer (callers treat that as "no version
// recorded"; watch will simply perform an initial pull in that case).
func readVersionFile(path string) (int, error) {
	// #nosec G304 -- version file path comes from the bundle config
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, nil
	}
	return n, nil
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
		if err := verifySopsDeps(ctx, true); err != nil {
			return 0, err
		}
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
	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	warn := func(format string, args ...any) {
		_, _ = fmt.Fprintf(stderr, "WARNING: "+format+"\n", args...)
	}

	latestStr := "unknown"
	if bundle.TagToolingAvailable() {
		// Listing tags doubles as an access check: denied access (401/403
		// etc.) or an unreachable repo is an error, not "unknown".
		n, err := bundle.LatestTag(ctx, cfg.Repo)
		if err != nil {
			return fmt.Errorf(
				"cannot access OCI repo %s (access denied or unreachable?): %w",
				cfg.Repo,
				err,
			)
		}
		latestStr = fmt.Sprintf("%d", n)
	} else {
		warn("oras not found on PATH; latest tag cannot be resolved")
	}

	currentStr := ""
	if cfg.Pull.VersionFile != "" {
		if n, err := readVersionFile(cfg.Pull.VersionFile); err != nil {
			warn("version file %s is set but does not exist", cfg.Pull.VersionFile)
		} else if n > 0 {
			currentStr = fmt.Sprintf("%d", n)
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

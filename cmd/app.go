package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/panubo/pnbapp/pkg/app"
	"github.com/panubo/pnbapp/pkg/chart"
	"github.com/panubo/pnbapp/pkg/helm"
	"github.com/panubo/pnbapp/pkg/sys"
)

// AppCmd holds commands that inspect a single pnbapp.
type AppCmd struct {
	Chart  AppChartCmd  `cmd:"" help:"Print the Chart.yaml of a pnbapp's resolved chart."                     name:"chart"`
	Images AppImagesCmd `cmd:"" help:"List all container images used by a pnbapp and where they are defined." name:"images"`
}

// Help provides the long-form manual displayed on "pnbapp app --help".
func (c *AppCmd) Help() string {
	return `Description:
  The app command group contains commands that inspect a single pnbapp.
  Each command takes the path to a pnbapp directory containing config.yaml
  or config.sh (default: the current directory) and resolves the chart
  configured by that app. Using legacy config.sh emits a deprecation
  warning: support for config.sh will be dropped in a future release.

Subcommands:
  chart   Print the chart's original Chart.yaml. Local charts are read from
          disk; remote charts are downloaded with helm pull and the
          top-level Chart.yaml is extracted verbatim.
  images  List the container images used by the app, including images
          declared in the chart's Chart.yaml artifacthub.io/images
          annotation and images found in the rendered templates.

Examples:
  # Print the chart's original Chart.yaml for an app
  pnbapp app chart apps/prod/myapp

  # List all container images used by an app and where they are defined
  pnbapp app images apps/prod/myapp`
}

// AppChartCmd implements the "app chart" subcommand.
type AppChartCmd struct {
	Path string `arg:"" optional:"" default:"." help:"Path to the pnbapp directory containing config.yaml or config.sh."`
}

// Help provides the long-form manual displayed on "pnbapp app chart --help".
func (c *AppChartCmd) Help() string {
	return `Description:
  Resolves the chart configured by the app's config.yaml or legacy config.sh
  and prints the chart's original Chart.yaml verbatim to stdout. The file is
  not parsed, reformatted, or validated, so its content (including comments,
  ordering, and whitespace) is preserved exactly. Using config.sh emits a
  deprecation warning: support for config.sh will be dropped in a future
  release.

  Local charts (no repoURL) are read directly from the repository's charts/
  directory. Remote charts (HTTP(S) or OCI) are downloaded with helm pull and
  the top-level Chart.yaml is extracted verbatim from the chart archive.

Prerequisites:
  - none for local charts.
  - helm v3 on PATH for remote charts (Helm v4 is not supported).

Examples:
  # Print the Chart.yaml of the chart configured by the app in this directory
  pnbapp app chart

  # Print the Chart.yaml of a specific app
  pnbapp app chart apps/prod/myapp

  # Save the original Chart.yaml elsewhere
  pnbapp app chart apps/prod/myapp > /tmp/Chart.yaml`
}

// Run executes the "app chart" subcommand.
func (c *AppChartCmd) Run(g *Globals) error {
	ctx := context.Background()

	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	cfg, err := readAppConfig(c.Path, stderr)
	if err != nil {
		return err
	}
	src, err := cfg.resolveChartSource(ctx)
	if err != nil {
		return fmt.Errorf("failed to resolve chart source: %w", err)
	}

	data, err := src.ReadChartYAML(ctx)
	if err != nil {
		return err
	}
	if _, err := stdout.Write(data); err != nil {
		return fmt.Errorf("failed to write Chart.yaml: %w", err)
	}
	return nil
}

// AppImagesCmd implements the "app images" subcommand.
type AppImagesCmd struct {
	Path string `arg:"" optional:"" default:"." help:"Path to the pnbapp directory containing config.yaml or config.sh."`
}

// Help provides the long-form manual displayed on "pnbapp app images --help".
func (c *AppImagesCmd) Help() string {
	return `Description:
  Prints a table of the container images used by an app and where each image
  is defined. The app's configured chart is resolved from config.yaml or
  legacy config.sh and rendered with helm template using the app's values
  files and Helm options. Using config.sh emits a deprecation warning:
  support for config.sh will be dropped in a future release. Images are
  collected from two sources:

    1. The chart's Chart.yaml artifacthub.io/images annotation.
    2. The rendered output: every YAML document is walked recursively looking
       for "image: <string>".

  The table has two columns: IMAGE and SOURCE. SOURCE names the Chart.yaml
  annotation entry or the rendered Kubernetes resource (kind/name) where the
  image reference was found.

Prerequisites:
  - helm v3 on PATH (validated at start; Helm v4 is not supported)
  - helm 'secrets' plugin when encrypted values are used and --sops is enabled

Examples:
  # List images used by the app in the current directory
  pnbapp app images

  # List images for a specific app
  pnbapp app images apps/prod/myapp`
}

// Run executes the "app images" subcommand.
func (c *AppImagesCmd) Run(g *Globals) error {
	ctx := context.Background()

	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	cfg, err := readAppConfig(c.Path, stderr)
	if err != nil {
		return err
	}
	src, err := cfg.resolveChartSource(ctx)
	if err != nil {
		return fmt.Errorf("failed to resolve chart source: %w", err)
	}

	chartYAML, err := src.ReadChartYAML(ctx)
	if err != nil {
		return err
	}
	annotationImages, err := chart.AnnotationImagesFromYAML(chartYAML)
	if err != nil {
		return err
	}

	if err := helm.VerifyVersion(ctx); err != nil {
		return err
	}

	args, tempFiles, err := cfg.buildTemplateArgs(ctx, g)
	if err != nil {
		return fmt.Errorf("failed to build helm template arguments: %w", err)
	}
	defer func() {
		for _, path := range tempFiles {
			_ = os.Remove(path)
		}
	}()

	if g.DryRun {
		_, _ = fmt.Fprintf(stderr, "+ [Dryrun] helm %s\n", strings.Join(args, " "))
		return nil
	}

	rendered, err := sys.Runner.Run(ctx, "helm", args...)
	if err != nil {
		return fmt.Errorf("helm template failed: %w", err)
	}

	renderedImages, err := chart.ImagesFromManifests(rendered)
	if err != nil {
		return err
	}

	images := uniqueImageUses(append(annotationImages, renderedImages...))
	return writeImageTable(stdout, images)
}

// appConfig holds either a modern config.yaml or a legacy config.sh for an
// app. Exactly one of Modern and Legacy is set.
type appConfig struct {
	Dir    string
	Modern *app.Config
	Legacy *app.LegacyConfig
}

func (c appConfig) resolveChartSource(ctx context.Context) (helm.ChartSource, error) {
	if c.Legacy != nil {
		return helm.ResolveLegacyChartSource(ctx, c.Dir, c.Legacy)
	}
	return helm.ResolveChartSource(ctx, c.Dir, c.Modern)
}

func (c appConfig) buildTemplateArgs(
	ctx context.Context,
	g *Globals,
) ([]string, []string, error) {
	if c.Legacy != nil {
		args, tempFiles, _, err := helm.BuildLegacyTemplateArgs(
			ctx, c.Dir, c.Legacy, g.KubeVersion, g.Sops,
		)
		return args, tempFiles, err
	}

	args, tempFiles, _, err := helm.BuildTemplateArgs(
		ctx, c.Dir, c.Modern, g.KubeVersion, g.Sops,
	)
	return args, tempFiles, err
}

// readAppConfig resolves a pnbapp directory and reads its config.yaml or
// config.sh. The directory and config file discovery is shared with the
// template command. Using config.sh emits a deprecation warning because only
// the app subcommands warn at present.
func readAppConfig(targetPath string, stderr io.Writer) (appConfig, error) {
	resolved, err := resolvePnbappPath(targetPath)
	if err != nil {
		return appConfig{}, err
	}

	if resolved.YAMLPath != "" {
		cfg, err := app.ReadFile(resolved.YAMLPath)
		if err != nil {
			return appConfig{}, fmt.Errorf("invalid config file format: %w", err)
		}
		if err := cfg.Validate(); err != nil {
			return appConfig{}, fmt.Errorf("config validation failed: %w", err)
		}
		return appConfig{Dir: resolved.Dir, Modern: cfg}, nil
	}

	_, _ = fmt.Fprintln(
		stderr,
		"WARNING: Using legacy config.sh. Support for config.sh will be dropped in a future release; migrate to config.yaml.",
	)
	legacyCfg, err := app.ParseLegacyConfigFile(resolved.ShellPath)
	if err != nil {
		return appConfig{}, fmt.Errorf("failed to parse legacy config: %w", err)
	}
	return appConfig{Dir: resolved.Dir, Legacy: legacyCfg}, nil
}

func uniqueImageUses(images []chart.ImageUse) []chart.ImageUse {
	type key struct {
		image  string
		source string
	}

	seen := make(map[key]bool, len(images))
	unique := make([]chart.ImageUse, 0, len(images))
	for _, image := range images {
		k := key{image: image.Image, source: image.Source}
		if seen[k] {
			continue
		}
		seen[k] = true
		unique = append(unique, image)
	}
	return unique
}

func writeImageTable(w io.Writer, images []chart.ImageUse) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "IMAGE\tSOURCE"); err != nil {
		return err
	}
	for _, image := range images {
		if _, err := fmt.Fprintf(tw, "%s\t%s\n", image.Image, image.Source); err != nil {
			return err
		}
	}
	return tw.Flush()
}

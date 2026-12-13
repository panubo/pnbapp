package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/filter"
	"github.com/panubo/pnbapp/pkg/helm"
)

// Chart mode ("pnbapp template chart PATH -- [HELM ARGS...]")
//
// Runs `helm template` directly against a Helm chart path, without a pnbapp
// config.yaml or config.sh. This is intended for chart development: rendered
// manifests go to stdout (safe to pipe, e.g. into `kubectl apply -f -`), all
// diagnostics go to stderr, and pnbapp's colourized output, manifest
// filtering, and kubeconform validation are available via the same flags the
// main template command uses.
//
// Routing: TemplateCmd.Run detects the "chart" keyword as the Path positional
// and dispatches to runChartMode. The chart path is the first Rest positional;
// any further arguments must follow the `--` separator and are passed through
// verbatim to helm (captured in Globals.Passthrough by main before kong
// parses, since kong v1.16 does not treat `--` as end-of-flags).

// runChartMode executes the "template chart" submode. Requires c.Path ==
// "chart" and c.Rest[0] to be the chart path; g.Passthrough carries the
// arguments after the `--` separator.
func (c *TemplateCmd) runChartMode(g *Globals) error {
	ctx := context.Background()

	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	if len(c.Rest) < 1 {
		return fmt.Errorf(
			"chart path required: pnbapp template chart PATH [-- HELM ARGS...]\n  (if you have a pnbapp directory named 'chart', use './chart' instead)",
		)
	}
	if len(c.Rest) > 1 {
		return fmt.Errorf(
			"unexpected argument(s) after the chart path: %s. Additional arguments must follow the -- separator (e.g. pnbapp template chart PATH -- -f values.yaml)",
			strings.Join(c.Rest[1:], " "),
		)
	}
	chartPath := c.Rest[0]

	// Verify target directory exists and is a chart
	info, err := os.Stat(chartPath)
	if err != nil {
		return fmt.Errorf("failed to access path %s: %w", chartPath, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("path %s is not a directory", chartPath)
	}
	if _, err := os.Stat(filepath.Join(chartPath, "Chart.yaml")); err != nil {
		return fmt.Errorf(
			"path %s does not appear to be a Helm chart (no Chart.yaml found)",
			chartPath,
		)
	}

	// Parse filter flags up front so invalid constraint syntax fails fast,
	// before any helm invocation.
	var filterGroups [][]filter.Constraint
	if len(c.Filter) > 0 {
		filterGroups, err = filter.ParseFilters(c.Filter)
		if err != nil {
			return err
		}
	}

	// --image-tag is meaningless in chart mode (no config with x-image-tag-path)
	if c.ImageTag != "" {
		_, _ = fmt.Fprintln(
			stderr,
			"WARNING: --image-tag has no effect in chart mode; pass --set after -- instead.",
		)
	}

	// Verify helm version
	if err := helm.VerifyVersion(ctx); err != nil {
		return err
	}

	absPath, err := filepath.Abs(chartPath)
	if err != nil {
		return fmt.Errorf("failed to get absolute path for %s: %w", chartPath, err)
	}

	// Build helm arguments. Release name defaults to the chart directory base
	// name (overridable by the user via --name after --).
	args := []string{
		"template",
		"--skip-tests",
		"--devel",
	}
	if g.KubeVersion != "" {
		args = append(args, "--kube-version", g.KubeVersion)
	}
	for _, api := range helm.DefaultAPIVersions {
		args = append(args, "--api-versions", api)
	}
	args = append(args, filepath.Base(absPath), absPath)

	if c.Debug {
		args = append(args, "--debug")
	}

	// User-supplied helm arguments (everything after --) are appended last so
	// they can override the defaults above.
	args = append(args, g.Passthrough...)

	if g.DryRun {
		_, _ = fmt.Fprintf(stderr, "+ [Dryrun] helm %s\n", strings.Join(args, " "))
		return nil
	}

	// Chart mode does not add SOPS handling itself, but a user-supplied
	// secrets:// values file still requires helm-secrets and sops.
	if err := verifySopsDeps(ctx, argsNeedSops(args)); err != nil {
		return err
	}

	colorEnabled := isColorEnabled(c.Colour, stdout)
	return executeAndProcessTemplate(
		ctx, stdout, stderr, args,
		filterGroups, g.kubeconformOptions(c.Kubeconform), colorEnabled,
	)
}

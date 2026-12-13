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
	"strings"

	"github.com/alecthomas/chroma/v3/formatters"
	"github.com/alecthomas/chroma/v3/lexers"
	"github.com/alecthomas/chroma/v3/styles"
	"github.com/panubo/pnbapp/pkg/app"
	"github.com/panubo/pnbapp/pkg/filter"
	"github.com/panubo/pnbapp/pkg/helm"
	"github.com/panubo/pnbapp/pkg/sops"
	"github.com/panubo/pnbapp/pkg/sys"
	"golang.org/x/term"
)

// NOTE TO DEVELOPERS:
// When implementing commands like "template" that output raw data (e.g. Kubernetes manifests) to stdout,
// any debug, trace, or verbose logging must be printed strictly to os.Stderr.
// This is critical because users commonly pipe the stdout of these commands directly to other tools
// (e.g., `pnbapp template apps/prod/mychart | kubectl apply -f -`), and any stdout contamination will break parsing.

// ErrImageTagRequired is returned when an image tag path is configured but no
// --image-tag value was supplied.
var ErrImageTagRequired = errors.New("--image-tag is required")

// TemplateCmd implements the template subcommand.
type TemplateCmd struct {
	Path        string `arg:"" optional:"" default:"."    help:"Path to the pnbapp directory containing config.yaml or config.sh."`
	ImageTag    string `                                  help:"Docker image tag to inject. Requires x-image-tag-path (or legacy IMAGE_TAG_PATH) in the config; use it with pnbapp install, while ArgoCD manages image tags itself." name:"image-tag"`
	Colour      *bool  `                                  help:"Enable or disable colorized output."                                                                                                                                                    negatable:""`
	Color       *bool  `                                  help:"Enable or disable colorized output (alias)."                                                                                                                                            negatable:""`
	Debug       bool   `                                  help:"Enable debug output for helm template."                                                                                                                              name:"debug"`
	Kubeconform bool   `                   default:"true" help:"Validate YAML output with kubeconform."                                                                                                                              name:"kubeconform" negatable:""`
	// CreateNamespace is a tri-state override of config.yaml: nil defers to the
	// config, --create-namespace forces creation on, --no-create-namespace forces
	// it off. NOTE: never set a `default` on this pointer field! It is a *bool
	// precisely so "unset" stays distinguishable from an explicit value; a
	// default would make the flag always non-nil and silently override the
	// config's `createNamespace: false`.
	CreateNamespace *bool    `help:"Force namespace creation on or off, overriding createNamespace in config.yaml. Default: defer to config.yaml (which defaults to true)."                                                                          name:"create-namespace" negatable:""`
	SopsRequired    bool     `                                                                                                                                                                                                                                                            kong:"-"`
	Filter          []string `help:"Filter rendered manifests (repeatable: comma-separated constraints within one flag are AND, multiple flags are OR). Constraints: kind=<value>, name=<value>, label:<key>[=<value>], annotation:<key>[=<value>]." name:"filter"                                 sep:"none"`
	Rest            []string `help:"Chart path for 'chart' mode; any further arguments must follow the -- separator."                                                                                                                                name:"args"                                              arg:"" optional:""`
}

// Help provides the long-form manual displayed on "pnbapp template --help".
func (c *TemplateCmd) Help() string {
	return `Description:
  Performs a helm template on a pnbapp directory (containing a config.yaml
  or a legacy config.sh) and prints the rendered Kubernetes manifests to
  stdout. Debug/verbose output goes to stderr so the manifest stream stays
  clean for piping (e.g. into kubectl apply -f -). Output can be validated
  with kubeconform, SOPS-encrypted values can be decrypted, and a filtered
  subset of the manifests can be rendered with --filter.

  Note on --image-tag: this legacy option injects a Docker image tag at the
  path configured by x-image-tag-path (IMAGE_TAG_PATH in a legacy config.sh).
  Use it together with pnbapp install; ArgoCD manages image tags itself. The
  flag is required when x-image-tag-path is configured.

  Note on --[no-]create-namespace: namespace creation is controlled by the
  config.yaml createNamespace key (absent or true enables it, matching the
  ArgoCD CreateNamespace=true sync option default). --no-create-namespace
  suppresses the generated Namespace object without editing config.yaml, and
  --create-namespace forces it on. When neither is given, the config decides.
  For pnbapp install, use install's own --[no-]create-namespace flag.

Prerequisites:
  - helm v3 on PATH (validated at start; Helm v4 is not supported)
  - helm 'secrets' plugin and sops on PATH when encrypted values or extras
    are actually decrypted (--sops, default: enabled); both are validated
    together only when needed
  - kubeconform on PATH when --kubeconform is enabled (default: enabled)

Examples:
  # Render the pnbapp in the current directory
  pnbapp template

  # AND form: a single --filter flag combines its constraints with commas
  # (Deployments that also carry the label tier=backend)
  pnbapp template examples/argocd --filter kind=deployment,label:tier=backend

  # OR form: repeat --filter to add alternative constraint groups
  # (all Deployments OR all Services)
  pnbapp template examples/argocd --filter kind=deployment --filter kind=service

  # Render only Service manifests and apply them directly
  pnbapp template examples/argocd --filter kind=service | kubectl apply -f -

  # Render without the generated Namespace object (the config leaves
  # createNamespace at its default of true; this override needs no edit)
  pnbapp template examples/argocd --no-create-namespace | kubectl apply -f -

Chart mode (for chart development, no pnbapp config required):
  # Render a raw Helm chart with pnbapp's colour, filtering, and kubeconform
  pnbapp template chart ./mychart

  # Pass extra helm arguments after --
  pnbapp template chart ./mychart -- -f values-prod.yaml --set image.tag=dev

  # Combine with pnbapp flags
  pnbapp template chart ./mychart --filter kind=deployment -- -n dev`
}

// AfterApply processes flags after they have been parsed.
func (c *TemplateCmd) AfterApply() error {
	if c.Colour != nil && c.Color != nil {
		return fmt.Errorf("cannot specify both --colour and --color")
	}
	if c.Color != nil {
		c.Colour = c.Color
	}
	return nil
}

// Run executes the template subcommand.
func (c *TemplateCmd) Run(g *Globals) error {
	ctx := context.Background()

	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	// Chart mode: "pnbapp template chart PATH -- [HELM ARGS...]"
	if c.Path == "chart" {
		// Chart mode renders a raw chart with no pnbapp config and never adds a
		// post-renderer, so namespace creation cannot be requested there.
		if c.CreateNamespace != nil {
			return fmt.Errorf("--[no-]create-namespace is not supported in 'template chart' mode")
		}
		return c.runChartMode(g)
	}

	// Pnbapp mode: reject stray positional arguments.
	if len(c.Rest) > 0 {
		return fmt.Errorf(
			"unexpected argument(s): %s. For the 'template chart' subcommand, use: pnbapp template chart PATH [-- HELM ARGS...]",
			strings.Join(c.Rest, " "),
		)
	}

	// Verify target directory exists
	info, err := os.Stat(c.Path)
	if err != nil {
		return fmt.Errorf("failed to access path %s: %w", c.Path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("path %s is not a directory", c.Path)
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

	// Check if config.yaml or config.sh exists
	yamlPath := filepath.Join(c.Path, "config.yaml")
	shPath := filepath.Join(c.Path, "config.sh")

	_, yamlErr := os.Stat(yamlPath)
	_, shErr := os.Stat(shPath)

	if yamlErr != nil && shErr != nil {
		return fmt.Errorf("directory %s does not contain either config.yaml or config.sh", c.Path)
	}

	if yamlErr == nil && shErr == nil {
		_, _ = fmt.Fprintf(
			stderr,
			"WARNING: Both config.yaml and config.sh exist in directory %s. Using config.yaml.\n",
			c.Path,
		)
	}

	// Verify helm version
	if err := helm.VerifyVersion(ctx); err != nil {
		return err
	}

	// Get absolute path of c.Path for APP_VALUES_PATH and post-renderer
	absPath, err := filepath.Abs(c.Path)
	if err != nil {
		return fmt.Errorf("failed to get absolute path for %s: %w", c.Path, err)
	}

	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to get current executable path: %w", err)
	}

	var args []string
	var tempFiles []string
	var sopsRequired bool
	var extrasDirEnabled bool
	var sopsExtrasEnabled bool

	defer func() {
		for _, f := range tempFiles {
			_ = os.Remove(f)
		}
	}()

	if yamlErr == nil {
		// --- Modern Config (config.yaml) ---
		cfg, err := app.ReadFile(yamlPath)
		if err != nil {
			return fmt.Errorf("failed to read config: %w", err)
		}
		if err := cfg.Validate(); err != nil {
			return fmt.Errorf("config validation failed: %w", err)
		}

		if cfg.ExtrasDir != nil && *cfg.ExtrasDir {
			extrasDirEnabled = true
			_, _ = fmt.Fprintln(
				stderr,
				"WARNING: extrasDir is NOT recommend. Migrate to a extraManifests pattern within the helm chart templates.",
			)
		}

		// Build helm arguments
		args, tempFiles, sopsRequired, err = helm.BuildTemplateArgs(
			ctx,
			c.Path,
			cfg,
			g.KubeVersion,
			g.Sops,
		)
		if err != nil {
			return fmt.Errorf("failed to build helm template arguments: %w", err)
		}

		// Handle x-image-tag-path check
		if val, ok := cfg.Extensions["x-image-tag-path"]; ok {
			if imageTagPath, ok := val.(string); ok && imageTagPath != "" {
				if c.ImageTag == "" {
					return fmt.Errorf("%w when x-image-tag-path is configured", ErrImageTagRequired)
				}
				args = append(args, "--set", fmt.Sprintf("%s=%s", imageTagPath, c.ImageTag))
			}
		}

		// Append post-renderer arguments
		args = append(
			args,
			"--post-renderer",
			executable,
			"--post-renderer-args",
			"_post_renderer",
			"--post-renderer-args",
			absPath,
		)
		if cfg.ExtrasDir != nil && *cfg.ExtrasDir {
			args = append(args, "--post-renderer-args", "--extras")
		}

		// Support custom migration-phase SOPS extras decryption
		if val, ok := cfg.Extensions["x-sops-extras"]; ok {
			if boolVal, ok := val.(bool); ok && boolVal && g.Sops {
				sopsExtrasEnabled = true
			}
		}
		if sopsExtrasEnabled {
			args = append(args, "--post-renderer-args", "--sops-extras")
		}

		// Resolve the target namespace for post-renderer injection and creation.
		// createNamespace defaults to true, see app.Config.CreateNamespaceEnabled.
		createNamespace := cfg.CreateNamespaceEnabled()
		// An explicit --[no-]create-namespace flag overrides the config.
		if c.CreateNamespace != nil {
			createNamespace = *c.CreateNamespace
		}
		injectNamespaceEnabled := false
		if val, ok := cfg.Extensions["x-inject-namespace"]; ok {
			if boolVal, ok := val.(bool); ok && boolVal {
				injectNamespaceEnabled = true
			}
		}
		if createNamespace || injectNamespaceEnabled {
			namespace := cfg.DestNamespace
			if namespace == "" {
				repoDirOut, err := sys.Runner.Run(
					ctx,
					"git",
					"-C",
					c.Path,
					"rev-parse",
					"--show-toplevel",
				)
				if err == nil {
					repoDir := strings.TrimSpace(string(repoDirOut))
					relPath, err := filepath.Rel(repoDir, absPath)
					if err == nil {
						trimmed := strings.TrimSuffix(filepath.ToSlash(relPath), "/")
						pathSegments := strings.Split(trimmed, "/")
						namespace, _ = helm.GenerateDefaultName(absPath, pathSegments)
					}
				}
			}
			if namespace != "" {
				args = append(args, "--post-renderer-args", "--namespace="+namespace)
			}
			if createNamespace {
				args = append(args, "--post-renderer-args", "--namespace-create")
			}
			if injectNamespaceEnabled {
				args = append(args, "--post-renderer-args", "--namespace-inject")
			}
		}

	} else {
		// --- Legacy Config (config.sh) ---
		legacyCfg, err := app.ParseLegacyConfigFile(shPath)
		if err != nil {
			return fmt.Errorf("failed to parse legacy config: %w", err)
		}

		extrasPath := filepath.Join(c.Path, "extras")
		if info, err := os.Stat(extrasPath); err == nil && info.IsDir() {
			extrasDirEnabled = true
		}

		// Build helm arguments
		args, tempFiles, sopsRequired, err = helm.BuildLegacyTemplateArgs(
			ctx,
			c.Path,
			legacyCfg,
			g.KubeVersion,
			g.Sops,
		)
		if err != nil {
			return fmt.Errorf("failed to build legacy helm template arguments: %w", err)
		}

		// Handle IMAGE_TAG_PATH check for legacy configuration
		if legacyCfg.ImageTagPath != "" {
			if c.ImageTag == "" {
				return fmt.Errorf("%w when IMAGE_TAG_PATH is configured", ErrImageTagRequired)
			}
			args = append(args, "--set", fmt.Sprintf("%s=%s", legacyCfg.ImageTagPath, c.ImageTag))
		}

		// Resolve namespace for post-renderer
		appName := filepath.Base(absPath)
		appEnv := filepath.Base(filepath.Dir(absPath))
		namespace := legacyCfg.Namespace
		if namespace == "" {
			namespace = appName + "-" + appEnv
		}

		// Append post-renderer arguments with legacy extensions
		args = append(
			args,
			"--post-renderer",
			executable,
			"--post-renderer-args",
			"_post_renderer",
			"--post-renderer-args",
			absPath,
			"--post-renderer-args",
			"--extras",
		)
		if g.Sops {
			sopsExtrasEnabled = true
			args = append(args, "--post-renderer-args", "--sops-extras")
		}
		args = append(args, "--post-renderer-args", "--namespace="+namespace)

		// Legacy NAMESPACE_CREATE="true" enables creation by default; an explicit
		// --[no-]create-namespace flag overrides the legacy config.
		createNamespace := legacyCfg.NamespaceCreate == "true"
		if c.CreateNamespace != nil {
			createNamespace = *c.CreateNamespace
		}
		if createNamespace {
			args = append(args, "--post-renderer-args", "--namespace-create")
		}
		if legacyCfg.NamespaceInject == "true" {
			args = append(args, "--post-renderer-args", "--namespace-inject")
		}
	}

	if c.Debug {
		args = append(args, "--debug")
	}

	if g.DryRun {
		_, _ = fmt.Fprintf(stderr, "+ [Dryrun] helm %s\n", strings.Join(args, " "))
		return nil
	}

	// sops and helm-secrets are only required when encrypted values or extras
	// are actually processed with decryption enabled.
	needSops := argsNeedSops(args)
	if !needSops && sopsExtrasEnabled && hasSopsInExtras(c.Path) {
		needSops = true
	}
	if err := verifySopsDeps(ctx, needSops); err != nil {
		return err
	}

	colorEnabled := isColorEnabled(c.Colour, stdout)

	err = executeAndProcessTemplate(
		ctx,
		stdout,
		stderr,
		args,
		filterGroups,
		g.kubeconformOptions(c.Kubeconform),
		colorEnabled,
	)

	// Final sops required determination
	// We only scan the extrasDir if it is enabled and sops is disabled, because post-renderer runs are isolated and cannot pass information back directly to the parent process.
	if extrasDirEnabled && !g.Sops && hasSopsInExtras(c.Path) {
		sopsRequired = true
	}
	c.SopsRequired = sopsRequired

	if err != nil {
		if sopsRequired {
			_, _ = fmt.Fprintln(
				stderr,
				"WARNING: SOPS decryption was required but SOPS is disabled.",
			)
		}
		return err
	}

	if sopsRequired {
		_, _ = fmt.Fprintln(stderr, "WARNING: SOPS decryption was required but SOPS is disabled.")
	}

	return nil
}

// hasSopsInExtras checks if any SOPS encrypted file exists inside the extras/ subdirectory.
// Note on design: This independent check is necessary specifically for the extras/ directory
// because these files are processed and injected inside the Helm post-renderer pipeline.
// Since the post-renderer runs as an isolated subprocess, it cannot directly communicate
// whether a SOPS decryption was requested/required back to the parent `pnbapp` template process.
func hasSopsInExtras(cPath string) bool {
	extrasPath := filepath.Join(cPath, "extras")
	if info, err := os.Stat(extrasPath); err == nil && info.IsDir() {
		found := false
		_ = filepath.WalkDir(extrasPath, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || found {
				return nil
			}
			if strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml") {
				if sops.IsSopsFile(path) {
					found = true
					return filepath.SkipAll
				}
			}
			return nil
		})
		return found
	}
	return false
}

// isTerminal is a package-level variable (rather than a plain function) so
// tests can stub out the TTY check without a real PTY.
var isTerminal = func(w io.Writer) bool {
	if f, ok := w.(*os.File); ok {
		return term.IsTerminal(int(f.Fd()))
	}
	return false
}

// isColorEnabled determines if color output should be enabled.
func isColorEnabled(colour *bool, stdout io.Writer) bool {
	// 1. Explicit override flag
	if colour != nil {
		return *colour
	}

	// 2. Check if the writer is a terminal (if not, e.g. attached to a pipe, disable color)
	if !isTerminal(stdout) {
		return false
	}

	// 3. Environment variable overrides
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	if os.Getenv("TERM") == "dumb" {
		return false
	}

	return true
}

// executeAndProcessTemplate runs helm template and handles post-processing.
func executeAndProcessTemplate(
	ctx context.Context,
	stdout, stderr io.Writer,
	helmArgs []string,
	filterGroups [][]filter.Constraint,
	kubeconformOpts KubeconformOptions,
	colorEnabled bool,
) error {
	bufferNeeded := colorEnabled || kubeconformOpts.Enabled || len(filterGroups) > 0

	templateOut := stdout
	var buf bytes.Buffer
	if bufferNeeded {
		templateOut = &buf
	}

	err := sys.Runner.RunStream(ctx, templateOut, stderr, nil, "helm", helmArgs...)
	if err != nil {
		if bufferNeeded {
			if colorEnabled {
				if colErr := colorizeYAML(stdout, buf.String()); colErr != nil {
					_, _ = io.WriteString(stdout, buf.String())
				}
			} else {
				_, _ = io.WriteString(stdout, buf.String())
			}
		}
		return fmt.Errorf("helm template execution failed: %w", err)
	}

	manifestBytes := buf.Bytes()
	if len(filterGroups) > 0 {
		filtered, fErr := filter.FilterYAML(manifestBytes, filterGroups)
		if fErr != nil {
			return fmt.Errorf("failed to filter manifests: %w", fErr)
		}
		manifestBytes = filtered
	}

	var kubeconformOutput string
	var kubeconformErr error
	if kubeconformOpts.Enabled {
		kubeconformOutput, kubeconformErr = runKubeconform(ctx, kubeconformOpts, manifestBytes)
	}

	if bufferNeeded {
		if colorEnabled {
			if err := colorizeYAML(stdout, string(manifestBytes)); err != nil {
				return fmt.Errorf("failed to colorize output: %w", err)
			}
		} else {
			if _, err := stdout.Write(manifestBytes); err != nil {
				return err
			}
		}
	}

	if kubeconformOutput != "" {
		_, _ = io.WriteString(stderr, kubeconformOutput)
	}

	if kubeconformErr != nil {
		return fmt.Errorf("kubeconform validation failed: %w", kubeconformErr)
	}

	return nil
}

func colorizeYAML(w io.Writer, code string) error {
	lexer := lexers.Get("yaml")
	if lexer == nil {
		lexer = lexers.Fallback
	}

	style := styles.Get("monokai")
	if style == nil {
		style = styles.Fallback
	}

	formatterName := "terminal"
	colorterm := os.Getenv("COLORTERM")
	if colorterm == "truecolor" || colorterm == "24bit" {
		formatterName = "terminal16m"
	} else if strings.Contains(strings.ToLower(os.Getenv("TERM")), "256color") {
		formatterName = "terminal256"
	}

	formatter := formatters.Get(formatterName)
	if formatter == nil {
		formatter = formatters.Fallback
	}

	iterator, err := lexer.Tokenise(nil, code)
	if err != nil {
		return err
	}

	return formatter.Format(w, style, iterator)
}

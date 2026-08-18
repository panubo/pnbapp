package cmd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/alecthomas/chroma/v3/formatters"
	"github.com/alecthomas/chroma/v3/lexers"
	"github.com/alecthomas/chroma/v3/styles"
	"github.com/panubo/pnbapp/pkg/app"
	"github.com/panubo/pnbapp/pkg/helm"
	"github.com/panubo/pnbapp/pkg/sys"
	"golang.org/x/term"
)

// NOTE TO DEVELOPERS:
// When implementing commands like "template" that output raw data (e.g. Kubernetes manifests) to stdout,
// any debug, trace, or verbose logging must be printed strictly to os.Stderr.
// This is critical because users commonly pipe the stdout of these commands directly to other tools
// (e.g., `pnbapp template apps/prod/mychart | kubectl apply -f -`), and any stdout contamination will break parsing.

// TemplateCmd implements the template subcommand.
type TemplateCmd struct {
	Path     string `arg:"" optional:"" default:"." help:"Path to the pnbapp directory containing config.yaml or config.sh."`
	ImageTag string `                               help:"Docker image tag to inject."                                       name:"image-tag"`
	Colour   *bool  `                               help:"Enable or disable colorized output."                                                negatable:""`
	Color    *bool  `                               help:"Enable or disable colorized output (alias)."                                        negatable:""`
	Debug    bool   `                               help:"Enable debug output for helm template."                            name:"debug"`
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

	// Verify target directory exists
	info, err := os.Stat(c.Path)
	if err != nil {
		return fmt.Errorf("failed to access path %s: %w", c.Path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("path %s is not a directory", c.Path)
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
			_, _ = fmt.Fprintln(
				stderr,
				"WARNING: extrasDir is NOT recommend. Migrate to a extraManifests pattern within the helm chart templates.",
			)
		}

		// Build helm arguments
		args, tempFiles, err = helm.BuildTemplateArgs(ctx, c.Path, cfg, g.KubeVersion, g.Sops)
		if err != nil {
			return fmt.Errorf("failed to build helm template arguments: %w", err)
		}

		// Handle x-image-tag-path check
		if val, ok := cfg.Extensions["x-image-tag-path"]; ok {
			if imageTagPath, ok := val.(string); ok && imageTagPath != "" {
				if c.ImageTag == "" {
					return fmt.Errorf("--image-tag is required when x-image-tag-path is configured")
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
		sopsExtrasEnabled := false
		if val, ok := cfg.Extensions["x-sops-extras"]; ok {
			if boolVal, ok := val.(bool); ok && boolVal {
				sopsExtrasEnabled = true
			}
		}
		if sopsExtrasEnabled && g.Sops {
			args = append(args, "--post-renderer-args", "--sops-extras")
		}

		// Support custom migration-phase namespace injection
		injectNamespaceEnabled := false
		if val, ok := cfg.Extensions["x-inject-namespace"]; ok {
			if boolVal, ok := val.(bool); ok && boolVal {
				injectNamespaceEnabled = true
			}
		}
		if injectNamespaceEnabled {
			// Resolve namespace for post-renderer mapping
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
			args = append(args, "--post-renderer-args", "--namespace-inject")
		}

	} else {
		// --- Legacy Config (config.sh) ---
		legacyCfg, err := app.ParseLegacyConfigFile(shPath)
		if err != nil {
			return fmt.Errorf("failed to parse legacy config: %w", err)
		}

		// Build helm arguments
		args, tempFiles, err = helm.BuildLegacyTemplateArgs(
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
				return fmt.Errorf("--image-tag is required when IMAGE_TAG_PATH is configured")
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
			args = append(args, "--post-renderer-args", "--sops-extras")
		}
		args = append(args, "--post-renderer-args", "--namespace="+namespace)

		if legacyCfg.NamespaceCreate == "true" {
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

	// Run helm template streaming stdout/stderr
	colorEnabled := c.isColorEnabled(stdout)

	templateOut := stdout
	var buf bytes.Buffer
	if colorEnabled {
		templateOut = &buf
	}

	err = sys.Runner.RunStream(ctx, templateOut, stderr, nil, "helm", args...)
	if err != nil {
		if colorEnabled {
			if colErr := colorizeYAML(stdout, buf.String()); colErr != nil {
				_, _ = io.WriteString(stdout, buf.String())
			}
		}
		return fmt.Errorf("helm template execution failed: %w", err)
	}

	if colorEnabled {
		err = colorizeYAML(stdout, buf.String())
		if err != nil {
			return fmt.Errorf("failed to colorize output: %w", err)
		}
	}

	return nil
}

func isTerminal(w io.Writer) bool {
	if f, ok := w.(*os.File); ok {
		return term.IsTerminal(int(f.Fd()))
	}
	return false
}

func (c *TemplateCmd) isColorEnabled(stdout io.Writer) bool {
	// 1. Explicit override flag
	if c.Colour != nil {
		return *c.Colour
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

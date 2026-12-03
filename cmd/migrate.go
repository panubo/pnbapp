package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/app"
	"github.com/panubo/pnbapp/pkg/sops"
	"github.com/panubo/pnbapp/pkg/sys"
	"gopkg.in/yaml.v3"
)

// MigrateCmd implements the "migrate" subcommand.
type MigrateCmd struct {
	Path string `arg:"" optional:"" default:"." help:"Path to the app directory containing config.sh."`
}

type HelmRepo struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// Help provides the long-form manual displayed on "pnbapp migrate --help".
func (m *MigrateCmd) Help() string {
	return `Description:
  (LEGACY) Converts a legacy config.sh file into a modern, declarative
  config.yaml file in the same directory (LEGACY transition helper). It
  splits the <repo>/<chart> value into chart plus an auto-discovered
  repoURL, maps legacy variables to their modern equivalents, and records
  transition extensions (x-inject-namespace, x-k8s-server, x-docker-registry,
  and friends). It also inspects the directory: an extras/ folder sets
  extrasDir: true, and SOPS-encrypted extras set x-sops-extras: true.

Prerequisites:
  - a config.sh file in the target directory
  - helm on PATH for automatic repoURL discovery (best effort: a warning is
    emitted and migration continues if 'helm repo list' fails)

Examples:
  # Migrate the legacy config.sh in the current directory
  pnbapp migrate

  # Migrate a specific app directory
  pnbapp migrate examples/legacy-app

Next steps:
  Validate the generated config with 'pnbapp validate <path>', then verify
  the migrated config renders like the legacy one on the base branch with
  'pnbapp diff git <path>'.`
}

// Run executes the legacy to modern configuration migration.
func (m *MigrateCmd) Run(g *Globals) error {
	ctx := context.Background()

	stderr := g.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	// Resolve absolute path of m.Path
	appDir, err := filepath.Abs(m.Path)
	if err != nil {
		return fmt.Errorf("failed to get absolute path for %s: %w", m.Path, err)
	}

	shPath := filepath.Join(appDir, "config.sh")
	yamlPath := filepath.Join(appDir, "config.yaml")

	// Verify config.sh exists
	if _, err := os.Stat(shPath); err != nil {
		return fmt.Errorf("legacy config.sh file not found at %s: %w", shPath, err)
	}

	// Parse legacy config.sh
	legacyCfg, err := app.ParseLegacyConfigFile(shPath)
	if err != nil {
		return fmt.Errorf("failed to parse legacy config: %w", err)
	}

	// Construct new modern config
	modernCfg := &app.Config{
		TargetRevision: legacyCfg.ChartVersion,
		DestNamespace:  legacyCfg.Namespace,
		ReleaseName:    legacyCfg.DeploymentName,
		Extensions:     make(map[string]interface{}),
	}

	// CreateNamespace bool mapping. `createNamespace` defaults to true in the
	// modern config (see app.Config.CreateNamespaceEnabled), so NAMESPACE_CREATE="true"
	// (or absent) requires no key; only an explicit false is carried over.
	if legacyCfg.NamespaceCreate == "false" {
		isCreate := false
		modernCfg.CreateNamespace = &isCreate
	}

	// Process CHART_NAME and local repo URL discovery
	chartField := legacyCfg.ChartName
	if chartField == "" {
		// Default to the directory name if CHART_NAME is empty (legacy default!)
		chartField = filepath.Base(appDir)
	}
	var repoName string

	if idx := strings.Index(chartField, "/"); idx != -1 {
		repoName = chartField[:idx]
		modernCfg.Chart = chartField[idx+1:]
	} else {
		modernCfg.Chart = chartField
	}

	// Resolve repoURL
	if legacyCfg.ChartName != "" && repoName != "" {
		// Run helm repo list --output json to dynamically discover repoURL
		out, err := sys.Runner.Run(ctx, "helm", "repo", "list", "--output", "json")
		if err == nil {
			var repos []HelmRepo
			if err := json.Unmarshal(out, &repos); err == nil {
				found := false
				for _, r := range repos {
					if r.Name == repoName {
						modernCfg.RepoURL = r.URL
						found = true
						break
					}
				}
				if !found {
					_, _ = fmt.Fprintf(
						stderr,
						"WARNING: Helm repo %q is not added locally. Could not automatically discover repoURL.\n",
						repoName,
					)
				}
			}
		} else {
			_, _ = fmt.Fprintln(
				stderr,
				"WARNING: Failed to run 'helm repo list'. Could not automatically discover repoURL.",
			)
		}
	}

	// Check if extras/ directory exists locally
	extrasDir := filepath.Join(appDir, "extras")
	if info, err := os.Stat(extrasDir); err == nil && info.IsDir() {
		hasExtras := true
		modernCfg.ExtrasDir = &hasExtras

		// Check if any YAML files inside contain sops encryption
		files, err := filepath.Glob(filepath.Join(extrasDir, "*.yaml"))
		if err == nil && len(files) > 0 {
			hasSops := false
			for _, file := range files {
				if sops.IsSopsFile(file) {
					hasSops = true
					break
				}
			}
			if hasSops {
				modernCfg.Extensions["x-sops-extras"] = true
			}
		}
	}

	// Map remaining legacy items to migration extensions
	if legacyCfg.NamespaceInject != "" {
		modernCfg.Extensions["x-inject-namespace"] = legacyCfg.NamespaceInject == "true"
	}

	// Read CONTEXT / K8S_CONTEXT variables directly from the shell script
	// Let's do a custom check for any unmapped standard keys in the script
	sopsCleanData, err := os.ReadFile(filepath.Clean(shPath))
	if err == nil {
		lines := strings.Split(string(sopsCleanData), "\n")
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "export ") {
				trimmed = strings.TrimPrefix(trimmed, "export ")
				trimmed = strings.TrimSpace(trimmed)
			}
			idx := strings.Index(trimmed, "=")
			if idx == -1 {
				continue
			}
			key := strings.TrimSpace(trimmed[:idx])
			val := app.ParseShellValue(strings.TrimSpace(trimmed[idx+1:]))

			switch key {
			case "CONTEXT", "K8S_CONTEXT":
				if val != "" {
					modernCfg.Extensions["x-k8s-server"] = val
				}
			case "DOCKER_REGISTRY":
				if val != "" {
					modernCfg.Extensions["x-docker-registry"] = val
				}
			case "IMAGE_TAG_PATH":
				if val != "" {
					modernCfg.Extensions["x-image-tag-path"] = val
				}
			case "IMAGE_REPO_NAME":
				if val != "" {
					modernCfg.Extensions["x-image-repo-name"] = val
				}
			}
		}
	}

	// Marshall back into clean config.yaml
	marshaled, err := yaml.Marshal(modernCfg)
	if err != nil {
		return fmt.Errorf("failed to marshal new config.yaml: %w", err)
	}

	if g.DryRun {
		_, _ = fmt.Fprintf(stderr, "+ [Dryrun] Source legacy config.sh (%s):\n", shPath)
		_, _ = fmt.Fprintln(stderr, "---")
		if legacyContent, err := os.ReadFile(filepath.Clean(shPath)); err == nil {
			_, _ = stderr.Write(legacyContent)
		} else {
			_, _ = fmt.Fprintf(stderr, "failed to read legacy config.sh: %v\n", err)
		}
		_, _ = fmt.Fprintln(stderr, "")
		_, _ = fmt.Fprintf(stderr, "+ [Dryrun] Would write modern config.yaml to %s:\n", yamlPath)
		_, _ = fmt.Fprintln(stderr, "---")
		_, _ = stderr.Write(marshaled)
		return nil
	}

	// Write new config.yaml
	err = os.WriteFile(yamlPath, marshaled, 0600)
	if err != nil {
		return fmt.Errorf("failed to write modern config.yaml: %w", err)
	}

	_, _ = fmt.Fprintf(
		stderr,
		"[INFO] Successfully migrated legacy config.sh to modern config.yaml at %s\n",
		yamlPath,
	)
	_, _ = fmt.Fprintf(
		stderr,
		"[INFO] Next step: run `pnbapp diff git %s` to verify the migrated config renders identically to the legacy one on the base branch.\n",
		m.Path,
	)
	return nil
}

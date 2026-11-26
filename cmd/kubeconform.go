package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/sys"
)

const (
	// bundledKubeconformSchemaLocation is kubeconform's built-in schema set.
	// It must be passed explicitly whenever any -schema-location is given,
	// because a user-supplied location replaces the implicit default.
	bundledKubeconformSchemaLocation = "default"

	// datreeCRDCatalogSchemaLocation adds schemas for CRDs and other
	// third-party resources not covered by kubeconform's bundled schemas.
	datreeCRDCatalogSchemaLocation = "https://raw.githubusercontent.com/datreeio/CRDs-catalog/main/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json"

	// defaultKubeconformCacheDir is where remote schemas are cached. A leading
	// "~" is expanded to the current user's home directory.
	defaultKubeconformCacheDir = "~/.cache/kubeconform"
)

// KubeconformOptions carries everything needed to invoke kubeconform.
type KubeconformOptions struct {
	Enabled         bool
	KubeVersion     string
	SchemaLocations []string
	Cache           bool
	CacheDir        string
}

// kubeconformOptions resolves the global kubeconform settings for a command.
func (g *Globals) kubeconformOptions(enabled bool) KubeconformOptions {
	return KubeconformOptions{
		Enabled:         enabled,
		KubeVersion:     g.KubeVersion,
		SchemaLocations: g.kubeconformSchemaLocations(),
		Cache:           g.KubeconformCache,
		CacheDir:        g.KubeconformCacheDir,
	}
}

// kubeconformSchemaLocations returns the effective -schema-location values.
//
// Precedence:
//   - explicit --kubeconform-schema-location values win outright;
//   - otherwise --no-kubeconform-crds uses only bundled schemas;
//   - otherwise bundled schemas plus the Datree CRDs catalog are used.
func (g *Globals) kubeconformSchemaLocations() []string {
	if len(g.KubeconformSchemaLocations) > 0 {
		return g.KubeconformSchemaLocations
	}
	if !g.KubeconformCRDs {
		return []string{bundledKubeconformSchemaLocation}
	}
	return []string{bundledKubeconformSchemaLocation, datreeCRDCatalogSchemaLocation}
}

type KubeconformValidationError struct {
	Path string `json:"path"`
	Msg  string `json:"msg"`
}

type KubeconformResource struct {
	Filename         string                       `json:"filename"`
	Kind             string                       `json:"kind"`
	Name             string                       `json:"name"`
	Version          string                       `json:"version"`
	Status           string                       `json:"status"`
	Msg              string                       `json:"msg"`
	ValidationErrors []KubeconformValidationError `json:"validationErrors"`
}

type KubeconformSummary struct {
	Valid   int `json:"valid"`
	Invalid int `json:"invalid"`
	Errors  int `json:"errors"`
	Skipped int `json:"skipped"`
}

type KubeconformOutput struct {
	Resources []KubeconformResource `json:"resources"`
	Summary   KubeconformSummary    `json:"summary"`
}

func formatKubeVersion(v string) string {
	if strings.Count(v, ".") == 1 {
		return v + ".0"
	}
	return v
}

func runKubeconform(
	ctx context.Context,
	opts KubeconformOptions,
	yamlBytes []byte,
) (string, error) {
	args := []string{
		"-strict",
		"-kubernetes-version",
		formatKubeVersion(opts.KubeVersion),
		"-output",
		"json",
		"-summary",
		"-ignore-missing-schemas",
	}

	for _, location := range opts.SchemaLocations {
		args = append(args, "-schema-location", location)
	}

	cacheDir, err := prepareKubeconformCacheDir(opts)
	if err != nil {
		return "", err
	}
	if cacheDir != "" {
		args = append(args, "-cache", cacheDir)
	}

	args = append(args, "-")

	var kubeconformStdout bytes.Buffer
	var kubeconformStderr bytes.Buffer

	err = sys.Runner.RunStream(
		ctx,
		&kubeconformStdout,
		&kubeconformStderr,
		bytes.NewReader(yamlBytes),
		"kubeconform",
		args...,
	)

	var out KubeconformOutput
	unmarshalErr := json.Unmarshal(kubeconformStdout.Bytes(), &out)

	var outputBuilder strings.Builder

	if unmarshalErr == nil {
		for _, res := range out.Resources {
			if res.Status != "statusValid" {
				if len(res.ValidationErrors) > 0 {
					for _, valErr := range res.ValidationErrors {
						_, _ = fmt.Fprintf(
							&outputBuilder,
							"%s %s (%s): %s\n",
							res.Kind,
							res.Name,
							res.Status,
							valErr.Msg,
						)
					}
				} else if res.Msg != "" {
					_, _ = fmt.Fprintf(
						&outputBuilder,
						"%s %s (%s): %s\n",
						res.Kind,
						res.Name,
						res.Status,
						res.Msg,
					)
				}
			}
		}

		sum := out.Summary
		if sum.Invalid > 0 || sum.Errors > 0 || sum.Skipped > 0 {
			_, _ = fmt.Fprintf(
				&outputBuilder,
				"WARNING: Kubeconform validation found invalid, error, or skipped resources (Summary - Valid: %d, Invalid: %d, Errors: %d, Skipped: %d)\n",
				sum.Valid,
				sum.Invalid,
				sum.Errors,
				sum.Skipped,
			)
		}
	} else {
		if kubeconformStdout.Len() > 0 {
			outputBuilder.WriteString(kubeconformStdout.String())
		}
		if kubeconformStderr.Len() > 0 {
			outputBuilder.WriteString(kubeconformStderr.String())
		}
	}

	return outputBuilder.String(), err
}

// prepareKubeconformCacheDir returns the expanded cache directory, creating it
// when caching is enabled. It returns "" when caching is disabled.
func prepareKubeconformCacheDir(opts KubeconformOptions) (string, error) {
	if !opts.Cache {
		return "", nil
	}

	dir := opts.CacheDir
	if dir == "" {
		dir = defaultKubeconformCacheDir
	}

	dir, err := expandHomeDir(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("failed to create kubeconform cache directory %s: %w", dir, err)
	}
	return dir, nil
}

// expandHomeDir expands a leading "~" to the current user's home directory.
func expandHomeDir(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("failed to determine home directory: %w", err)
	}
	if path == "~" {
		return home, nil
	}
	return filepath.Join(home, path[2:]), nil
}

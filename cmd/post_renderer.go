package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/sops"
	"github.com/panubo/pnbapp/pkg/sys"
	"gopkg.in/yaml.v3"
)

// PostRendererCmd implements the internal post-renderer command for Helm.
type PostRendererCmd struct {
	AppValuesPath   string `arg:"" help:"Path to the app values directory containing extras."`
	Extras          bool   `       help:"Whether to process raw YAML manifests in the extras directory." name:"extras"`
	Namespace       string `       help:"Target namespace for manifest injection."                       name:"namespace"`
	NamespaceCreate bool   `       help:"Whether to create the target namespace."                        name:"namespace-create"`
	NamespaceInject bool   `       help:"Whether to inject the namespace into namespaced manifests."     name:"namespace-inject"`
	SopsExtras      bool   `       help:"Enable SOPS decryption of extras files."                        name:"sops-extras"`
}

// Run executes the post-renderer logic.
func (p *PostRendererCmd) Run(g *Globals) error {
	stdin := g.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}

	// Read entire stdin into memory (usually very small, few megabytes at most)
	inputData, err := io.ReadAll(stdin)
	if err != nil {
		return fmt.Errorf("failed to read helm output from stdin: %w", err)
	}

	// 1. Create Namespace manifest if requested
	if p.NamespaceCreate && p.Namespace != "" {
		_, _ = fmt.Fprintf(
			stdout,
			`---
# Source: helm-post-rendered.sh, create-namespace
apiVersion: v1
kind: Namespace
metadata:
  name: %s
spec: {}
`,
			p.Namespace,
		)
	}

	// 2. Process Helm documents from stdin and inject namespace if requested
	documents := strings.Split(string(inputData), "\n---\n")
	for _, doc := range documents {
		trimmedDoc := strings.TrimSpace(doc)
		if strings.HasPrefix(trimmedDoc, "---") {
			trimmedDoc = strings.TrimSpace(strings.TrimPrefix(trimmedDoc, "---"))
		}
		if trimmedDoc == "" {
			continue
		}

		outputDoc := trimmedDoc
		if p.NamespaceInject && p.Namespace != "" {
			// Parse and inject namespace
			var raw map[string]interface{}
			if err := yaml.Unmarshal([]byte(trimmedDoc), &raw); err == nil && len(raw) > 0 {
				kind, _ := raw["kind"].(string)
				// Check for cluster-wide resources (starts with Cluster, or standard ones
				// like Namespace, StorageClass)
				if kind != "" && !strings.HasPrefix(kind, "Cluster") && kind != "Namespace" &&
					kind != "StorageClass" && kind != "PriorityClass" {
					metadata, ok := raw["metadata"].(map[string]interface{})
					if !ok {
						metadata = make(map[string]interface{})
						raw["metadata"] = metadata
					}
					metadata["namespace"] = p.Namespace

					marshaled, err := yaml.Marshal(raw)
					if err == nil {
						outputDoc = strings.TrimSpace(string(marshaled))
					}
				}
			}
		}

		_, _ = fmt.Fprintln(stdout, "---")
		_, _ = fmt.Fprintln(stdout, outputDoc)
	}

	// 3. Process extras
	if !p.Extras {
		return nil
	}

	if p.AppValuesPath == "" {
		return nil
	}

	extrasDir := filepath.Join(p.AppValuesPath, "extras")
	files, err := filepath.Glob(filepath.Join(extrasDir, "*.yaml"))
	if err != nil || len(files) == 0 {
		return nil
	}

	for _, file := range files {
		// Calculate short name relative to the parent of p.AppValuesPath
		parentDir := filepath.Dir(p.AppValuesPath)
		shortName, err := filepath.Rel(parentDir, file)
		if err != nil {
			shortName = filepath.Base(file)
		}

		// Read raw file content
		data, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			return fmt.Errorf("failed to read extras file %s: %w", file, err)
		}

		isSops := sops.IsSopsFile(file)

		var content string
		var comment string

		if isSops {
			if p.SopsExtras {
				comment = fmt.Sprintf("# Source: helm-post-rendered.sh, %s (sops)", shortName)
				out, err := sys.Runner.Run(context.Background(), "sops", "-d", file)
				if err != nil {
					return fmt.Errorf("failed to decrypt sops file %s: %w", file, err)
				}
				content = string(out)
			} else {
				comment = fmt.Sprintf("# Source: helm-post-rendered.sh, %s (sops-clean)", shortName)
				out, err := sops.CleanFakeContent(data)
				if err != nil {
					return fmt.Errorf("failed to perform fake sops cleaning on %s: %w", file, err)
				}
				content = string(out)
			}
		} else {
			comment = fmt.Sprintf("# Source: helm-post-rendered.sh, %s", shortName)
			content = string(data)
		}

		// Clean up spacing and find first line
		trimmedContent := strings.TrimSpace(content)
		firstLine := ""
		if idx := strings.Index(trimmedContent, "\n"); idx != -1 {
			firstLine = strings.TrimSpace(trimmedContent[:idx])
		} else {
			firstLine = trimmedContent
		}

		if strings.HasPrefix(firstLine, "--") {
			// File starts with "---". We write the first line, then insert our
			// source comment, then write the rest.
			idx := strings.Index(trimmedContent, "\n")
			if idx != -1 {
				_, _ = fmt.Fprintln(stdout, firstLine)
				_, _ = fmt.Fprintln(stdout, comment)
				_, _ = fmt.Fprintln(stdout, strings.TrimSpace(trimmedContent[idx+1:]))
			} else {
				_, _ = fmt.Fprintln(stdout, firstLine)
				_, _ = fmt.Fprintln(stdout, comment)
			}
		} else {
			// Standard file: print separator, source comment, then full content
			_, _ = fmt.Fprintln(stdout, "---")
			_, _ = fmt.Fprintln(stdout, comment)
			_, _ = fmt.Fprintln(stdout, trimmedContent)
		}
	}

	return nil
}

package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/sys"
)

// PostRendererCmd implements the internal post-renderer command for Helm.
type PostRendererCmd struct {
	AppValuesPath string `arg:"" help:"Path to the app values directory containing extras."`
	Extras        bool   `       help:"Whether to process raw YAML manifests in the extras directory." name:"extras"`
}

// Run executes the post-renderer logic.
func (p *PostRendererCmd) Run(g *Globals) error {
	// First, stream Helm's raw templated input (from stdin) straight to stdout.
	_, err := io.Copy(os.Stdout, os.Stdin)
	if err != nil {
		return fmt.Errorf("failed to copy helm template output to stdout: %w", err)
	}

	// If Extras is false, do not process extras dir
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
		// Calculate short name relative to the parent of AppValuesPath
		parentDir := filepath.Dir(p.AppValuesPath)
		shortName, err := filepath.Rel(parentDir, file)
		if err != nil {
			shortName = filepath.Base(file)
		}

		fmt.Println("---")
		// Check if it is a SOPS file
		isSops := false
		if data, err := os.ReadFile(filepath.Clean(file)); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if strings.TrimSpace(line) == "sops:" {
					isSops = true
					break
				}
			}
		}

		if isSops {
			fmt.Printf("# Source: helm-post-rendered.sh, %s (sops)\n", shortName)
			out, err := sys.Runner.Run(context.Background(), "sops", "-d", file)
			if err != nil {
				return fmt.Errorf("failed to decrypt sops file %s: %w", file, err)
			}
			_, _ = os.Stdout.Write(out)
		} else {
			fmt.Printf("# Source: helm-post-rendered.sh, %s\n", shortName)
			f, err := os.Open(filepath.Clean(file))
			if err != nil {
				return fmt.Errorf("failed to open extras file %s: %w", file, err)
			}
			_, _ = io.Copy(os.Stdout, f)
			_ = f.Close()
		}
	}

	return nil
}

package config

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// LegacyConfig represents the fields parsed from a legacy config.sh file.
type LegacyConfig struct {
	Namespace       string
	DeploymentName  string
	ChartVersion    string
	ChartName       string
	NamespaceCreate string
	NamespaceInject string
}

// ParseLegacyConfig reads and parses shell-style variable assignments from an io.Reader.
func ParseLegacyConfig(r io.Reader) (*LegacyConfig, error) {
	cfg := &LegacyConfig{}
	scanner := bufio.NewScanner(r)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// Skip empty lines or comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Handle "export KEY=VAL" by stripping the export prefix
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimPrefix(line, "export ")
			line = strings.TrimSpace(line)
		}

		// Find the first '='
		idx := strings.Index(line, "=")
		if idx == -1 {
			continue
		}

		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])

		// Strip quotes if they surround the value
		if (strings.HasPrefix(val, "\"") && strings.HasSuffix(val, "\"")) ||
			(strings.HasPrefix(val, "'") && strings.HasSuffix(val, "'")) {
			if len(val) >= 2 {
				val = val[1 : len(val)-1]
			}
		}

		switch key {
		case "NAMESPACE":
			cfg.Namespace = val
		case "DEPLOYMENT_NAME":
			cfg.DeploymentName = val
		case "CHART_VERSION":
			cfg.ChartVersion = val
		case "CHART_NAME":
			cfg.ChartName = val
		case "NAMESPACE_CREATE":
			cfg.NamespaceCreate = val
		case "NAMESPACE_INJECT":
			cfg.NamespaceInject = val
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed to scan config.sh: %w", err)
	}

	return cfg, nil
}

// ParseLegacyConfigFile reads and parses a legacy config.sh file from a path.
func ParseLegacyConfigFile(filePath string) (*LegacyConfig, error) {
	// #nosec G304 -- filePath is supplied by user input and cleaned securely
	f, err := os.Open(filepath.Clean(filePath))
	if err != nil {
		return nil, fmt.Errorf("failed to open config.sh: %w", err)
	}
	defer func() { _ = f.Close() }()

	return ParseLegacyConfig(f)
}

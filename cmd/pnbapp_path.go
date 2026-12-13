package cmd

import (
	"fmt"
	"os"
	"path/filepath"
)

// pnbappPath describes the config files found in a pnbapp directory.
type pnbappPath struct {
	Dir       string
	YAMLPath  string
	ShellPath string
}

// resolvePnbappPath validates a pnbapp directory path and locates its
// config.yaml and/or config.sh. This is the shared path logic used by the
// template command and the app command group.
func resolvePnbappPath(path string) (pnbappPath, error) {
	info, err := os.Stat(path)
	if err != nil {
		return pnbappPath{}, fmt.Errorf("failed to access path %s: %w", path, err)
	}
	if !info.IsDir() {
		return pnbappPath{}, fmt.Errorf("path %s is not a directory", path)
	}

	resolved := pnbappPath{Dir: path}

	yamlPath := filepath.Join(path, "config.yaml")
	if _, err := os.Stat(yamlPath); err == nil {
		resolved.YAMLPath = yamlPath
	}

	shPath := filepath.Join(path, "config.sh")
	if _, err := os.Stat(shPath); err == nil {
		resolved.ShellPath = shPath
	}

	if resolved.YAMLPath == "" && resolved.ShellPath == "" {
		return pnbappPath{}, fmt.Errorf(
			"directory %s does not contain either config.yaml or config.sh",
			path,
		)
	}

	return resolved, nil
}

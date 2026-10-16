package bundle

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Apply copies the bundle manifests from manifestsDir into destDir and
// reconciles removed files against the previous bundle: files that exist in
// the previous list (destDir/pnbapp-bundle-list.txt) but are absent from this
// bundle are truncated to zero bytes rather than deleted, so that a
// Kubernetes manifests directory does not interpret their removal as a
// resource deletion. The list file is then updated to this bundle's contents.
func Apply(manifestsDir, destDir string, logf Logf) error {
	log := logf
	if log == nil {
		log = func(string, ...any) {}
	}

	newList, err := listDirFiles(manifestsDir)
	if err != nil {
		return fmt.Errorf("failed to list manifests in %s: %w", manifestsDir, err)
	}

	// k8s manifests directories are read by the kubelet (root); 0750 keeps
	// them out of world reach while remaining fully functional.
	if err := os.MkdirAll(destDir, 0o750); err != nil {
		return fmt.Errorf("failed to create dest dir %s: %w", destDir, err)
	}

	// Truncate files that were removed from this bundle.
	listPath := filepath.Join(destDir, ListFileName)
	oldList, err := readListFile(listPath)
	if err != nil {
		return err
	}
	for _, name := range oldList {
		if contains(newList, name) {
			continue
		}
		log(">>> Truncating %s", name)
		if err := truncateFile(filepath.Join(destDir, name)); err != nil {
			return fmt.Errorf("failed to truncate %s: %w", name, err)
		}
	}

	// Record this bundle's file list for the next apply. The list holds only
	// manifest file names (no secret content), but keep it owner-only anyway.
	content := ""
	if len(newList) > 0 {
		content = strings.Join(newList, "\n") + "\n"
	}
	// #nosec G306 -- bundle list file holds file names only, inside destDir
	if err := os.WriteFile(listPath, []byte(content), 0o600); err != nil {
		return fmt.Errorf("failed to write bundle list %s: %w", listPath, err)
	}

	// Copy all manifest files into the destination.
	for _, name := range newList {
		src := filepath.Join(manifestsDir, filepath.FromSlash(name))
		dest := filepath.Join(destDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
			return err
		}
		if err := copyFile(src, dest); err != nil {
			return fmt.Errorf("failed to copy %s to %s: %w", src, dest, err)
		}
	}
	return nil
}

func readListFile(path string) ([]string, error) {
	// #nosec G304 -- path is the bundle list file previously written into destDir
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to read bundle list %s: %w", path, err)
	}
	var list []string
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			list = append(list, line)
		}
	}
	return list, nil
}

func truncateFile(path string) error {
	// #nosec G302,G304 -- path is derived from the previously applied bundle list
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

func contains(list []string, item string) bool {
	for _, v := range list {
		if v == item {
			return true
		}
	}
	return false
}

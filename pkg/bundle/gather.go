package bundle

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Renderer renders one pnbapp directory into raw manifest YAML.
type Renderer func(appDir string) ([]byte, error)

// CreateScratch creates a temporary scratch directory with a manifests/
// subdir. The returned cleanup func is always safe to call.
func CreateScratch() (scratch string, cleanup func(), err error) {
	scratch, err = os.MkdirTemp("", "pnbapp-bundle-*")
	cleanup = func() { _ = os.RemoveAll(scratch) }
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("failed to create scratch dir: %w", err)
	}
	// #nosec G301 -- manifests dir inside a 0700 temp scratch dir
	if err = os.Mkdir(filepath.Join(scratch, "manifests"), 0o755); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("failed to create manifests dir: %w", err)
	}
	return scratch, cleanup, nil
}

// ManifestsDir returns the manifests/ subdir of a bundle scratch dir.
func ManifestsDir(scratch string) string {
	return filepath.Join(scratch, "manifests")
}

// isPnbappDir reports whether dir contains a pnbapp config
// (config.yaml or config.sh).
func isPnbappDir(dir string) bool {
	for _, name := range []string{"config.yaml", "config.sh"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

// isManifestFile reports whether the name is a first-level raw manifest file.
func isManifestFile(name string) bool {
	return strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")
}

// Gather collects the bundle contents from sourceDir into a fresh scratch
// dir: first-level *.yaml/*.yml files are copied verbatim, and every
// first-level subdirectory is rendered through render and stored as
// <name>.yaml. Hidden entries are ignored.
//
// It returns the scratch dir, the sorted manifest file paths, and a cleanup
// func (always safe to call, even on error).
func Gather(sourceDir string, render Renderer, logf Logf) (
	string,
	[]string,
	func(),
	error,
) {
	log := logf
	if log == nil {
		log = func(string, ...any) {}
	}

	scratch, cleanup, err := CreateScratch()
	if err != nil {
		return "", nil, func() {}, err
	}
	fail := func(err error) (string, []string, func(), error) {
		cleanup()
		return "", nil, func() {}, err
	}

	manifestsDir := ManifestsDir(scratch)
	var manifestPaths []string

	entries, err := os.ReadDir(sourceDir)
	if err != nil {
		return fail(fmt.Errorf("failed to read source dir %s: %w", sourceDir, err))
	}

	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		switch {
		case entry.IsDir() && isPnbappDir(filepath.Join(sourceDir, name)):
			dest := filepath.Join(manifestsDir, name+".yaml")
			out, err := render(filepath.Join(sourceDir, name))
			if err != nil {
				return fail(fmt.Errorf("failed to render %s: %w", name, err))
			}
			// #nosec G306 -- rendered bundle manifest in a controlled scratch dir
			if err := os.WriteFile(dest, out, 0o600); err != nil {
				return fail(fmt.Errorf("failed to write %s: %w", name, err))
			}
			manifestPaths = append(manifestPaths, dest)
			log(">> Gather: Helm chart %s", name)
		case entry.IsDir():
			// A first-level dir without a pnbapp config (e.g. a local charts/
			// directory) is not a pnbapp and is skipped.
			log(">> Gather: Skipping non-pnbapp dir %s (no config.yaml or config.sh)", name)
		case isManifestFile(name):
			dest := filepath.Join(manifestsDir, name)
			if err := copyFile(filepath.Join(sourceDir, name), dest); err != nil {
				return fail(fmt.Errorf("failed to copy %s: %w", name, err))
			}
			manifestPaths = append(manifestPaths, dest)
			log(">> Gather: Copy %s", name)
		}
	}

	sort.Strings(manifestPaths)
	return scratch, manifestPaths, cleanup, nil
}

// FilesWithSecrets returns the subset of paths that contain at least one
// kind: Secret document. Unparseable files are an error.
func FilesWithSecrets(paths []string) ([]string, error) {
	var withSecrets []string
	for _, path := range paths {
		// #nosec G304 -- paths are the gathered bundle manifest files
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		for _, doc := range splitYAMLDocs(data) {
			kind, err := docKind(doc)
			if err != nil {
				return nil, fmt.Errorf("%s: failed to parse document: %w", path, err)
			}
			if kind == "Secret" {
				withSecrets = append(withSecrets, path)
				break
			}
		}
	}
	return withSecrets, nil
}

func copyFile(src, dest string) error {
	// #nosec G304 -- src and dest are bundle paths inside controlled dirs
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	// #nosec G306,G304 -- copied bundle manifest in a controlled scratch dir
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

// listDirFiles returns the sorted relative paths of all regular files under
// dir.
func listDirFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, relErr := filepath.Rel(dir, path)
			if relErr != nil {
				return relErr
			}
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

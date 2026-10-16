// Package gitref resolves a reference source that may either be a local
// path or a git repository URL. Git URLs are cloned (or updated, when already
// cached) into a per-repository directory under a shared cache directory, and
// the cached checkout is used as the reference source. Cloning and fetching
// rely on the host's git binary, so the user's git credentials and
// authentication (SSH keys, credential helpers, ...) are used as-is.
package gitref

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/panubo/pnbapp/pkg/sys"
)

// IsURL reports whether ref looks like a git repository URL rather than a
// local path. Recognised forms: git@, git://, ssh://, http:// and https://.
func IsURL(ref string) bool {
	return strings.HasPrefix(ref, "git@") ||
		strings.HasPrefix(ref, "git://") ||
		strings.HasPrefix(ref, "ssh://") ||
		strings.HasPrefix(ref, "http://") ||
		strings.HasPrefix(ref, "https://")
}

// DirName derives the cache directory name from a git URL: the last path
// segment with any trailing ".git" suffix stripped (e.g.
// "git@github.com:org/reference-kubernetes.git" -> "reference-kubernetes").
func DirName(ref string) string {
	s := ref
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimRight(s, "/")
	return path.Base(strings.TrimSuffix(s, ".git"))
}

// Resolve returns a local directory that can be used as the reference source
// for ref. Plain paths are returned unchanged. Git URLs are cloned into
// cacheDir/<DirName(ref)>; when that directory is already a git clone it is
// refreshed with "git fetch --prune" and "git pull --ff-only" instead.
func Resolve(ctx context.Context, ref, cacheDir string) (string, error) {
	if !IsURL(ref) {
		return ref, nil
	}

	name := DirName(ref)
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "", fmt.Errorf("cannot derive a cache directory name from git URL %q", ref)
	}
	dir := filepath.Join(cacheDir, name)

	if _, err := os.Stat(dir); err == nil {
		if _, gitErr := os.Stat(filepath.Join(dir, ".git")); gitErr != nil {
			return "", fmt.Errorf(
				"cache directory %s already exists but is not a git clone; remove it and retry",
				dir,
			)
		}
		if _, err := sys.Runner.Run(ctx, "git", "-C", dir, "fetch", "--prune"); err != nil {
			return "", fmt.Errorf("failed to fetch updates for %s: %w", ref, err)
		}
		if _, err := sys.Runner.Run(ctx, "git", "-C", dir, "pull", "--ff-only"); err != nil {
			return "", fmt.Errorf("failed to update cached clone %s: %w", dir, err)
		}
		return dir, nil
	}

	if err := os.MkdirAll(cacheDir, 0o750); err != nil {
		return "", fmt.Errorf("failed to create cache directory %s: %w", cacheDir, err)
	}
	if _, err := sys.Runner.Run(ctx, "git", "clone", "--", ref, dir); err != nil {
		return "", fmt.Errorf("failed to clone %s: %w", ref, err)
	}
	return dir, nil
}

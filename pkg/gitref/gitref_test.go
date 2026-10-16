package gitref

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

func TestIsURL(t *testing.T) {
	tests := []struct {
		ref  string
		want bool
	}{
		{"git@github.com:org/repo.git", true},
		{"git://github.com/org/repo.git", true},
		{"ssh://git@github.com/org/repo.git", true},
		{"https://github.com/org/repo.git", true},
		{"http://example.com/org/repo.git", true},
		{"~/panubo/reference-kubernetes", false},
		{"/home/user/reference-kubernetes", false},
		{".", false},
		{"", false},
		{"git@host:org/repo#branch", true},
	}
	for _, tt := range tests {
		if got := IsURL(tt.ref); got != tt.want {
			t.Errorf("IsURL(%q) = %v, want %v", tt.ref, got, tt.want)
		}
	}
}

func TestDirName(t *testing.T) {
	tests := []struct {
		ref  string
		want string
	}{
		{"git@github.com:org/reference-kubernetes.git", "reference-kubernetes"},
		{"https://github.com/org/repo.git", "repo"},
		{"https://github.com/org/repo", "repo"},
		{"git://host.org/org/repo.git/", "repo"},
		{"https://host.org/repo.git?ref=main", "repo"},
		{"git@host:org/repo#dev", "repo"},
	}
	for _, tt := range tests {
		if got := DirName(tt.ref); got != tt.want {
			t.Errorf("DirName(%q) = %q, want %q", tt.ref, got, tt.want)
		}
	}
}

func TestResolvePlainPath(t *testing.T) {
	p := "/some/local/path"
	got, err := Resolve(context.Background(), p, t.TempDir())
	if err != nil {
		t.Fatalf("Resolve() failed: %v", err)
	}
	if got != p {
		t.Errorf("Resolve() = %q, want %q unchanged", got, p)
	}
}

func TestResolveClone(t *testing.T) {
	r := testutil.NewStubRunner(t)
	cacheDir := t.TempDir()
	ref := "git@github.com:panubo/reference-kubernetes.git"
	wantDir := filepath.Join(cacheDir, "reference-kubernetes")

	r.On("git", func(...string) ([]byte, error) {
		// Simulate a successful clone.
		// #nosec G301 -- test fixture created via t.TempDir
		if err := os.MkdirAll(wantDir, 0o700); err != nil {
			t.Errorf("failed to create fixture: %v", err)
		}
		return nil, nil
	}, "clone")

	got, err := Resolve(context.Background(), ref, cacheDir)
	if err != nil {
		t.Fatalf("Resolve() failed: %v", err)
	}
	if got != wantDir {
		t.Errorf("Resolve() = %q, want %q", got, wantDir)
	}
	if call, ok := r.CallMatching("git", "clone", "--", ref); !ok ||
		len(call.Args) < 2 || call.Args[len(call.Args)-1] != wantDir {
		t.Errorf("expected 'git clone -- %s %s', got calls: %v", ref, wantDir, r.Calls)
	}
}

func TestResolveExistingCloneRefreshes(t *testing.T) {
	r := testutil.NewStubRunner(t)
	cacheDir := t.TempDir()
	ref := "https://github.com/panubo/reference-kubernetes.git"
	dir := filepath.Join(cacheDir, "reference-kubernetes")
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatalf("failed to create fixture: %v", err)
	}

	r.On("git", func(...string) ([]byte, error) { return nil, nil }, "fetch")
	r.On("git", func(...string) ([]byte, error) { return nil, nil }, "pull")

	got, err := Resolve(context.Background(), ref, cacheDir)
	if err != nil {
		t.Fatalf("Resolve() failed: %v", err)
	}
	if got != dir {
		t.Errorf("Resolve() = %q, want %q", got, dir)
	}
	if _, ok := r.CallMatching("git", "-C", dir, "fetch", "--prune"); !ok {
		t.Errorf("expected 'git -C %s fetch --prune', got calls: %v", dir, r.Calls)
	}
	if _, ok := r.CallMatching("git", "-C", dir, "pull", "--ff-only"); !ok {
		t.Errorf("expected 'git -C %s pull --ff-only', got calls: %v", dir, r.Calls)
	}
}

func TestResolveExistingNonGitDirFails(t *testing.T) {
	testutil.NewStubRunner(t)
	cacheDir := t.TempDir()
	dir := filepath.Join(cacheDir, "repo")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("failed to create fixture: %v", err)
	}

	_, err := Resolve(context.Background(), "https://host/repo.git", cacheDir)
	if err == nil {
		t.Fatal("Resolve() succeeded, want error for non-git cache dir")
	}
	if !strings.Contains(err.Error(), "not a git clone") {
		t.Errorf("error = %q, want it to mention the stale cache dir", err)
	}
}

func TestResolveFetchFailure(t *testing.T) {
	r := testutil.NewStubRunner(t)
	cacheDir := t.TempDir()
	dir := filepath.Join(cacheDir, "repo")
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatalf("failed to create fixture: %v", err)
	}

	r.On("git", func(...string) ([]byte, error) {
		return nil, os.ErrInvalid
	}, "fetch")

	if _, err := Resolve(context.Background(), "https://host/repo.git", cacheDir); err == nil {
		t.Fatal("Resolve() succeeded, want error on fetch failure")
	}
}

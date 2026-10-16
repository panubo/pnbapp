package bundle

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeManifests(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		_ = writeFile(filepath.Join(dir, name), content)
	}
}

func TestApply_FreshDest(t *testing.T) {

	manifests := t.TempDir()
	writeManifests(t, manifests, map[string]string{
		"a.yaml": "aaa",
		"b.yaml": "bbb",
	})
	dest := filepath.Join(t.TempDir(), "dest")

	if err := Apply(manifests, dest, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for name, want := range map[string]string{"a.yaml": "aaa", "b.yaml": "bbb"} {
		got, err := readFile(t, filepath.Join(dest, name))
		if err != nil {
			t.Fatalf("missing %s in dest: %v", name, err)
		}
		if got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	list, err := readFile(t, filepath.Join(dest, ListFileName))
	if err != nil {
		t.Fatalf("missing list file: %v", err)
	}
	if list != "a.yaml\nb.yaml\n" {
		t.Errorf("list file = %q", list)
	}
}

func TestApply_TruncatesRemoved(t *testing.T) {

	dest := t.TempDir()
	// Previous bundle state: three files, list recorded.
	writeManifests(t, dest, map[string]string{
		"old.yaml":   "old content",
		"keep.yaml":  "keep content",
		ListFileName: "old.yaml\nkeep.yaml\ngone.yaml\n",
	})
	// gone.yaml was in the old list but never existed as a file in dest.
	_ = os.Remove(filepath.Join(dest, "gone.yaml"))

	// New bundle: keep.yaml and new.yaml only.
	manifests := t.TempDir()
	writeManifests(t, manifests, map[string]string{
		"keep.yaml": "keep v2",
		"new.yaml":  "new content",
	})

	if err := Apply(manifests, dest, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Removed file truncated to zero bytes.
	trimmed, err := readFile(t, filepath.Join(dest, "old.yaml"))
	if err != nil {
		t.Fatalf("old.yaml missing: %v", err)
	}
	if len(trimmed) != 0 {
		t.Errorf("old.yaml not truncated: %q", trimmed)
	}
	// Missing-from-dest but listed file created truncated.
	gone, err := readFile(t, filepath.Join(dest, "gone.yaml"))
	if err != nil {
		t.Fatalf("gone.yaml missing: %v", err)
	}
	if len(gone) != 0 {
		t.Errorf("gone.yaml not truncated: %q", gone)
	}
	// Kept file updated, new file copied.
	keep, _ := readFile(t, filepath.Join(dest, "keep.yaml"))
	if keep != "keep v2" {
		t.Errorf("keep.yaml = %q", keep)
	}
	newF, _ := readFile(t, filepath.Join(dest, "new.yaml"))
	if newF != "new content" {
		t.Errorf("new.yaml = %q", newF)
	}
	// List updated.
	list, _ := readFile(t, filepath.Join(dest, ListFileName))
	if list != "keep.yaml\nnew.yaml\n" {
		t.Errorf("list = %q", list)
	}
}

func TestApply_Idempotent(t *testing.T) {

	manifests := t.TempDir()
	writeManifests(t, manifests, map[string]string{"a.yaml": "aaa"})
	dest := t.TempDir()

	if err := Apply(manifests, dest, nil); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	if err := Apply(manifests, dest, nil); err != nil {
		t.Fatalf("second apply: %v", err)
	}
	data, err := readFile(t, filepath.Join(dest, "a.yaml"))
	if err != nil || data != "aaa" {
		t.Errorf("a.yaml = %q, %v", data, err)
	}
}

func TestApply_NilLogf(t *testing.T) {

	manifests := t.TempDir()
	writeManifests(t, manifests, map[string]string{"a.yaml": "aaa"})
	if err := Apply(manifests, t.TempDir(), nil); err != nil {
		t.Fatalf("unexpected error with nil logf: %v", err)
	}
}

func TestApply_LogsTruncation(t *testing.T) {

	dest := t.TempDir()
	writeManifests(t, dest, map[string]string{
		"old.yaml":   "x",
		ListFileName: "old.yaml\n",
	})
	manifests := t.TempDir()

	var logs []string
	logf := func(format string, args ...any) {
		logs = append(logs, strings.TrimSpace(fmt.Sprintf(format, args...)))
	}
	if err := Apply(manifests, dest, logf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	joined := strings.Join(logs, " ")
	if !strings.Contains(joined, "Truncating old.yaml") {
		t.Errorf("expected truncation log, got %q", joined)
	}
}

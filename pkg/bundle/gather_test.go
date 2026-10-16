package bundle

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupSource(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	_ = writeFile(src+"/raw1.yaml", "apiVersion: v1\nkind: ConfigMap\n")
	_ = writeFile(src+"/raw2.yml", "apiVersion: v1\nkind: Service\n")
	_ = writeFile(src+"/readme.txt", "not a manifest\n")
	_ = writeFile(src+"/.hidden.yaml", "hidden\n")
	if err := os.Mkdir(src+"/.hiddendir", 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(src+"/app1", 0o750); err != nil {
		t.Fatal(err)
	}
	_ = writeFile(src+"/app1/config.yaml", "chart: app1\n")
	if err := os.Mkdir(src+"/app2", 0o750); err != nil {
		t.Fatal(err)
	}
	_ = writeFile(src+"/app2/config.yaml", "chart: app2\n")
	// A first-level dir that is NOT a pnbapp (e.g. local charts/) must be skipped.
	if err := os.Mkdir(src+"/charts", 0o750); err != nil {
		t.Fatal(err)
	}
	_ = writeFile(src+"/charts/Chart.yaml", "apiVersion: v2\nname: mychart\n")
	return src
}

func TestGather(t *testing.T) {

	src := setupSource(t)

	rendered := map[string]bool{}
	render := func(appDir string) ([]byte, error) {
		name := filepath.Base(appDir)
		rendered[name] = true
		return []byte("rendered: " + name + "\n"), nil
	}

	scratch, paths, cleanup, err := Gather(src, render, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer cleanup()

	manifestsDir := ManifestsDir(scratch)

	// Rendered apps
	for _, app := range []string{"app1", "app2"} {
		data, err := readFile(t, filepath.Join(manifestsDir, app+".yaml"))
		if err != nil {
			t.Fatalf("missing rendered %s.yaml: %v", app, err)
		}
		if data != "rendered: "+app+"\n" {
			t.Errorf("unexpected rendered content for %s: %q", app, data)
		}
		if !rendered[app] {
			t.Errorf("renderer not called for %s", app)
		}
	}

	// Copied raw manifests
	for _, f := range []string{"raw1.yaml", "raw2.yml"} {
		data, err := readFile(t, filepath.Join(manifestsDir, f))
		if err != nil {
			t.Fatalf("missing copied %s: %v", f, err)
		}
		want, err := readFile(t, filepath.Join(src, f))
		if err != nil {
			t.Fatal(err)
		}
		if data != want {
			t.Errorf("%s content mismatch", f)
		}
	}

	// Ignored entries
	for _, f := range []string{"readme.txt", ".hidden.yaml", ".hiddendir", "charts.yaml"} {
		if _, err := os.Stat(filepath.Join(manifestsDir, f)); !os.IsNotExist(err) {
			t.Errorf("%s should not be in the bundle", f)
		}
	}
	// The non-pnbapp charts/ dir must not be rendered into charts.yaml.
	if rendered["charts"] {
		t.Error("renderer must not be called for non-pnbapp dirs")
	}

	// Returned paths: sorted, all under the manifests dir
	wantPaths := []string{
		"app1.yaml", "app2.yaml", "raw1.yaml", "raw2.yml",
	}
	for i, p := range paths {
		if filepath.Base(p) != wantPaths[i] {
			t.Errorf("paths[%d] = %s, want %s (all: %v)", i, filepath.Base(p), wantPaths[i], paths)
		}
	}
	if len(paths) != len(wantPaths) {
		t.Errorf("expected %d manifest paths, got %v", len(wantPaths), paths)
	}

	// Cleanup removes the scratch dir
	cleanup()
	if _, err := os.Stat(scratch); !os.IsNotExist(err) {
		t.Error("scratch dir was not cleaned up")
	}
}

func TestGather_RenderError(t *testing.T) {

	src := setupSource(t)
	render := func(string) ([]byte, error) {
		return nil, errors.New("render failed")
	}

	_, _, cleanup, err := Gather(src, render, nil)
	if err == nil || !strings.Contains(err.Error(), "render failed") {
		t.Fatalf("expected render error, got %v", err)
	}
	// On error the scratch dir must already be cleaned up; this is a no-op
	// safety net.
	cleanup()
}

func TestGather_SourceMissing(t *testing.T) {

	_, _, cleanup, err := Gather("/nonexistent/path", nil, nil)
	if err == nil {
		t.Fatal("expected error for missing source dir")
	}
	cleanup()
}

func TestCreateScratch(t *testing.T) {

	scratch, cleanup, err := CreateScratch()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer cleanup()

	info, err := os.Stat(ManifestsDir(scratch))
	if err != nil || !info.IsDir() {
		t.Errorf("manifests dir missing: %v", err)
	}
	cleanup()
	if _, err := os.Stat(scratch); !os.IsNotExist(err) {
		t.Error("scratch dir not removed")
	}
}

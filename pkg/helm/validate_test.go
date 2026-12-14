package helm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
	"github.com/panubo/pnbapp/pkg/app"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("failed to create parent dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write %s: %v", path, err)
	}
}

func TestResolveChartSource(t *testing.T) {
	t.Run("HTTP repository", func(t *testing.T) {
		cfg := &app.Config{
			Chart:          "mychart",
			RepoURL:        "https://example.com/charts",
			TargetRevision: "1.2.3",
		}
		src, err := ResolveChartSource(context.Background(), "/app", cfg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if src.Name != "mychart" || src.RepoURL != "https://example.com/charts" ||
			src.Version != "1.2.3" || src.Local {
			t.Errorf("unexpected source: %+v", src)
		}
	})

	t.Run("OCI repository", func(t *testing.T) {
		cfg := &app.Config{Chart: "mychart", RepoURL: "registry.example.com/charts"}
		src, err := ResolveChartSource(context.Background(), "/app", cfg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if src.Name != "oci://registry.example.com/charts/mychart" ||
			src.RepoURL != "" || src.Version != "HEAD" || src.Local {
			t.Errorf("unexpected source: %+v", src)
		}
	})

	t.Run("local chart", func(t *testing.T) {
		repoDir := t.TempDir()
		writeFile(t, filepath.Join(repoDir, "charts", "mychart", "Chart.yaml"), "name: mychart\n")
		testutil.NewStubRunner(t).On(
			"git",
			func(...string) ([]byte, error) { return []byte(repoDir), nil },
			"rev-parse", "--show-toplevel",
		)

		src, err := ResolveChartSource(
			context.Background(),
			filepath.Join(repoDir, "apps", "myapp"),
			&app.Config{Chart: "mychart"},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantPath := filepath.Join(repoDir, "charts", "mychart")
		if !src.Local || src.Path != wantPath || src.Version != "HEAD" {
			t.Errorf("unexpected source: %+v", src)
		}
	})

	t.Run("local chart missing", func(t *testing.T) {
		repoDir := t.TempDir()
		testutil.NewStubRunner(t).On(
			"git",
			func(...string) ([]byte, error) { return []byte(repoDir), nil },
			"rev-parse", "--show-toplevel",
		)

		_, err := ResolveChartSource(
			context.Background(),
			filepath.Join(repoDir, "apps", "myapp"),
			&app.Config{Chart: "missing"},
		)
		if err == nil {
			t.Fatal("expected error for missing local chart, got nil")
		}
		if !strings.Contains(err.Error(), "target chart doesn't exist at local path") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("git resolution failure", func(t *testing.T) {
		testutil.NewStubRunner(t).On(
			"git",
			func(...string) ([]byte, error) { return nil, errors.New("not a git repository") },
			"rev-parse", "--show-toplevel",
		)

		_, err := ResolveChartSource(context.Background(), "/app", &app.Config{Chart: "mychart"})
		if err == nil {
			t.Fatal("expected error for git failure, got nil")
		}
		if !strings.Contains(err.Error(), "failed to resolve git toplevel") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestVerifyChartExists_Local(t *testing.T) {
	t.Run("valid chart", func(t *testing.T) {
		chartDir := t.TempDir()
		writeFile(t, filepath.Join(chartDir, "Chart.yaml"), "name: mychart\n")
		if err := VerifyChartExists(
			context.Background(),
			ChartSource{Local: true, Path: chartDir},
		); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("missing Chart.yaml", func(t *testing.T) {
		err := VerifyChartExists(
			context.Background(),
			ChartSource{Local: true, Path: t.TempDir()},
		)
		if err == nil || !strings.Contains(err.Error(), "missing Chart.yaml") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("not a directory", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "chart.tgz")
		writeFile(t, path, "not a dir")
		err := VerifyChartExists(context.Background(), ChartSource{Local: true, Path: path})
		if err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestVerifyChartExists_Remote(t *testing.T) {
	runner := testutil.NewStubRunner(t).On("helm", func(...string) ([]byte, error) {
		return []byte("name: mychart\nversion: 1.2.3\n"), nil
	}, "show", "chart")

	err := VerifyChartExists(context.Background(), ChartSource{
		Name:    "mychart",
		RepoURL: "https://example.com/charts",
		Version: "1.2.3",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	call, ok := runner.CallMatching("helm", "show", "chart")
	if !ok {
		t.Fatal("expected helm show chart call")
	}
	for _, want := range []string{
		"mychart",
		"--repo",
		"https://example.com/charts",
		"--version",
		"1.2.3",
		"--devel",
	} {
		if !containsArg(call.Args, want) {
			t.Errorf("show chart args missing %q: %v", want, call.Args)
		}
	}
}

func TestVerifyChartExists_RemoteMissing(t *testing.T) {
	testutil.NewStubRunner(t).On("helm", func(...string) ([]byte, error) {
		return nil, errors.New(`chart "mychart" version "1.2.3" not found`)
	}, "show", "chart")

	err := VerifyChartExists(context.Background(), ChartSource{
		Name:    "mychart",
		RepoURL: "https://example.com/charts",
		Version: "1.2.3",
	})
	if err == nil {
		t.Fatal("expected error for missing chart, got nil")
	}
	if !strings.Contains(err.Error(), "does not exist") ||
		!strings.Contains(err.Error(), "not found") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestVerifyChartExists_OCI(t *testing.T) {
	runner := testutil.NewStubRunner(t).On("helm", func(...string) ([]byte, error) {
		return []byte("name: mychart\n"), nil
	}, "show", "chart")

	err := VerifyChartExists(context.Background(), ChartSource{
		Name:    "oci://registry.example.com/charts/mychart",
		Version: "1.2.3",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	call, ok := runner.CallMatching("helm", "show", "chart")
	if !ok {
		t.Fatal("expected helm show chart call")
	}
	if containsArg(call.Args, "--repo") {
		t.Errorf("OCI call should not include --repo: %v", call.Args)
	}
	if !containsArg(call.Args, "oci://registry.example.com/charts/mychart") {
		t.Errorf("OCI call missing chart ref: %v", call.Args)
	}
}

func TestValuesFiles(t *testing.T) {
	appDir := t.TempDir()
	writeFile(t, filepath.Join(appDir, "values.yaml"), "a: 1\n")
	writeFile(t, filepath.Join(appDir, "values-base.yaml"), "a: 0\n")
	writeFile(t, filepath.Join(appDir, "secrets.yaml"), "a: 2\n")
	writeFile(t, filepath.Join(appDir, "extra.yaml"), "a: 3\n")

	cfg := &app.Config{ExtraValues: []string{"extra.yaml"}}
	files, err := ValuesFiles(appDir, cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{
		filepath.Join(appDir, "values-base.yaml"),
		filepath.Join(appDir, "values.yaml"),
		filepath.Join(appDir, "secrets.yaml"),
		filepath.Join(appDir, "extra.yaml"),
	}
	if len(files) != len(want) {
		t.Fatalf("expected %d files, got %d: %v", len(want), len(files), files)
	}
	for i := range want {
		if files[i] != want[i] {
			t.Errorf("file[%d] = %q, want %q", i, files[i], want[i])
		}
	}
}

func TestValuesFiles_ExtraMissing(t *testing.T) {
	appDir := t.TempDir()
	_, err := ValuesFiles(appDir, &app.Config{ExtraValues: []string{"missing.yaml"}})
	if err == nil {
		t.Fatal("expected error for missing extraValues file, got nil")
	}
	if !strings.Contains(err.Error(), "extraValues file does not exist") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestExtrasFiles(t *testing.T) {
	appDir := t.TempDir()
	writeFile(t, filepath.Join(appDir, "extras", "one.yaml"), "kind: ConfigMap\n")
	writeFile(t, filepath.Join(appDir, "extras", "nested", "two.yaml"), "kind: Secret\n")

	if files := ExtrasFiles(appDir, &app.Config{}); len(files) != 0 {
		t.Errorf("expected no extras when extrasDir is unset, got: %v", files)
	}

	enabled := true
	files := ExtrasFiles(appDir, &app.Config{ExtrasDir: &enabled})
	if len(files) != 1 || files[0] != filepath.Join(appDir, "extras", "one.yaml") {
		t.Errorf("unexpected extras files: %v", files)
	}
}

func TestResolveLegacyChartSource(t *testing.T) {
	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, "apps", "myapp")
	testutil.NewStubRunner(t).On("git", func(...string) ([]byte, error) {
		return []byte(repoDir), nil
	}, "rev-parse", "--show-toplevel")

	t.Run("default chart path", func(t *testing.T) {
		src, err := ResolveLegacyChartSource(
			context.Background(), appDir, &app.LegacyConfig{ChartVersion: "1.2.3"},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := filepath.Join(repoDir, "charts", "myapp")
		if !src.Local || src.Path != want || src.Version != "1.2.3" {
			t.Errorf("unexpected source: %+v", src)
		}
	})

	t.Run("explicit chart path", func(t *testing.T) {
		chartPath := filepath.Join(repoDir, "vendor", "mychart")
		src, err := ResolveLegacyChartSource(
			context.Background(),
			appDir,
			&app.LegacyConfig{ChartName: chartPath},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !src.Local || src.Path != chartPath {
			t.Errorf("unexpected source: %+v", src)
		}
	})

	t.Run("relative local chart path", func(t *testing.T) {
		src, err := ResolveLegacyChartSource(
			context.Background(),
			appDir,
			&app.LegacyConfig{ChartName: "../../charts/mychart"},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := filepath.Clean(filepath.Join(appDir, "../../charts/mychart"))
		if !src.Local || src.Path != want {
			t.Errorf("unexpected source: %+v", src)
		}
	})

	t.Run("remote repo reference", func(t *testing.T) {
		src, err := ResolveLegacyChartSource(
			context.Background(),
			appDir,
			&app.LegacyConfig{ChartName: "panubo/staticsite", ChartVersion: "1.2.3"},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if src.Local || src.Name != "panubo/staticsite" || src.Version != "1.2.3" {
			t.Errorf("unexpected source: %+v", src)
		}
	})

	t.Run("remote OCI reference", func(t *testing.T) {
		src, err := ResolveLegacyChartSource(
			context.Background(),
			appDir,
			&app.LegacyConfig{ChartName: "oci://registry.example.com/charts/mychart"},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if src.Local || src.Name != "oci://registry.example.com/charts/mychart" {
			t.Errorf("unexpected source: %+v", src)
		}
	})
}

func containsArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

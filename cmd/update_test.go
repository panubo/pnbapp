package cmd

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

// newUpdateEnv creates a reference source and a local pnbapp in a temp dir.
// It returns the local app dir, the reference root dir, and the local
// config.yaml content.
func newUpdateEnv(t *testing.T) (string, string, string) {
	t.Helper()

	root := t.TempDir()
	appDir := filepath.Join(root, "apps", "argocd")
	refDir := filepath.Join(root, "reference-kubernetes", "apps", "argocd")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatalf("failed to create app dir: %v", err)
	}
	if err := os.MkdirAll(refDir, 0o700); err != nil {
		t.Fatalf("failed to create reference dir: %v", err)
	}

	localConfig := `x-pnb-ref: apps/argocd
chart: argocd
destNamespace: local-ns
labels:
  team: local-team
`
	refConfig := `chart: argocd
releaseName: ref-release
labels:
  team: ref-team
`
	// #nosec G306 -- test fixture file inside t.TempDir
	if err := os.WriteFile(
		filepath.Join(appDir, "config.yaml"),
		[]byte(localConfig),
		0o600,
	); err != nil {
		t.Fatalf("failed to write local config: %v", err)
	}
	// #nosec G306 -- test fixture file inside t.TempDir
	if err := os.WriteFile(
		filepath.Join(refDir, "config.yaml"),
		[]byte(refConfig),
		0o600,
	); err != nil {
		t.Fatalf("failed to write reference config: %v", err)
	}
	// #nosec G306 -- test fixture file inside t.TempDir
	if err := os.WriteFile(
		filepath.Join(refDir, "values-base.yaml"),
		[]byte("refBase: true\n"),
		0o600,
	); err != nil {
		t.Fatalf("failed to write reference values-base: %v", err)
	}

	return appDir, filepath.Join(root, "reference-kubernetes"), localConfig
}

func TestUpdateCmdHelp(t *testing.T) {
	help := (&UpdateCmd{}).Help()
	if help == "" {
		t.Fatal("expected non-empty help text")
	}
	for _, want := range []string{
		"Description:",
		"Prerequisites:",
		"Examples:",
		"x-pnb-ref",
		"--ref",
		"--ref-cache",
		"git",
		"-r",
		"Recursively",
		"values-base.yaml",
		"pnbapp update",
		"Next steps:",
		"pnbapp diff git",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help text missing %q", want)
		}
	}
}

func TestUpdateCmdRun_Success(t *testing.T) {
	appDir, refRoot, originalConfig := newUpdateEnv(t)

	var stdout strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir}, Ref: refRoot}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("Run() failed: %v", err)
	}

	// #nosec G304 -- test fixture inside t.TempDir
	merged, err := os.ReadFile(filepath.Join(appDir, "config.yaml"))
	if err != nil {
		t.Fatalf("failed to read updated config.yaml: %v", err)
	}
	mergedStr := string(merged)

	// Reference takes priority on conflicts.
	if !strings.Contains(mergedStr, "releaseName: ref-release") {
		t.Errorf("merged config missing reference releaseName:\n%s", mergedStr)
	}
	// Local-only keys are preserved.
	if !strings.Contains(mergedStr, "destNamespace: local-ns") {
		t.Errorf("merged config missing local-only destNamespace:\n%s", mergedStr)
	}
	if !strings.Contains(mergedStr, "team: ref-team") {
		t.Errorf("merged config should carry reference label value:\n%s", mergedStr)
	}
	if !strings.Contains(mergedStr, "x-pnb-ref: apps/argocd") {
		t.Errorf("merged config lost x-pnb-ref:\n%s", mergedStr)
	}

	// values-base.yaml was replaced with the reference copy.
	// #nosec G304 -- test fixture inside t.TempDir
	base, err := os.ReadFile(filepath.Join(appDir, "values-base.yaml"))
	if err != nil {
		t.Fatalf("failed to read updated values-base.yaml: %v", err)
	}
	if string(base) != "refBase: true\n" {
		t.Errorf("values-base.yaml = %q, want reference content", string(base))
	}

	if !strings.Contains(stdout.String(), "ok") ||
		!strings.Contains(stdout.String(), "config.yaml updated") {
		t.Errorf("stdout = %q, want 'ok' status with config update", stdout.String())
	}
	if !strings.Contains(stdout.String(), "values-base.yaml replaced") {
		t.Errorf("stdout = %q, want values-base replace detail", stdout.String())
	}
	_ = originalConfig
}

func TestUpdateCmdRun_DryRun(t *testing.T) {
	appDir, refRoot, originalConfig := newUpdateEnv(t)

	var stderr strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir}, Ref: refRoot}).Run(
		&Globals{DryRun: true, Stdout: io.Discard, Stderr: &stderr})
	if err != nil {
		t.Fatalf("Run() failed: %v", err)
	}

	// Files must be untouched.
	// #nosec G304 -- test fixture inside t.TempDir
	updated, err := os.ReadFile(filepath.Join(appDir, "config.yaml"))
	if err != nil {
		t.Fatalf("failed to read config.yaml: %v", err)
	}
	if string(updated) != originalConfig {
		t.Errorf("dryrun modified config.yaml:\n%s", string(updated))
	}
	if _, err := os.Stat(filepath.Join(appDir, "values-base.yaml")); !os.IsNotExist(err) {
		t.Error("dryrun should not have created values-base.yaml")
	}

	// The merged preview must be shown.
	if !strings.Contains(stderr.String(), "[Dryrun]") {
		t.Errorf("stderr = %q, want dryrun preview", stderr.String())
	}
	if !strings.Contains(stderr.String(), "releaseName: ref-release") {
		t.Errorf("dryrun preview missing merged reference value:\n%s", stderr.String())
	}
}

func TestUpdateCmdRun_PathIsConfigFile(t *testing.T) {
	appDir, refRoot, _ := newUpdateEnv(t)

	var stdout strings.Builder
	err := (&UpdateCmd{Paths: []string{filepath.Join(appDir, "config.yaml")}, Ref: refRoot}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("Run() with config.yaml path failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(appDir, "values-base.yaml")); err != nil {
		t.Errorf("expected values-base.yaml to be written: %v", err)
	}
}

func TestUpdateCmdRun_MissingPnbRef(t *testing.T) {
	root := t.TempDir()
	appDir := filepath.Join(root, "app")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatalf("failed to create app dir: %v", err)
	}
	// #nosec G306 -- test fixture file inside t.TempDir
	if err := os.WriteFile(
		filepath.Join(appDir, "config.yaml"),
		[]byte("chart: mychart\n"),
		0o600,
	); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	var stdout strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir}, Ref: root}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("missing x-pnb-ref must be skipped, not failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "skipped") ||
		!strings.Contains(stdout.String(), "no x-pnb-ref found in config.yaml") {
		t.Errorf("stdout = %q, want skipped status with x-pnb-ref detail", stdout.String())
	}
}

func TestUpdateCmdRun_MultipleAppsWithSkipped(t *testing.T) {
	appDir, refRoot, _ := newUpdateEnv(t)

	// A second app without x-pnb-ref is skipped, not failed.
	root := t.TempDir()
	skipApp := filepath.Join(root, "skipapp")
	if err := os.MkdirAll(skipApp, 0o700); err != nil {
		t.Fatalf("failed to create skipapp: %v", err)
	}
	// #nosec G306 -- test fixture file inside t.TempDir
	_ = os.WriteFile(filepath.Join(skipApp, "config.yaml"),
		[]byte("chart: skipapp\n"), 0o600)

	var stdout strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir, skipApp}, Ref: refRoot}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("skipped apps must not fail the run: %v", err)
	}
	if !strings.Contains(stdout.String(), "1 skipped, 0 failed") {
		t.Errorf("stdout = %q, want summary counting the skipped app", stdout.String())
	}
}

func TestUpdateCmdRun_ReferenceAppNotFound(t *testing.T) {
	appDir, refRoot, _ := newUpdateEnv(t)

	// Point the app at a reference app that does not exist.
	appCfg := filepath.Join(appDir, "config.yaml")
	// #nosec G304 -- test fixture inside t.TempDir
	original, err := os.ReadFile(appCfg)
	if err != nil {
		t.Fatalf("failed to read config: %v", err)
	}
	// #nosec G306 -- test fixture file inside t.TempDir
	if err := os.WriteFile(
		appCfg,
		[]byte("x-pnb-ref: apps/does-not-exist\nchart: argocd\n"),
		0o600,
	); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}
	t.Cleanup(func() {
		// #nosec G703,G306 -- test fixture inside t.TempDir
		_ = os.WriteFile(appCfg, original, 0o600)
	})

	var stdout strings.Builder
	err = (&UpdateCmd{Paths: []string{appDir}, Ref: refRoot}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected non-zero exit for a missing reference app")
	}
	if !strings.Contains(stdout.String(), "not found in reference") {
		t.Errorf("stdout = %q, want 'not found in reference' detail", stdout.String())
	}
}

func TestUpdateCmdRun_ReferenceAppDirWithoutConfig(t *testing.T) {
	appDir, refRoot, _ := newUpdateEnv(t)

	// The reference directory exists but has no config.yaml; it must produce
	// the same "not found in reference" error as a missing directory.
	emptyRefApp := filepath.Join(refRoot, "apps", "no-config")
	if err := os.MkdirAll(emptyRefApp, 0o700); err != nil {
		t.Fatalf("failed to create empty reference app: %v", err)
	}
	appCfg := filepath.Join(appDir, "config.yaml")
	// #nosec G306 -- test fixture file inside t.TempDir
	if err := os.WriteFile(
		appCfg,
		[]byte("x-pnb-ref: apps/no-config\nchart: argocd\n"),
		0o600,
	); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	var stdout strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir}, Ref: refRoot}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected non-zero exit for a reference app without config.yaml")
	}
	if !strings.Contains(stdout.String(), "not found in reference") {
		t.Errorf("stdout = %q, want 'not found in reference' detail", stdout.String())
	}
}

func TestUpdateCmdRun_NoChanges(t *testing.T) {
	// Build a local app that is byte-identical to the reference app, so the
	// merge result equals the local config and values-base is unchanged.
	appDir, refRoot := newIdenticalUpdateApp(t)

	var stdout strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir}, Ref: refRoot}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("Run() failed: %v", err)
	}

	out := stdout.String()
	if !strings.Contains(out, "ok") || !strings.Contains(out, "up to date") {
		t.Errorf("stdout = %q, want single 'ok ... up to date' line", out)
	}
	statusLine := strings.SplitN(out, "\n", 2)[0]
	if strings.Contains(statusLine, "updated") || strings.Contains(statusLine, "replaced") {
		t.Errorf("status line = %q, must not report writes for an unchanged app", statusLine)
	}
}

func TestUpdateCmdRun_DryRunNoChanges(t *testing.T) {
	appDir, refRoot := newIdenticalUpdateApp(t)

	var stderr strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir}, Ref: refRoot}).Run(
		&Globals{DryRun: true, Stdout: io.Discard, Stderr: &stderr})
	if err != nil {
		t.Fatalf("Run() failed: %v", err)
	}
	if !strings.Contains(stderr.String(), "no changes required") {
		t.Errorf("stderr = %q, want no-changes notice", stderr.String())
	}
}

// newIdenticalUpdateApp creates a local pnbapp that is byte-identical to its
// reference counterpart, for use by the no-change tests.
func newIdenticalUpdateApp(t *testing.T) (string, string) {
	t.Helper()
	appDir, refRoot, _ := newUpdateEnv(t)
	refApp := filepath.Join(refRoot, "apps", "argocd")
	for _, name := range []string{"config.yaml", "values-base.yaml"} {
		src, err := os.ReadFile(
			// #nosec G304 -- test fixture inside t.TempDir
			filepath.Join(refApp, name))
		if err != nil {
			t.Fatalf("failed to read %s: %v", name, err)
		}
		if name == "config.yaml" {
			// The local copy keeps its x-pnb-ref marker so the reference can be
			// resolved; the reference copy itself does not carry it.
			src = append([]byte("x-pnb-ref: apps/argocd\n"), src...)
		}
		// #nosec G703,G306 -- test fixture inside t.TempDir
		if err := os.WriteFile(filepath.Join(appDir, name), src, 0o600); err != nil {
			t.Fatalf("failed to write %s: %v", name, err)
		}
	}
	return appDir, refRoot
}

func TestUpdateCmdRun_MissingAppPath(t *testing.T) {
	_, refRoot, _ := newUpdateEnv(t)

	err := (&UpdateCmd{Paths: []string{"/nonexistent/path"}, Ref: refRoot}).Run(
		&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Error("expected error for missing path")
	}
}

func TestUpdateCmdRun_MergedConfigInvalidUnknownField(t *testing.T) {
	appDir, refRoot, originalConfig := newUpdateEnv(t)

	// Add an unknown top-level field to the reference config; the merge result
	// must fail strict validation and nothing may be written.
	refCfgPath := filepath.Join(refRoot, "apps", "argocd", "config.yaml")
	refCfg, err := os.ReadFile(
		// #nosec G304 -- test fixture inside t.TempDir
		refCfgPath)
	if err != nil {
		t.Fatalf("failed to read reference config: %v", err)
	}
	// #nosec G703 -- test fixture path inside t.TempDir
	if err := os.WriteFile(
		refCfgPath,
		append(refCfg, []byte("bogusField: true\n")...),
		0o600, // #nosec G306 -- test fixture file
	); err != nil {
		t.Fatalf("failed to write reference config: %v", err)
	}

	var stdout strings.Builder
	err = (&UpdateCmd{Paths: []string{appDir}, Ref: refRoot}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected non-zero exit for an invalid merged config")
	}
	if !strings.Contains(stdout.String(), "failed validation") {
		t.Errorf("stdout = %q, want merged config validation detail", stdout.String())
	}

	// The local app must be completely untouched.
	// #nosec G304 -- test fixture inside t.TempDir
	localCfg, err := os.ReadFile(filepath.Join(appDir, "config.yaml"))
	if err != nil {
		t.Fatalf("failed to read local config: %v", err)
	}
	if string(localCfg) != originalConfig {
		t.Error("invalid merged config must not be written to the local app")
	}
	if _, err := os.Stat(filepath.Join(appDir, "values-base.yaml")); !os.IsNotExist(err) {
		t.Error("invalid merged config must not trigger other file updates")
	}
}

func TestUpdateCmdRun_MergedConfigMissingChart(t *testing.T) {
	appDir, refRoot, _ := newUpdateEnv(t)

	// A reference that empties the required 'chart' field: the reference wins
	// the merge, so the merged config must fail the 'chart' requirement.
	refCfgPath := filepath.Join(refRoot, "apps", "argocd", "config.yaml")
	// #nosec G306 -- test fixture file inside t.TempDir
	if err := os.WriteFile(refCfgPath, []byte("chart: \"\"\n"), 0o600); err != nil {
		t.Fatalf("failed to write reference config: %v", err)
	}

	var stdout strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir}, Ref: refRoot}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected non-zero exit for an invalid merged config")
	}
	if !strings.Contains(stdout.String(), "failed validation") {
		t.Errorf("stdout = %q, want merged config validation detail", stdout.String())
	}
}

func TestUpdateCmdRun_NoValuesBaseInReference(t *testing.T) {
	appDir, refRoot, _ := newUpdateEnv(t)

	// Remove the reference values-base.yaml; the local one should be kept.
	if err := os.Remove(filepath.Join(refRoot, "apps", "argocd", "values-base.yaml")); err != nil {
		t.Fatalf("failed to remove reference values-base: %v", err)
	}
	localBase := filepath.Join(appDir, "values-base.yaml")
	// #nosec G306 -- test fixture file inside t.TempDir
	if err := os.WriteFile(localBase, []byte("localBase: true\n"), 0o600); err != nil {
		t.Fatalf("failed to write local values-base: %v", err)
	}

	var stdout strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir}, Ref: refRoot}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("Run() failed: %v", err)
	}

	// #nosec G304 -- test fixture inside t.TempDir
	base, err := os.ReadFile(localBase)
	if err != nil {
		t.Fatalf("failed to read values-base.yaml: %v", err)
	}
	if string(base) != "localBase: true\n" {
		t.Errorf("values-base.yaml = %q, want local content untouched", string(base))
	}
	if !strings.Contains(stdout.String(), "values-base.yaml skipped (not in reference)") {
		t.Errorf("stdout = %q, want values-base skip notice", stdout.String())
	}
}

func TestUpdateCmdRun_LocalConfigInvalid(t *testing.T) {
	appDir, refRoot, _ := newUpdateEnv(t)

	// A config.yaml with a duplicate top-level key fails strict decoding; the
	// error must be summarised rather than dumping the YAML error.
	appCfg := filepath.Join(appDir, "config.yaml")
	// #nosec G306 -- test fixture file inside t.TempDir
	if err := os.WriteFile(
		appCfg,
		[]byte("x-pnb-ref: apps/argocd\nchart: argocd\nreleaseName: a\nreleaseName: b\n"),
		0o600,
	); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	var stdout strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir}, Ref: refRoot}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected non-zero exit for an invalid local config")
	}
	want := "failed validation (check config.yaml with pnbapp validate)"
	if !strings.Contains(stdout.String(), want) {
		t.Errorf("stdout = %q, want summarised error %q", stdout.String(), want)
	}
}

func TestUpdateCmdRun_MultipleApps(t *testing.T) {
	// Two independent app/reference environments, updated in one invocation.
	appDir1, refRoot1, _ := newUpdateEnv(t)
	appDir2, _, _ := newUpdateEnv(t)

	var stdout strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir2, appDir1}, Ref: refRoot1}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("Run() failed: %v", err)
	}

	// app1 uses its own reference (via --ref); app2's x-pnb-ref also resolves
	// under refRoot1 (same layout), so both should be updated.
	for name, appDir := range map[string]string{"app1": appDir1, "app2": appDir2} {
		// #nosec G304 -- test fixture inside t.TempDir
		cfg, err := os.ReadFile(filepath.Join(appDir, "config.yaml"))
		if err != nil {
			t.Fatalf("failed to read %s config: %v", name, err)
		}
		if !strings.Contains(string(cfg), "releaseName: ref-release") {
			t.Errorf("%s config not updated:\n%s", name, cfg)
		}
	}

	// Multiple targets: one line per app plus a summary.
	if strings.Count(stdout.String(), "ok") != 2 ||
		!strings.Contains(stdout.String(), "Success: 2 app(s)") {
		t.Errorf("stdout = %q, want two status lines and a summary", stdout.String())
	}
}

func TestUpdateCmdRun_AlignedColumns(t *testing.T) {
	// An 'ok' app and a 'skipped' app: the detail column must start at the
	// same offset on every line (status column width is data-derived).
	appDir, refRoot := newIdenticalUpdateApp(t)

	root := t.TempDir()
	skipApp := filepath.Join(root, "skipapp")
	if err := os.MkdirAll(skipApp, 0o700); err != nil {
		t.Fatalf("failed to create skipapp: %v", err)
	}
	// #nosec G306 -- test fixture file inside t.TempDir
	_ = os.WriteFile(filepath.Join(skipApp, "config.yaml"),
		[]byte("chart: skipapp\n"), 0o600)

	var stdout strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir, skipApp}, Ref: refRoot}).Run(
		&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("Run() failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) < 2 {
		t.Fatalf("stdout = %q, want at least two status lines", stdout.String())
	}
	// The Summary line starts with 'Summary:'; use the first two lines.
	detailIdx := make([]int, 2)
	for i, marker := range []string{"up to date", "no x-pnb-ref found in config.yaml"} {
		idx := strings.Index(lines[i], marker)
		if idx < 0 {
			t.Fatalf("line %d = %q, missing %q", i+1, lines[i], marker)
		}
		detailIdx[i] = idx
	}
	if detailIdx[0] != detailIdx[1] {
		t.Errorf("detail column misaligned: %q at %d, %q at %d",
			lines[0], detailIdx[0], lines[1], detailIdx[1])
	}
}

func TestUpdateCmdRun_RecursiveSearch(t *testing.T) {
	root := t.TempDir()
	cluster := filepath.Join(root, "apps", "cluster1")
	refRoot := filepath.Join(root, "reference")

	// myapp: a real pnbapp with an extras/ subdir that ALSO contains a
	// config.yaml; the search must stop at myapp and never see the inner one.
	myapp := filepath.Join(cluster, "myapp")
	inner := filepath.Join(myapp, "extras", "inner")
	other := filepath.Join(cluster, "other")
	refMyapp := filepath.Join(refRoot, "apps", "myapp")
	refOther := filepath.Join(refRoot, "apps", "other")

	for _, dir := range []string{myapp, inner, other, refMyapp, refOther} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("failed to create %s: %v", dir, err)
		}
	}

	// #nosec G306 -- test fixture file inside t.TempDir
	_ = os.WriteFile(filepath.Join(myapp, "config.yaml"),
		[]byte("x-pnb-ref: apps/myapp\nchart: myapp\n"), 0o600)
	// #nosec G306 -- test fixture file inside t.TempDir
	_ = os.WriteFile(filepath.Join(inner, "config.yaml"),
		[]byte("chart: inner-must-not-be-touched\n"), 0o600)
	// #nosec G306 -- test fixture file inside t.TempDir
	_ = os.WriteFile(filepath.Join(other, "config.yaml"),
		[]byte("x-pnb-ref: apps/other\nchart: other\n"), 0o600)
	// #nosec G306 -- test fixture file inside t.TempDir
	_ = os.WriteFile(filepath.Join(refMyapp, "config.yaml"),
		[]byte("chart: myapp\nreleaseName: ref-myapp\n"), 0o600)
	// #nosec G306 -- test fixture file inside t.TempDir
	_ = os.WriteFile(filepath.Join(refOther, "config.yaml"),
		[]byte("chart: other\nreleaseName: ref-other\n"), 0o600)

	var stdout strings.Builder
	err := (&UpdateCmd{
		Paths:     []string{cluster},
		Ref:       refRoot,
		Recursive: true,
	}).Run(&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("Run() failed: %v", err)
	}

	// Both pnbapps updated.
	for name, dir := range map[string]string{"myapp": myapp, "other": other} {
		// #nosec G304 -- test fixture inside t.TempDir
		cfg, err := os.ReadFile(filepath.Join(dir, "config.yaml"))
		if err != nil {
			t.Fatalf("failed to read %s config: %v", name, err)
		}
		if !strings.Contains(string(cfg), "releaseName: ref-") {
			t.Errorf("%s config not updated:\n%s", name, cfg)
		}
	}

	// The config.yaml inside myapp/extras/inner was never discovered.
	// #nosec G304 -- test fixture inside t.TempDir
	innerCfg, err := os.ReadFile(filepath.Join(inner, "config.yaml"))
	if err != nil {
		t.Fatalf("failed to read inner config: %v", err)
	}
	if string(innerCfg) != "chart: inner-must-not-be-touched\n" {
		t.Errorf("recursive search descended into a pnbapp directory:\n%s", innerCfg)
	}

	// Two targets: one status line per app plus a summary.
	if strings.Count(stdout.String(), "ok") != 2 ||
		!strings.Contains(stdout.String(), "Success: 2 app(s)") {
		t.Errorf("stdout = %q, want two status lines and a summary", stdout.String())
	}
}

func TestUpdateCmdRun_MultipleAppsOneFails(t *testing.T) {
	appDir1, refRoot1, _ := newUpdateEnv(t)

	// A second app whose reference app does not exist -> fails.
	root := t.TempDir()
	badApp := filepath.Join(root, "badapp")
	if err := os.MkdirAll(badApp, 0o700); err != nil {
		t.Fatalf("failed to create badapp: %v", err)
	}
	// #nosec G306 -- test fixture file inside t.TempDir
	_ = os.WriteFile(filepath.Join(badApp, "config.yaml"),
		[]byte("x-pnb-ref: apps/missing\nchart: badapp\n"), 0o600)

	var stdout, stderr strings.Builder
	err := (&UpdateCmd{Paths: []string{appDir1, badApp}, Ref: refRoot1}).Run(
		&Globals{Stdout: &stdout, Stderr: &stderr})

	// The command must fail (non-zero exit) even though one app succeeded.
	if err == nil {
		t.Fatal("expected non-zero exit when one of the apps fails")
	}
	if err == nil {
		t.Fatal("expected non-zero exit when one of the apps fails")
	}
	var silent SilentExit
	if !errors.As(err, &silent) {
		t.Errorf("expected a SilentExit marker (no extra error line), got: %v", err)
	}
	if !strings.Contains(stdout.String(), "FAILED") {
		t.Errorf("stdout = %q, want FAILED status line for the bad app", stdout.String())
	}
	if !strings.Contains(
		stdout.String(),
		"FAILED: 2 app(s) — 1 updated, 0 up to date, 0 skipped, 1 failed",
	) {
		t.Errorf("stdout = %q, want FAILED summary line", stdout.String())
	}

	// The healthy app must still have been updated.
	// #nosec G304 -- test fixture inside t.TempDir
	cfg, err := os.ReadFile(filepath.Join(appDir1, "config.yaml"))
	if err != nil {
		t.Fatalf("failed to read app1 config: %v", err)
	}
	if !strings.Contains(string(cfg), "releaseName: ref-release") {
		t.Errorf("healthy app not updated despite sibling failure:\n%s", cfg)
	}
}

func TestUpdateCmdRun_RecursiveNoPnbappsFound(t *testing.T) {
	root := t.TempDir()
	empty := filepath.Join(root, "apps")
	if err := os.MkdirAll(filepath.Join(empty, "notapnbapp"), 0o700); err != nil {
		t.Fatalf("failed to create dir: %v", err)
	}

	err := (&UpdateCmd{
		Paths:     []string{empty},
		Ref:       t.TempDir(),
		Recursive: true,
	}).Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "no pnbapps found") {
		t.Errorf("expected no-pnbapps error, got: %v", err)
	}
}

func TestUpdateCmdRun_RecursiveNonexistentPath(t *testing.T) {
	err := (&UpdateCmd{
		Paths:     []string{"/nonexistent/cluster"},
		Ref:       t.TempDir(),
		Recursive: true,
	}).Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "failed to access path") {
		t.Errorf("expected path access error, got: %v", err)
	}
}

// copyTree recursively copies src into dst (overwriting existing files).
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700) // #nosec G301 -- test fixture via t.TempDir
		}
		data, err := os.ReadFile(p) // #nosec G304,G122 -- test fixture inside t.TempDir
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600) // #nosec G306,G703 -- test fixture file
	})
	if err != nil {
		t.Fatalf("failed to copy %s: %v", src, err)
	}
}

func TestUpdateCmdRun_GitURLRefClones(t *testing.T) {
	appDir, refRoot, _ := newUpdateEnv(t)
	cacheDir := t.TempDir()
	refURL := "git@github.com:panubo/reference-kubernetes.git"
	wantCloneDir := filepath.Join(cacheDir, "reference-kubernetes")

	r := testutil.NewStubRunner(t)
	r.On("git", func(...string) ([]byte, error) {
		// Simulate a successful clone by copying the reference source in.
		if err := os.MkdirAll(wantCloneDir, 0o700); err != nil {
			t.Errorf("failed to create fixture: %v", err)
		}
		copyTree(t, refRoot, wantCloneDir)
		return nil, nil
	}, "clone")

	var stdout strings.Builder
	err := (&UpdateCmd{
		Paths:    []string{appDir},
		Ref:      refURL,
		RefCache: cacheDir,
	}).Run(&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("Run() with git URL ref failed: %v", err)
	}

	if call, ok := r.CallMatching("git", "clone", "--", refURL); !ok ||
		len(call.Args) < 2 || call.Args[len(call.Args)-1] != wantCloneDir {
		t.Errorf("expected 'git clone -- %s %s', got calls: %v", refURL, wantCloneDir, r.Calls)
	}
	if _, ok := r.CallMatching("git", "fetch"); ok {
		t.Error("a fresh clone must not be followed by fetch/pull")
	}

	// The update was applied from the cached checkout.
	// #nosec G304 -- test fixture inside t.TempDir
	cfg, err := os.ReadFile(filepath.Join(appDir, "config.yaml"))
	if err != nil {
		t.Fatalf("failed to read updated config: %v", err)
	}
	if !strings.Contains(string(cfg), "releaseName: ref-release") {
		t.Errorf("config not updated from cached clone:\n%s", cfg)
	}
	if !strings.Contains(stdout.String(), "config.yaml updated") {
		t.Errorf("stdout = %q, want config update detail", stdout.String())
	}
}

func TestUpdateCmdRun_GitURLRefRefreshesExistingClone(t *testing.T) {
	appDir, refRoot, _ := newUpdateEnv(t)
	cacheDir := t.TempDir()
	refURL := "https://github.com/panubo/reference-kubernetes.git"
	cloneDir := filepath.Join(cacheDir, "reference-kubernetes")

	// Pre-populate the cache with an existing clone.
	if err := os.MkdirAll(filepath.Join(cloneDir, ".git"), 0o700); err != nil {
		t.Fatalf("failed to create fixture: %v", err)
	}
	copyTree(t, refRoot, cloneDir)

	r := testutil.NewStubRunner(t)
	r.On("git", func(...string) ([]byte, error) { return nil, nil }, "fetch")
	r.On("git", func(...string) ([]byte, error) { return nil, nil }, "pull")

	var stdout strings.Builder
	err := (&UpdateCmd{
		Paths:    []string{appDir},
		Ref:      refURL,
		RefCache: cacheDir,
	}).Run(&Globals{Stdout: &stdout, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("Run() with cached git ref failed: %v", err)
	}
	if _, ok := r.CallMatching("git", "clone"); ok {
		t.Error("an existing cached clone must be reused, not re-cloned")
	}
	if _, ok := r.CallMatching("git", "-C", cloneDir, "fetch", "--prune"); !ok {
		t.Errorf("expected 'git -C %s fetch --prune', got calls: %v", cloneDir, r.Calls)
	}
	if _, ok := r.CallMatching("git", "-C", cloneDir, "pull", "--ff-only"); !ok {
		t.Errorf("expected 'git -C %s pull --ff-only', got calls: %v", cloneDir, r.Calls)
	}
}

func TestUpdateCmdRun_GitURLRefCloneFailure(t *testing.T) {
	appDir, _, _ := newUpdateEnv(t)
	cacheDir := t.TempDir()

	r := testutil.NewStubRunner(t)
	r.On("git", func(...string) ([]byte, error) {
		return nil, errors.New("auth failed")
	}, "clone")

	err := (&UpdateCmd{
		Paths:    []string{appDir},
		Ref:      "git@github.com:panubo/secret.git",
		RefCache: cacheDir,
	}).Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected error when the clone fails")
	}
	if !strings.Contains(err.Error(), "failed to clone") {
		t.Errorf("error = %q, want clone failure detail", err)
	}
}

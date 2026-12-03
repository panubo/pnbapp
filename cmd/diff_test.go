package cmd

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/panubo/pnbapp/internal/testutil"
)

// TestDiffCmdHelp verifies the long-form help text is present and covers both
// subcommands plus the documented prerequisites and usage examples.
func TestDiffCmdHelp(t *testing.T) {
	help := (&DiffCmd{}).Help()
	if help == "" {
		t.Fatal("expected non-empty help text")
	}
	for _, want := range []string{
		"Description:",
		"Subcommands:",
		"git",
		"dir",
		"Prerequisites:",
		"helm v3",
		"Examples:",
		"pnbapp diff git",
		"pnbapp diff git --no-sops",
		"pnbapp diff dir",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help text missing %q", want)
		}
	}
	if strings.Contains(help, "--diff-mode diff") {
		t.Errorf("help should not include a --diff-mode diff example")
	}
	if strings.Contains(help, "--dryrun is not supported") {
		t.Errorf("help should describe what the command does, not what it does not do")
	}

	for name, subHelp := range map[string]string{
		"diff git": (&DiffGitCmd{}).Help(),
		"diff dir": (&DiffDirCmd{}).Help(),
	} {
		for _, want := range []string{"Description:", "Prerequisites:", "Examples:"} {
			if !strings.Contains(subHelp, want) {
				t.Errorf("%s help text missing %q", name, want)
			}
		}
	}
}

const diffGitConfig = "chart: mychart\nrepoURL: https://example.com/charts\n"

const (
	baseRelDir  = "apps/prod/base-app"
	localRelDir = "apps/prod/test-app"
)

// newDiffGitEnv sets up a temp app dir plus the git/helm handlers for
// "diff git". The worktree (base) rendering is given the baseRelDir prefix so
// the two template invocations can be distinguished.
func newDiffGitEnv(t *testing.T, configContent string) (*testutil.StubRunner, string) {
	t.Helper()
	if configContent == "" {
		configContent = diffGitConfig
	}

	repoDir := t.TempDir()
	appDir := filepath.Join(repoDir, localRelDir)
	if err := os.MkdirAll(appDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(appDir, "config.yaml"), []byte(configContent), 0600,
	); err != nil {
		t.Fatal(err)
	}

	r := testutil.NewStubRunner(t)
	// Register the --show-prefix handler BEFORE HelmGitDefaults: the first
	// matching registration wins, and this one must shadow the default.
	r.On("git", func(args ...string) ([]byte, error) {
		// Distinguish the worktree (base) caller via its -C directory, which
		// lives inside the pnbapp-diff-* temp dir.
		for i, a := range args {
			if a == "-C" && i+1 < len(args) && strings.Contains(args[i+1], "pnbapp-diff") {
				return []byte(baseRelDir + "/"), nil
			}
		}
		return []byte(localRelDir + "/"), nil
	}, "rev-parse", "--show-prefix")
	r.HelmGitDefaults(repoDir, localRelDir+"/")
	r.On("git", func(...string) ([]byte, error) {
		return []byte("abcdef123456"), nil
	}, "rev-parse", "--verify")

	// git worktree add: materialise the base app dir inside the worktree. The
	// code looks for the base app at <worktree>/<local prefix>, so create it
	// there; the base/local distinction is made by the --show-prefix handler
	// above (the worktree's -C dir contains "pnbapp-diff").
	r.On("git", func(args ...string) ([]byte, error) {
		for i, a := range args {
			if a == "--detach" && i+1 < len(args) {
				target := filepath.Join(args[i+1], localRelDir)
				if err := os.MkdirAll(target, 0700); err != nil {
					return nil, err
				}
				if err := os.WriteFile(
					filepath.Join(target, "config.yaml"), []byte(configContent), 0600,
				); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	}, "worktree", "add")

	// git worktree remove (cleanup): no-op.
	r.On("git", func(...string) ([]byte, error) { return nil, nil }, "worktree", "remove")

	return r, appDir
}

// helmStreamByNamespace registers a helm template handler that writes a
// different manifest for the base (worktree) and local renderings, based on
// the --namespace argument.
func helmStreamByNamespace(
	r *testutil.StubRunner,
	baseManifest, localManifest string,
) *testutil.StubRunner {
	return r.OnStream("helm", func(
		stdout, stderr io.Writer, stdin io.Reader, args ...string,
	) error {
		if hasFlagWithValue(args, "--namespace", "base-app") {
			_, _ = stdout.Write([]byte(baseManifest))
		} else {
			_, _ = stdout.Write([]byte(localManifest))
		}
		return nil
	}, "template")
}

func TestDiffGitCmdRun_Success(t *testing.T) {
	r, appDir := newDiffGitEnv(t, diffGitConfig)
	helmStreamByNamespace(r, podManifest, podManifest)

	var stdoutBuf bytes.Buffer
	r.OnStream("diff", func(
		stdout, stderr io.Writer, stdin io.Reader, args ...string,
	) error {
		_, _ = stdout.Write([]byte("--- base_output.yaml\n+++ local_output.yaml\n"))
		return nil
	}, "--color", "-u")

	cmd := &DiffGitCmd{Base: "main", Path: appDir, DiffMode: "diff"}
	globals := &Globals{Stdout: &stdoutBuf, Stderr: io.Discard}

	if err := cmd.Run(globals); err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	if _, ok := r.CallMatching("diff", "--color", "-u"); !ok {
		t.Errorf("expected 'diff --color -u' command to be executed, got: %+v", r.Calls)
	}
	if !strings.Contains(stdoutBuf.String(), "--- base_output.yaml") {
		t.Errorf("unexpected diff output: %q", stdoutBuf.String())
	}
}

func TestDiffGitCmdRun_InvalidRef(t *testing.T) {
	dir := t.TempDir()
	appDir := filepath.Join(dir, "apps", "prod", "test-app")
	if err := os.MkdirAll(appDir, 0700); err != nil {
		t.Fatal(err)
	}

	testutil.NewStubRunner(t).
		HelmGitDefaults(dir, "apps/prod/test-app/").
		On("git", func(...string) ([]byte, error) {
			return nil, errors.New("invalid ref")
		}, "rev-parse", "--verify")

	cmd := &DiffGitCmd{Base: "invalid-ref-branch", Path: appDir}
	err := cmd.Run(&Globals{Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected error due to invalid base git ref, got nil")
	}
	if !strings.Contains(err.Error(), "invalid base git ref/branch") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestDiffDirCmdRun_Success(t *testing.T) {
	tempDir := t.TempDir()
	dir1 := filepath.Join(tempDir, "dir1")
	dir2 := filepath.Join(tempDir, "dir2")
	if err := os.MkdirAll(dir1, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir2, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(dir1, "config.yaml"),
		[]byte(diffGitConfig),
		0600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(dir2, "config.yaml"),
		[]byte(diffGitConfig),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	r := testutil.NewStubRunner(t).HelmGitDefaults(tempDir, "dir1/")
	helmTemplateStream(r, podManifest)

	var stdoutBuf bytes.Buffer
	r.OnStream("diff", func(
		stdout, stderr io.Writer, stdin io.Reader, args ...string,
	) error {
		_, _ = stdout.Write([]byte("--- dir1_output.yaml\n+++ dir2_output.yaml\n"))
		return nil
	}, "--color", "-u")

	cmd := &DiffDirCmd{Dir1: dir1, Dir2: dir2, DiffMode: "diff"}
	globals := &Globals{Stdout: &stdoutBuf, Stderr: io.Discard}

	if err := cmd.Run(globals); err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	if _, ok := r.CallMatching("diff", "--color", "-u"); !ok {
		t.Errorf("expected 'diff --color -u' command to be executed, got: %+v", r.Calls)
	}
	if !strings.Contains(stdoutBuf.String(), "--- dir1_output.yaml") {
		t.Errorf("unexpected diff output: %q", stdoutBuf.String())
	}
}

func TestDiffCompactFlagCounter(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want int
	}{
		{name: "default", args: []string{"diff", "dir", "a", "b"}, want: 0},
		{name: "long once", args: []string{"diff", "dir", "a", "b", "--compact"}, want: 1},
		{
			name: "long repeated",
			args: []string{"diff", "dir", "a", "b", "--compact", "--compact"},
			want: 2,
		},
		{name: "short repeated", args: []string{"diff", "dir", "a", "b", "-c", "-c"}, want: 2},
		{name: "short combined", args: []string{"diff", "dir", "a", "b", "-cc"}, want: 2},
		{name: "git flag", args: []string{"diff", "git", "-c"}, want: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var cli CLI
			parser, err := kong.New(&cli, kong.Name("pnbapp"))
			if err != nil {
				t.Fatalf("failed to build parser: %v", err)
			}
			if _, err := parser.Parse(tt.args); err != nil {
				t.Fatalf("failed to parse %v: %v", tt.args, err)
			}

			got := cli.Diff.Dir.Compact
			if tt.args[1] == "git" {
				got = cli.Diff.Git.Compact
			}
			if got != tt.want {
				t.Errorf("compact = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestDiffGitCmdRun_DryRun(t *testing.T) {
	cmd := &DiffGitCmd{Base: "main", Path: "some-dir"}
	err := cmd.Run(&Globals{DryRun: true})
	if err == nil {
		t.Fatal("expected error due to unsupported dry-run in diff git, got nil")
	}
	if !strings.Contains(err.Error(), "--dryrun is not supported") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestDiffDirCmdRun_DryRun(t *testing.T) {
	cmd := &DiffDirCmd{Dir1: "dir1", Dir2: "dir2"}
	err := cmd.Run(&Globals{DryRun: true})
	if err == nil {
		t.Fatal("expected error due to unsupported dry-run in diff dir, got nil")
	}
	if !strings.Contains(err.Error(), "--dryrun is not supported") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestDiffGitCmdRun_ImageTagPropagation(t *testing.T) {
	configContent :=
		"chart: mychart\nrepoURL: https://example.com/charts\nx-image-tag-path: image.tag\n"

	t.Run("Missing image tag flag triggers error", func(t *testing.T) {
		r, appDir := newDiffGitEnv(t, configContent)
		helmStreamByNamespace(r, podManifest, podManifest)

		cmd := &DiffGitCmd{Base: "main", Path: appDir}
		err := cmd.Run(&Globals{Stderr: io.Discard})
		if !errors.Is(err, ErrImageTagRequired) {
			t.Fatalf("expected ErrImageTagRequired, got %v", err)
		}
	})

	t.Run("Supplying image tag propagates successfully", func(t *testing.T) {
		r, appDir := newDiffGitEnv(t, configContent)
		helmStreamByNamespace(r, podManifest, podManifest)
		r.OnStream("diff", func(io.Writer, io.Writer, io.Reader, ...string) error {
			return nil
		}, "--color", "-u")

		cmd := &DiffGitCmd{Base: "main", Path: appDir, ImageTag: "v1.5.0-diff"}
		if err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// Both renderings must receive the --set image.tag argument.
		helmCalls := 0
		for _, c := range r.Calls {
			if c.Name == "helm" && containsToken(c.Args, "template") {
				helmCalls++
				if !hasFlagWithValue(c.Args, "--set", "image.tag=v1.5.0-diff") {
					t.Errorf("expected --set image.tag=v1.5.0-diff, got: %v", c.Args)
				}
			}
		}
		if helmCalls != 2 {
			t.Errorf("expected 2 helm template invocations, got %d", helmCalls)
		}
	})
}

func TestDiffGitCmdRun_HelmDiffMode(t *testing.T) {
	r, appDir := newDiffGitEnv(t, diffGitConfig)
	helmStreamByNamespace(
		r,
		"apiVersion: v1\nkind: Pod\nmetadata:\n  name: base-pod\n",
		"apiVersion: v1\nkind: Pod\nmetadata:\n  name: local-pod\n",
	)

	var stdoutBuf bytes.Buffer
	cmd := &DiffGitCmd{Base: "main", Path: appDir, DiffMode: "helm-diff"}
	globals := &Globals{Stdout: &stdoutBuf, Stderr: io.Discard}

	if err := cmd.Run(globals); err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	if _, ok := r.CallMatching("diff"); ok {
		t.Error("expected external diff command to not be executed in helm-diff mode")
	}

	diffOutput := stdoutBuf.String()
	// Both manifests appear in the native helm-diff structured output.
	if !strings.Contains(diffOutput, "base-pod") || !strings.Contains(diffOutput, "local-pod") {
		t.Errorf("unexpected helm-diff output: %q", diffOutput)
	}
}

func TestDiffGitCmdRun_HelmDiffModeSecretsMasked(t *testing.T) {
	r, appDir := newDiffGitEnv(t, diffGitConfig)
	// #nosec G101 -- fake secret string data used only inside unit tests
	baseSecret := "apiVersion: v1\nkind: Secret\nmetadata:\n  name: my-secret\ndata:\n  password: c3VwZXJzZWNyZXQ=\n"
	// #nosec G101 -- fake secret string data used only inside unit tests
	localSecret := "apiVersion: v1\nkind: Secret\nmetadata:\n  name: my-secret\ndata:\n  password: bmV3c2VjcmV0\n"
	helmStreamByNamespace(r, baseSecret, localSecret)

	var stdoutBuf bytes.Buffer
	cmd := &DiffGitCmd{Base: "main", Path: appDir, DiffMode: "helm-diff"}
	globals := &Globals{Stdout: &stdoutBuf, Stderr: io.Discard}

	if err := cmd.Run(globals); err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	diffOutput := stdoutBuf.String()
	if strings.Contains(diffOutput, "supersecret") || strings.Contains(diffOutput, "newsecret") ||
		strings.Contains(diffOutput, "c3VwZXJzZWNyZXQ=") {
		t.Errorf(
			"expected secret values to be redacted and masked, but found plaintext or base64 "+
				"in diff output: %q",
			diffOutput,
		)
	}

	if !strings.Contains(diffOutput, "--------") && !strings.Contains(diffOutput, "++++++++") {
		t.Errorf("expected redacted masking characters in the diff output, got: %q", diffOutput)
	}
}

const rawManifestBase = "apiVersion: v1\nkind: Pod\nmetadata:\n  name: app\nspec:\n  containers:\n    - name: c\n      image: img:v1\n"

const rawManifestLocal = "apiVersion: v1\nkind: Pod\nmetadata:\n  name: app\nspec:\n  containers:\n    - name: c\n      image: img:v2\n"

// TestDiffDirCmdRun_RawFiles_HelmDiffMode verifies that passing two manifest
// files (instead of directories) diffs them directly with no external
// commands invoked (no helm, no diff, no kubeconform when disabled).
func TestDiffDirCmdRun_RawFiles_HelmDiffMode(t *testing.T) {
	tempDir := t.TempDir()
	file1 := filepath.Join(tempDir, "base.yaml")
	file2 := filepath.Join(tempDir, "local.yaml")
	if err := os.WriteFile(file1, []byte(rawManifestBase), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file2, []byte(rawManifestLocal), 0600); err != nil {
		t.Fatal(err)
	}

	r := testutil.NewStubRunner(t)
	var stdoutBuf bytes.Buffer
	cmd := &DiffDirCmd{Dir1: file1, Dir2: file2, DiffMode: "helm-diff", Kubeconform: false}

	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	if len(r.Calls) != 0 {
		t.Errorf("expected no external commands for raw-file helm-diff, got: %+v", r.Calls)
	}
	out := stdoutBuf.String()
	if !strings.Contains(out, "img:v1") || !strings.Contains(out, "img:v2") {
		t.Errorf("expected diff to include both image versions, got: %q", out)
	}
}

// TestDiffDirCmdRun_RawFiles_CompactMode verifies the compact flag reaches the
// helm-diff renderer and that no external commands are required.
func TestDiffDirCmdRun_RawFiles_CompactMode(t *testing.T) {
	tempDir := t.TempDir()
	file1 := filepath.Join(tempDir, "base.yaml")
	file2 := filepath.Join(tempDir, "local.yaml")
	if err := os.WriteFile(file1, []byte(rawManifestBase), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file2, []byte(rawManifestLocal), 0600); err != nil {
		t.Fatal(err)
	}

	r := testutil.NewStubRunner(t)
	var stdoutBuf bytes.Buffer
	cmd := &DiffDirCmd{
		Dir1: file1, Dir2: file2, DiffMode: "helm-diff", Compact: 1, Kubeconform: false,
	}

	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}
	if len(r.Calls) != 0 {
		t.Errorf("expected no external commands for raw-file compact diff, got: %+v", r.Calls)
	}
	out := stdoutBuf.String()
	if !strings.Contains(out, "@@ spec.containers[0].image @@") {
		t.Errorf("expected compact path context in output, got: %q", out)
	}
}

// TestDiffDirCmdRun_RawFiles_SystemDiffMode verifies that raw files still
// route through the system diff binary when --diff-mode is "diff".
func TestDiffDirCmdRun_RawFiles_SystemDiffMode(t *testing.T) {
	tempDir := t.TempDir()
	file1 := filepath.Join(tempDir, "base.yaml")
	file2 := filepath.Join(tempDir, "local.yaml")
	if err := os.WriteFile(file1, []byte(rawManifestBase), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file2, []byte(rawManifestLocal), 0600); err != nil {
		t.Fatal(err)
	}

	r := testutil.NewStubRunner(t)
	var stdoutBuf bytes.Buffer
	r.OnStream("diff", func(
		stdout, stderr io.Writer, stdin io.Reader, args ...string,
	) error {
		_, _ = stdout.Write([]byte("--- base.yaml\n+++ local.yaml\n"))
		return nil
	}, "--color", "-u")

	cmd := &DiffDirCmd{Dir1: file1, Dir2: file2, DiffMode: "diff", Kubeconform: false}
	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	if _, ok := r.CallMatching("diff", "--color", "-u"); !ok {
		t.Errorf("expected 'diff --color -u' to be executed, got: %+v", r.Calls)
	}
	if !strings.Contains(stdoutBuf.String(), "--- base.yaml") {
		t.Errorf("unexpected diff output: %q", stdoutBuf.String())
	}
}

// TestDiffDirCmdRun_RawFiles_Kubeconform verifies raw files are validated with
// kubeconform when enabled and that the file content is what is validated.
func TestDiffDirCmdRun_RawFiles_Kubeconform(t *testing.T) {
	tempDir := t.TempDir()
	file1 := filepath.Join(tempDir, "base.yaml")
	file2 := filepath.Join(tempDir, "local.yaml")
	if err := os.WriteFile(file1, []byte(rawManifestBase), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file2, []byte(rawManifestLocal), 0600); err != nil {
		t.Fatal(err)
	}

	r := testutil.NewStubRunner(t)
	var seenMu sync.Mutex
	seenInputs := []string{}
	r.OnStream("kubeconform", func(
		stdout, stderr io.Writer, stdin io.Reader, args ...string,
	) error {
		if stdin != nil {
			data, _ := io.ReadAll(stdin)
			seenMu.Lock()
			seenInputs = append(seenInputs, string(data))
			seenMu.Unlock()
		}
		_, _ = stdout.Write([]byte(`{"summary":{"valid":1,"invalid":0,"errors":0,"skipped":0}}`))
		return nil
	}, "-strict")

	var stdoutBuf bytes.Buffer
	cmd := &DiffDirCmd{Dir1: file1, Dir2: file2, DiffMode: "helm-diff", Kubeconform: true}
	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	count := 0
	for _, c := range r.Calls {
		if c.Name == "kubeconform" {
			count++
		}
	}
	if count != 2 {
		t.Errorf("expected kubeconform to run once per side (2), got %d", count)
	}
	for _, in := range seenInputs {
		if !strings.Contains(in, "image: img:") {
			t.Errorf("expected kubeconform input to be the manifest content, got: %q", in)
		}
	}
}

// TestDiffDirCmdRun_RawFiles_MissingFile verifies a missing file errors.
func TestDiffDirCmdRun_RawFiles_MissingFile(t *testing.T) {
	tempDir := t.TempDir()
	file1 := filepath.Join(tempDir, "base.yaml")
	if err := os.WriteFile(file1, []byte(rawManifestBase), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := &DiffDirCmd{Dir1: file1, Dir2: filepath.Join(tempDir, "nope.yaml"), Kubeconform: false}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected error for missing file, got nil")
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("unexpected error: %v", err)
	}
}

// TestDiffGitCmdRun_RawFile verifies diff git works when the target is a raw
// manifest file (base read from the git worktree, local read from the working
// tree), with no helm involved.
func TestDiffGitCmdRun_RawFile(t *testing.T) {
	repoDir := t.TempDir()
	fileName := "manifests.yaml"
	localFile := filepath.Join(repoDir, fileName)
	if err := os.WriteFile(localFile, []byte(rawManifestLocal), 0600); err != nil {
		t.Fatal(err)
	}

	r := testutil.NewStubRunner(t)
	r.On("git", func(...string) ([]byte, error) {
		return []byte(repoDir), nil
	}, "rev-parse", "--show-toplevel")
	r.On("git", func(...string) ([]byte, error) {
		return []byte(""), nil
	}, "rev-parse", "--show-prefix")
	r.On("git", func(...string) ([]byte, error) {
		return []byte("abcdef123456"), nil
	}, "rev-parse", "--verify")
	// worktree add: materialise the base version of the file in the worktree.
	r.On("git", func(args ...string) ([]byte, error) {
		for i, a := range args {
			if a == "--detach" && i+1 < len(args) {
				target := filepath.Join(args[i+1], fileName)
				if err := os.WriteFile(target, []byte(rawManifestBase), 0600); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	}, "worktree", "add")
	r.On("git", func(...string) ([]byte, error) { return nil, nil }, "worktree", "remove")

	var stdoutBuf bytes.Buffer
	cmd := &DiffGitCmd{Base: "main", Path: localFile, DiffMode: "helm-diff", Kubeconform: false}
	if err := cmd.Run(&Globals{Stdout: &stdoutBuf, Stderr: io.Discard}); err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	// No helm command should have been executed for a raw-file git diff.
	for _, c := range r.Calls {
		if c.Name == "helm" {
			t.Errorf("expected no helm invocation for raw-file git diff, got: %+v", c)
		}
	}
	out := stdoutBuf.String()
	if !strings.Contains(out, "img:v1") || !strings.Contains(out, "img:v2") {
		t.Errorf("expected diff to include both image versions, got: %q", out)
	}
}

func TestDiffGitCmdRun_FailureWithStderr(t *testing.T) {
	r, appDir := newDiffGitEnv(t, diffGitConfig)
	r.OnStream("helm", func(
		stdout, stderr io.Writer, stdin io.Reader, args ...string,
	) error {
		_, _ = stderr.Write([]byte("Error: some Helm template error occured here"))
		return errors.New("exit status 1")
	}, "template")

	cmd := &DiffGitCmd{Base: "main", Path: appDir}
	err := cmd.Run(&Globals{Stdout: io.Discard, Stderr: io.Discard})
	if err == nil {
		t.Fatal("expected error from diff execution, got nil")
	}

	errStr := err.Error()
	if !strings.Contains(errStr, "exit status 1") {
		t.Errorf("expected error to contain 'exit status 1', got %q", errStr)
	}
	if !strings.Contains(errStr, "Error: some Helm template error occured here") {
		t.Errorf("expected error to contain Helm's stderr output, got %q", errStr)
	}
}

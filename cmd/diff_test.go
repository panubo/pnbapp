package cmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/pkg/sys"
)

func TestDiffGitCmdRun_Success(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var capturedCommands []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			fullCmd := name + " " + strings.Join(args, " ")
			capturedCommands = append(capturedCommands, fullCmd)

			if name == "helm" && len(args) > 0 && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}

			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--verify" {
					return []byte("abcdef123456"), nil
				}
				if args[2] == "worktree" && args[3] == "add" {
					targetDir := filepath.Join(args[5], "apps/prod/test-app")
					_ = os.MkdirAll(targetDir, 0700)
					_ = os.WriteFile(
						filepath.Join(targetDir, "config.yaml"),
						[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
						0600,
					)
				}
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			fullCmd := name + " " + strings.Join(args, " ")
			capturedCommands = append(capturedCommands, fullCmd)

			if name == "helm" {
				_, _ = stdout.Write([]byte("apiVersion: v1\nkind: Pod\n"))
				return nil
			}
			if name == "diff" {
				_, _ = stdout.Write([]byte("--- base_output.yaml\n+++ local_output.yaml\n"))
				return nil
			}
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	err := os.MkdirAll(tempDir, 0700)
	if err != nil {
		t.Fatalf("failed to create temp app dir: %v", err)
	}

	// Write mock config.yaml inside tempDir
	configPath := filepath.Join(tempDir, "config.yaml")
	_ = os.WriteFile(
		configPath,
		[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
		0600,
	)

	var stdoutBuf bytes.Buffer
	cmd := &DiffGitCmd{
		Base:     "main",
		Path:     tempDir,
		DiffMode: "diff",
	}
	globals := &Globals{
		Stdout: &stdoutBuf,
		Stderr: io.Discard,
	}

	err = cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	// Verify diff command was called
	diffCalled := false
	for _, c := range capturedCommands {
		if strings.HasPrefix(c, "diff --color -u") {
			diffCalled = true
		}
	}
	if !diffCalled {
		t.Error("expected 'diff --color -u' command to be executed")
	}

	// Verify captured output
	diffOutput := stdoutBuf.String()
	if !strings.Contains(diffOutput, "--- base_output.yaml") {
		t.Errorf("unexpected diff output: %q", diffOutput)
	}
}

func TestDiffGitCmdRun_InvalidRef(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--verify" {
					return nil, errors.New("invalid ref")
				}
			}
			return nil, nil
		},
	}

	tempDir := t.TempDir()
	cmd := &DiffGitCmd{
		Base: "invalid-ref-branch",
		Path: tempDir,
	}
	globals := &Globals{}

	err := cmd.Run(globals)
	if err == nil {
		t.Fatal("expected error due to invalid base git ref, got nil")
	}
	if !strings.Contains(err.Error(), "invalid base git ref/branch") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestDiffDirCmdRun_Success(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var capturedCommands []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			fullCmd := name + " " + strings.Join(args, " ")
			capturedCommands = append(capturedCommands, fullCmd)

			if name == "helm" && len(args) > 0 && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			fullCmd := name + " " + strings.Join(args, " ")
			capturedCommands = append(capturedCommands, fullCmd)

			if name == "helm" {
				_, _ = stdout.Write([]byte("apiVersion: v1\nkind: Pod\n"))
				return nil
			}
			if name == "diff" {
				_, _ = stdout.Write([]byte("--- dir1_output.yaml\n+++ dir2_output.yaml\n"))
				return nil
			}
			return nil
		},
	}

	tempDir := t.TempDir()
	dir1 := filepath.Join(tempDir, "dir1")
	dir2 := filepath.Join(tempDir, "dir2")

	_ = os.MkdirAll(dir1, 0700)
	_ = os.MkdirAll(dir2, 0700)

	// Write configs
	_ = os.WriteFile(
		filepath.Join(dir1, "config.yaml"),
		[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
		0600,
	)
	_ = os.WriteFile(
		filepath.Join(dir2, "config.yaml"),
		[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
		0600,
	)

	var stdoutBuf bytes.Buffer
	cmd := &DiffDirCmd{
		Dir1:     dir1,
		Dir2:     dir2,
		DiffMode: "diff",
	}
	globals := &Globals{
		Stdout: &stdoutBuf,
		Stderr: io.Discard,
	}

	err := cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	// Verify diff command was called
	diffCalled := false
	for _, c := range capturedCommands {
		if strings.HasPrefix(c, "diff --color -u") {
			diffCalled = true
		}
	}
	if !diffCalled {
		t.Error("expected 'diff --color -u' command to be executed")
	}

	diffOutput := stdoutBuf.String()
	if !strings.Contains(diffOutput, "--- dir1_output.yaml") {
		t.Errorf("unexpected diff output: %q", diffOutput)
	}
}

func TestDiffGitCmdRun_DryRun(t *testing.T) {
	cmd := &DiffGitCmd{
		Base: "main",
		Path: "some-dir",
	}
	globals := &Globals{
		DryRun: true,
	}

	err := cmd.Run(globals)
	if err == nil {
		t.Fatal("expected error due to unsupported dry-run in diff git, got nil")
	}
	if !strings.Contains(err.Error(), "--dryrun is not supported") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestDiffDirCmdRun_DryRun(t *testing.T) {
	cmd := &DiffDirCmd{
		Dir1: "dir1",
		Dir2: "dir2",
	}
	globals := &Globals{
		DryRun: true,
	}

	err := cmd.Run(globals)
	if err == nil {
		t.Fatal("expected error due to unsupported dry-run in diff dir, got nil")
	}
	if !strings.Contains(err.Error(), "--dryrun is not supported") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestDiffGitCmdRun_ImageTagPropagation(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var capturedCommands []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			capturedCommands = append(capturedCommands, name+" "+strings.Join(args, " "))
			if name == "helm" && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--verify" {
					return []byte("abcdef123456"), nil
				}
				if args[2] == "worktree" && args[3] == "add" {
					targetDir := filepath.Join(args[5], "apps/prod/test-app")
					_ = os.MkdirAll(targetDir, 0700)
					_ = os.WriteFile(
						filepath.Join(targetDir, "config.yaml"),
						[]byte(
							"chart: mychart\nrepoURL: https://example.com/charts\nx-image-tag-path: image.tag\n",
						),
						0600,
					)
				}
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			capturedCommands = append(capturedCommands, name+" "+strings.Join(args, " "))
			if name == "helm" {
				_, _ = stdout.Write([]byte("apiVersion: v1\nkind: Pod\n"))
			}
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	_ = os.MkdirAll(tempDir, 0700)
	_ = os.WriteFile(
		filepath.Join(tempDir, "config.yaml"),
		[]byte(
			"chart: mychart\nrepoURL: https://example.com/charts\nx-image-tag-path: image.tag\n",
		),
		0600,
	)

	t.Run("Missing image tag flag triggers error", func(t *testing.T) {
		cmd := &DiffGitCmd{
			Base: "main",
			Path: tempDir,
		}
		err := cmd.Run(&Globals{})
		if err == nil {
			t.Fatal("expected error due to missing --image-tag, got nil")
		}
		if !strings.Contains(err.Error(), "--image-tag is required") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("Supplying image tag propagates successfully", func(t *testing.T) {
		cmd := &DiffGitCmd{
			Base:     "main",
			Path:     tempDir,
			ImageTag: "v1.5.0-diff",
		}
		capturedCommands = nil
		err := cmd.Run(&Globals{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// Verify --set image.tag=v1.5.0-diff was passed
		helmSetPassed := false
		for _, c := range capturedCommands {
			if strings.Contains(c, "--set image.tag=v1.5.0-diff") {
				helmSetPassed = true
			}
		}
		if !helmSetPassed {
			t.Errorf(
				"expected --set image.tag=v1.5.0-diff to be passed to helm, got: %v",
				capturedCommands,
			)
		}
	})
}

func TestDiffGitCmdRun_HelmDiffMode(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	var capturedCommands []string
	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			fullCmd := name + " " + strings.Join(args, " ")
			capturedCommands = append(capturedCommands, fullCmd)

			if name == "helm" && len(args) > 0 && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}

			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--verify" {
					return []byte("abcdef123456"), nil
				}
				if args[2] == "worktree" && args[3] == "add" {
					targetDir := filepath.Join(args[5], "apps/prod/test-app")
					_ = os.MkdirAll(targetDir, 0700)
					_ = os.WriteFile(
						filepath.Join(targetDir, "config.yaml"),
						[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
						0600,
					)
				}
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			fullCmd := name + " " + strings.Join(args, " ")
			capturedCommands = append(capturedCommands, fullCmd)

			if name == "helm" {
				if strings.Contains(args[len(args)-1], "pnbapp-diff") {
					_, _ = stdout.Write(
						[]byte("apiVersion: v1\nkind: Pod\nmetadata:\n  name: base-pod\n"),
					)
				} else {
					_, _ = stdout.Write(
						[]byte("apiVersion: v1\nkind: Pod\nmetadata:\n  name: local-pod\n"),
					)
				}
				return nil
			}
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	err := os.MkdirAll(tempDir, 0700)
	if err != nil {
		t.Fatalf("failed to create temp app dir: %v", err)
	}

	configPath := filepath.Join(tempDir, "config.yaml")
	_ = os.WriteFile(
		configPath,
		[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
		0600,
	)

	var stdoutBuf bytes.Buffer
	cmd := &DiffGitCmd{
		Base:     "main",
		Path:     tempDir,
		DiffMode: "helm-diff",
	}
	globals := &Globals{
		Stdout: &stdoutBuf,
		Stderr: io.Discard,
	}

	err = cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	for _, c := range capturedCommands {
		if strings.HasPrefix(c, "diff ") {
			t.Error("expected external diff command to not be executed in helm-diff mode")
		}
	}

	diffOutput := stdoutBuf.String()
	if !strings.Contains(diffOutput, "base-pod") && !strings.Contains(diffOutput, "local-pod") {
		t.Errorf("unexpected helm-diff output: %q", diffOutput)
	}
}

func TestDiffGitCmdRun_HelmDiffModeSecretsMasked(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "helm" && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--verify" {
					return []byte("abcdef123456"), nil
				}
				if args[2] == "worktree" && args[3] == "add" {
					targetDir := filepath.Join(args[5], "apps/prod/test-app")
					_ = os.MkdirAll(targetDir, 0700)
					_ = os.WriteFile(
						filepath.Join(targetDir, "config.yaml"),
						[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
						0600,
					)
				}
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			if name == "helm" {
				if strings.Contains(args[len(args)-1], "pnbapp-diff") {
					// #nosec G101 -- fake secret string data used only inside unit tests
					secretYaml := "apiVersion: v1\nkind: Secret\nmetadata:\n  name: my-secret\ndata:\n  password: c3VwZXJzZWNyZXQ=\n"
					_, _ = stdout.Write([]byte(secretYaml))
				} else {
					// #nosec G101 -- fake secret string data used only inside unit tests
					secretYaml := "apiVersion: v1\nkind: Secret\nmetadata:\n  name: my-secret\ndata:\n  password: bmV3c2VjcmV0\n"
					_, _ = stdout.Write([]byte(secretYaml))
				}
				return nil
			}
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	err := os.MkdirAll(tempDir, 0700)
	if err != nil {
		t.Fatalf("failed to create temp app dir: %v", err)
	}

	configPath := filepath.Join(tempDir, "config.yaml")
	_ = os.WriteFile(
		configPath,
		[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
		0600,
	)

	var stdoutBuf bytes.Buffer
	cmd := &DiffGitCmd{
		Base:     "main",
		Path:     tempDir,
		DiffMode: "helm-diff",
	}
	globals := &Globals{
		Stdout: &stdoutBuf,
		Stderr: io.Discard,
	}

	err = cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	diffOutput := stdoutBuf.String()
	if strings.Contains(diffOutput, "supersecret") || strings.Contains(diffOutput, "newsecret") ||
		strings.Contains(diffOutput, "c3VwZXJzZWNyZXQ=") {
		t.Errorf(
			"expected secret values to be redacted and masked, but found plaintext or base64 in diff output: %q",
			diffOutput,
		)
	}

	if !strings.Contains(diffOutput, "--------") && !strings.Contains(diffOutput, "++++++++") {
		t.Errorf("expected redacted masking characters in the diff output, got: %q", diffOutput)
	}
}

func TestDiffGitCmdRun_FailureWithStderr(t *testing.T) {
	originalRunner := sys.Runner
	defer func() { sys.Runner = originalRunner }()

	sys.Runner = &MockCommandRunner{
		RunFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "helm" && args[0] == "version" {
				return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
			}
			if name == "git" {
				if args[2] == "rev-parse" && args[3] == "--show-toplevel" {
					return []byte("/my/git/repo"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--show-prefix" {
					return []byte("apps/prod/test-app/"), nil
				}
				if args[2] == "rev-parse" && args[3] == "--verify" {
					return []byte("abcdef123456"), nil
				}
				if args[2] == "worktree" && args[3] == "add" {
					targetDir := filepath.Join(args[5], "apps/prod/test-app")
					_ = os.MkdirAll(targetDir, 0700)
					_ = os.WriteFile(
						filepath.Join(targetDir, "config.yaml"),
						[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
						0600,
					)
				}
			}
			return nil, nil
		},
		RunStreamFunc: func(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
			if name == "helm" {
				_, _ = stderr.Write([]byte("Error: some Helm template error occured here"))
				return errors.New("exit status 1")
			}
			return nil
		},
	}

	tempDir := filepath.Join(t.TempDir(), "apps", "prod", "test-app")
	err := os.MkdirAll(tempDir, 0700)
	if err != nil {
		t.Fatalf("failed to create temp app dir: %v", err)
	}

	configPath := filepath.Join(tempDir, "config.yaml")
	_ = os.WriteFile(
		configPath,
		[]byte("chart: mychart\nrepoURL: https://example.com/charts\n"),
		0600,
	)

	cmd := &DiffGitCmd{
		Base: "main",
		Path: tempDir,
	}
	globals := &Globals{}

	err = cmd.Run(globals)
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

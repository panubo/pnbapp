package cmd

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
)

func TestVersionCmdRun(t *testing.T) {
	// Set test info. NOTE: this mutates package-level globals, so this test
	// must not run in parallel.
	SetVersionInfo("1.2.3", "abcdef", "2026-08-09T12:00:00Z", "test-builder")

	var stdoutBuf bytes.Buffer
	cmd := &VersionCmd{}
	globals := &Globals{Stdout: &stdoutBuf}

	if err := cmd.Run(globals); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output := stdoutBuf.String()

	expectedLines := []string{
		"pnbapp version: 1.2.3",
		"commit: abcdef",
		"built: 2026-08-09T12:00:00Z",
		"built by: test-builder",
		"go version: " + runtime.Version(),
	}

	for _, expected := range expectedLines {
		if !strings.Contains(output, expected) {
			t.Errorf("expected output to contain %q, got %q", expected, output)
		}
	}
}

func TestSetVersionInfo_EmptyValuesPreserved(t *testing.T) {
	// NOTE: mutates package-level globals, so this test must not run in
	// parallel and must run after TestVersionCmdRun.
	orig := Version
	t.Cleanup(func() { Version = orig })

	SetVersionInfo("", "new-commit", "", "")
	if Version != orig {
		t.Errorf("expected empty version argument to be ignored, got %q", Version)
	}
	if Commit != "new-commit" {
		t.Errorf("expected commit to be updated, got %q", Commit)
	}
}

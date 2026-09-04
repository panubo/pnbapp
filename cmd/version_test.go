package cmd

import (
	"bytes"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestVersionCmdRun(t *testing.T) {
	// Redirect stdout to capture output.
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	// Set test info
	SetVersionInfo("1.2.3", "abcdef", "2026-08-09T12:00:00Z", "test-builder")

	cmd := &VersionCmd{}
	globals := &Globals{}

	err := cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = w.Close()
	os.Stdout = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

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

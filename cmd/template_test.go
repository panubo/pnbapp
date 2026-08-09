package cmd

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestTemplateCmdRun(t *testing.T) {
	// Redirect stdout to capture output.
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cmd := &TemplateCmd{
		Path: "test-dir",
	}
	globals := &Globals{
		DryRun: false,
	}

	err := cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = w.Close()
	os.Stdout = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

	expected := "Templating pnbapp directory: test-dir"
	if !strings.Contains(output, expected) {
		t.Errorf("expected output to contain %q, got %q", expected, output)
	}
}

func TestTemplateCmdRunDryRun(t *testing.T) {
	// Redirect stdout to capture output.
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cmd := &TemplateCmd{
		Path: "test-dir",
	}
	globals := &Globals{
		DryRun: true,
	}

	err := cmd.Run(globals)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = w.Close()
	os.Stdout = old

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := buf.String()

	expected := "[Dryrun] Running helm template on: test-dir"
	if !strings.Contains(output, expected) {
		t.Errorf("expected output to contain %q, got %q", expected, output)
	}
}

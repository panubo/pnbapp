package cmd

import (
	"bytes"
	"strings"
	"testing"
)

// TestSchemaCmdHelp verifies the long-form help text is present and covers
// the documented prerequisites and usage examples.
func TestSchemaCmdHelp(t *testing.T) {
	help := (&SchemaCmd{}).Help()
	if help == "" {
		t.Fatal("expected non-empty help text")
	}
	for _, want := range []string{
		"Description:",
		"JSON Schema",
		"Prerequisites:",
		"Examples:",
		"pnbapp schema",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help text missing %q", want)
		}
	}
}

func TestSchemaCmdRun(t *testing.T) {
	var stdoutBuf bytes.Buffer
	cmd := &SchemaCmd{}
	globals := &Globals{Stdout: &stdoutBuf}

	if err := cmd.Run(globals); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output := stdoutBuf.String()

	// Assert the output contains expected JSON Schema keywords and fields
	expectedFields := []string{
		"\"$schema\"",
		"\"chart\"",
		"\"repoURL\"",
		"\"targetRevision\"",
		"\"extraValues\"",
		"\"ignoreDifferences\"",
		"\"patternProperties\"",
		"\"^x-\"",
		"\"additionalProperties\": false",
	}

	for _, field := range expectedFields {
		if !strings.Contains(output, field) {
			t.Errorf("expected JSON schema to contain %s, got:\n%s", field, output)
		}
	}
}

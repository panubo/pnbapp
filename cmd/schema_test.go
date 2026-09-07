package cmd

import (
	"bytes"
	"strings"
	"testing"
)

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

package cmd

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestSchemaCmdRun(t *testing.T) {
	// Redirect stdout to capture output
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cmd := &SchemaCmd{}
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

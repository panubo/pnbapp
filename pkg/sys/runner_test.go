package sys

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRealCommandRunner_Verbose(t *testing.T) {
	// Set Verbose to true
	Verbose = true
	var buf bytes.Buffer
	VerboseWriter = &buf
	defer func() {
		Verbose = false
		VerboseWriter = nil
	}()

	runner := &RealCommandRunner{}
	ctx := context.Background()

	// Run a very fast built-in/standard command
	// On Darwin and Linux, "true" or "echo" is always available.
	_, err := runner.Run(ctx, "true")
	if err != nil {
		t.Fatalf("failed to run true command: %v", err)
	}

	output := buf.String()
	if !strings.HasPrefix(output, "[ran in ") {
		t.Errorf("expected verbose output to start with '[ran in ', got %q", output)
	}
	if !strings.Contains(output, "] true\n") {
		t.Errorf("expected verbose output to contain '] true', got %q", output)
	}
}

func TestRealCommandRunner_RunStream_Verbose(t *testing.T) {
	// Set Verbose to true
	Verbose = true
	var buf bytes.Buffer
	VerboseWriter = &buf
	defer func() {
		Verbose = false
		VerboseWriter = nil
	}()

	runner := &RealCommandRunner{}
	ctx := context.Background()

	var outBuf bytes.Buffer
	var errBuf bytes.Buffer
	err := runner.RunStream(ctx, &outBuf, &errBuf, nil, "true")
	if err != nil {
		t.Fatalf("failed to run stream true command: %v", err)
	}

	output := buf.String()
	if !strings.HasPrefix(output, "[ran in ") {
		t.Errorf("expected verbose output to start with '[ran in ', got %q", output)
	}
	if !strings.Contains(output, "] true\n") {
		t.Errorf("expected verbose output to contain '] true', got %q", output)
	}
}

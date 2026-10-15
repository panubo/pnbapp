package sys

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

// withVerbose redirects VerboseWriter for the duration of the test.
func withVerbose(t *testing.T) *bytes.Buffer {
	t.Helper()
	origVerbose, origWriter := Verbose, VerboseWriter
	Verbose = true
	buf := &bytes.Buffer{}
	VerboseWriter = buf
	t.Cleanup(func() {
		Verbose = origVerbose
		VerboseWriter = origWriter
	})
	return buf
}

func TestRealCommandRunner_Verbose(t *testing.T) {
	buf := withVerbose(t)

	runner := &RealCommandRunner{}
	// On Darwin and Linux, "true" is always available.
	if _, err := runner.Run(context.Background(), "true"); err != nil {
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
	buf := withVerbose(t)

	runner := &RealCommandRunner{}
	var outBuf, errBuf bytes.Buffer
	if err := runner.RunStream(context.Background(), &outBuf, &errBuf, nil, "true"); err != nil {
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

func TestRealCommandRunner_Run_Failure(t *testing.T) {
	runner := &RealCommandRunner{}
	// "false" is a POSIX utility that exits non-zero and is available
	// everywhere (unlike flag-parsing of "true", which BSD/macOS ignores).
	_, err := runner.Run(context.Background(), "false")
	if err == nil {
		t.Fatal("expected error from failing command, got nil")
	}
}

func TestRealCommandRunner_Run_ErrorIncludesStderr(t *testing.T) {
	runner := &RealCommandRunner{}
	_, err := runner.Run(context.Background(), "sh", "-c", "echo boom-to-stderr >&2; exit 3")
	if err == nil {
		t.Fatal("expected error from failing command, got nil")
	}
	if !strings.Contains(err.Error(), "boom-to-stderr") {
		t.Errorf("expected stderr in error, got %q", err.Error())
	}
}

func TestRealCommandRunner_Run_NoErrorOnSuccessWithStderr(t *testing.T) {
	runner := &RealCommandRunner{}
	_, err := runner.Run(context.Background(), "sh", "-c", "echo note >&2")
	if err != nil {
		t.Errorf("expected success, got %v", err)
	}
}

func TestRealCommandRunner_RunIn_UsesWorkingDir(t *testing.T) {
	runner := &RealCommandRunner{}
	out, err := runner.RunIn(context.Background(), "/tmp", "pwd")
	if err != nil {
		t.Fatalf("failed to run pwd in /tmp: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "/tmp" {
		t.Errorf("pwd = %q, want /tmp", got)
	}
}

func TestRealCommandRunner_RunIn_ErrorIncludesStderr(t *testing.T) {
	runner := &RealCommandRunner{}
	_, err := runner.RunIn(context.Background(), "/tmp", "sh", "-c", "echo boom-in-dir >&2; exit 3")
	if err == nil {
		t.Fatal("expected error from failing command, got nil")
	}
	if !strings.Contains(err.Error(), "boom-in-dir") {
		t.Errorf("expected stderr in error, got %q", err.Error())
	}
}

func TestRealCommandRunner_ContextCancel(t *testing.T) {
	runner := &RealCommandRunner{}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	t.Cleanup(cancel)

	start := time.Now()
	_, err := runner.Run(ctx, "sleep", "10")
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected error from cancelled command, got nil")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("process was not killed on context cancel (took %s)", elapsed)
	}
}

func TestRealCommandRunner_RunStream_ContextCancel(t *testing.T) {
	runner := &RealCommandRunner{}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	t.Cleanup(cancel)

	var outBuf, errBuf bytes.Buffer
	start := time.Now()
	err := runner.RunStream(ctx, &outBuf, &errBuf, nil, "sleep", "10")
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected error from cancelled stream command, got nil")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("process was not killed on context cancel (took %s)", elapsed)
	}
}

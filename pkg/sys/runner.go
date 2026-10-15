package sys

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Verbose controls whether command execution details and timing are printed.
var Verbose bool

// VerboseWriter specifies where verbose output is written (defaults to os.Stderr).
var VerboseWriter io.Writer = os.Stderr

// CommandRunner defines the interface for running system processes.
type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
	// RunIn is like Run but executes the command with dir as its working
	// directory, so files can be referenced relative to it.
	RunIn(ctx context.Context, dir, name string, args ...string) ([]byte, error)
	RunStream(
		ctx context.Context,
		stdout, stderr io.Writer,
		stdin io.Reader,
		name string,
		args ...string,
	) error
}

// RealCommandRunner executes real system subprocesses.
type RealCommandRunner struct{}

// Run runs a command and returns its stdout. On a non-zero exit the error is
// enriched with the child's stderr so failure diagnostics are not lost.
func (r *RealCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return r.run(ctx, "", name, args...)
}

// RunIn runs a command with dir as its working directory and returns its
// stdout. On a non-zero exit the error is enriched with the child's stderr.
func (r *RealCommandRunner) RunIn(
	ctx context.Context,
	dir, name string,
	args ...string,
) ([]byte, error) {
	return r.run(ctx, dir, name, args...)
}

// run executes the command (in dir when set), capturing stdout and stderr.
func (r *RealCommandRunner) run(
	ctx context.Context,
	dir, name string,
	args ...string,
) ([]byte, error) {
	start := time.Now()
	// #nosec G204 -- name and args are supplied by user CLI parameters
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
	}
	if Verbose {
		duration := time.Since(start).Round(time.Millisecond)
		cmdStr := name
		if len(args) > 0 {
			cmdStr += " " + strings.Join(args, " ")
		}
		if dir == "" {
			_, _ = fmt.Fprintf(VerboseWriter, "[ran in %s] %s\n", duration, cmdStr)
		} else {
			_, _ = fmt.Fprintf(VerboseWriter, "[ran in %s (cwd %s)] %s\n", duration, dir, cmdStr)
		}
	}
	return out, err
}

// RunStream runs a command streaming stdout, stderr, and optional stdin.
func (r *RealCommandRunner) RunStream(
	ctx context.Context,
	stdout, stderr io.Writer,
	stdin io.Reader,
	name string,
	args ...string,
) error {
	start := time.Now()
	// #nosec G204 -- name and args are supplied by user CLI parameters
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Stdin = stdin
	err := cmd.Run()
	if Verbose {
		duration := time.Since(start).Round(time.Millisecond)
		cmdStr := name
		if len(args) > 0 {
			cmdStr += " " + strings.Join(args, " ")
		}
		_, _ = fmt.Fprintf(
			VerboseWriter,
			"[ran in %s] %s\n",
			duration,
			cmdStr,
		)
	}
	return err
}

// Runner is the globally active CommandRunner. It can be overridden in unit tests.
var Runner CommandRunner = &RealCommandRunner{}

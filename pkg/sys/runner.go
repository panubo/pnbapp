package sys

import (
	"context"
	"io"
	"os/exec"
)

// CommandRunner defines the interface for running system processes.
type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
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

// Run runs a command and returns its combined stdout/stderr.
func (r *RealCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	// #nosec G204 -- name and args are supplied by user CLI parameters
	cmd := exec.CommandContext(ctx, name, args...)
	return cmd.Output()
}

// RunStream runs a command streaming stdout, stderr, and optional stdin.
func (r *RealCommandRunner) RunStream(
	ctx context.Context,
	stdout, stderr io.Writer,
	stdin io.Reader,
	name string,
	args ...string,
) error {
	// #nosec G204 -- name and args are supplied by user CLI parameters
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Stdin = stdin
	return cmd.Run()
}

// Runner is the globally active CommandRunner. It can be overridden in unit tests.
var Runner CommandRunner = &RealCommandRunner{}

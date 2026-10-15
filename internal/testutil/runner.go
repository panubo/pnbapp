// Package testutil provides shared helpers for unit tests.
package testutil

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/panubo/pnbapp/pkg/sys"
)

// Call records a single command invocation.
type Call struct {
	Name string
	Args []string
	// Dir is the working directory the command was invoked in (RunIn).
	Dir string
}

// String renders the call as a shell-style command line.
func (c Call) String() string { return c.Name + " " + strings.Join(c.Args, " ") }

// RunHandler responds to a Run call.
type RunHandler func(args ...string) ([]byte, error)

// StreamHandler responds to a RunStream call.
type StreamHandler func(stdout, stderr io.Writer, stdin io.Reader, args ...string) error

type specKind int

const (
	specRun specKind = iota
	specStream
)

type spec struct {
	kind    specKind
	name    string
	tokens  []string
	handler any
}

// Runner is a concurrency-safe fake sys.CommandRunner.
//
// Handlers are content-based: a handler matches when the command name equals
// the registered name and the args contain every registered token. The first
// matching registration wins. Any command that matches no handler fails the
// test, so mocks never silently answer unknown calls.
type Runner struct {
	t testing.TB

	mu    sync.Mutex
	specs []spec

	// Calls records every Run and RunStream invocation (thread-safe).
	Calls []Call
}

// NewRunner installs a fake Runner as the active sys.Runner for the duration
// of the test, restoring the previous runner via t.Cleanup.
func NewRunner(t testing.TB) *Runner {
	t.Helper()
	r := &Runner{t: t}
	orig := sys.Runner
	sys.Runner = r
	t.Cleanup(func() { sys.Runner = orig })
	return r
}

// On registers a Run handler.
func (r *Runner) On(name string, h RunHandler, tokens ...string) *Runner {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.specs = append(r.specs, spec{kind: specRun, name: name, tokens: tokens, handler: h})
	return r
}

// OnStream registers a RunStream handler.
func (r *Runner) OnStream(name string, h StreamHandler, tokens ...string) *Runner {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.specs = append(r.specs, spec{kind: specStream, name: name, tokens: tokens, handler: h})
	return r
}

// HelmGitDefaults registers the standard handlers for the helm/git pre-flight
// checks used by the template, install, and diff commands.
func (r *Runner) HelmGitDefaults(toplevel, prefix string) *Runner {
	return r.
		On("helm", func(...string) ([]byte, error) {
			return []byte(`version.BuildInfo{Version:"v3.19.5"}`), nil
		}, "version").
		On("helm", func(...string) ([]byte, error) {
			return []byte("secrets\t4.6.5\ndiff\t3.15.11\n"), nil
		}, "plugin").
		On("git", func(...string) ([]byte, error) {
			return []byte(toplevel), nil
		}, "rev-parse", "--show-toplevel").
		On("git", func(...string) ([]byte, error) {
			return []byte(prefix), nil
		}, "rev-parse", "--show-prefix")
}

func allTokens(args []string, tokens []string) bool {
	for _, tok := range tokens {
		found := false
		for _, a := range args {
			if a == tok {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (r *Runner) lookup(kind specKind, name string, args []string) spec {
	for _, s := range r.specs {
		if s.kind == kind && s.name == name && allTokens(args, s.tokens) {
			return s
		}
	}
	return spec{}
}

func (r *Runner) record(name string, dir string, args []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Calls = append(r.Calls, Call{Name: name, Dir: dir, Args: append([]string(nil), args...)})
}

// Run implements sys.CommandRunner.
func (r *Runner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return r.run(ctx, "", name, args...)
}

// RunIn implements sys.CommandRunner. The dir is recorded on the Call but the
// handler dispatch is identical to Run.
func (r *Runner) RunIn(
	ctx context.Context,
	dir, name string,
	args ...string,
) ([]byte, error) {
	return r.run(ctx, dir, name, args...)
}

func (r *Runner) run(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	r.record(name, dir, args)
	r.mu.Lock()
	s := r.lookup(specRun, name, args)
	r.mu.Unlock()
	if s.handler == nil {
		r.t.Errorf("unexpected command: %s %v", name, args)
		return nil, fmt.Errorf("testutil: unexpected command %q", name)
	}
	return s.handler.(RunHandler)(args...)
}

// RunStream implements sys.CommandRunner.
func (r *Runner) RunStream(
	ctx context.Context,
	stdout, stderr io.Writer,
	stdin io.Reader,
	name string,
	args ...string,
) error {
	r.record(name, "", args)
	r.mu.Lock()
	s := r.lookup(specStream, name, args)
	r.mu.Unlock()
	if s.handler == nil {
		r.t.Errorf("unexpected command: %s %v", name, args)
		return fmt.Errorf("testutil: unexpected command %q", name)
	}
	return s.handler.(StreamHandler)(stdout, stderr, stdin, args...)
}

// CallMatching returns the first recorded call whose name matches and whose
// args contain every given token.
func (r *Runner) CallMatching(name string, tokens ...string) (Call, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.Calls {
		if c.Name == name && allTokens(c.Args, tokens) {
			return c, true
		}
	}
	return Call{}, false
}

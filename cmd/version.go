package cmd

import (
	"fmt"
	"os"
	"runtime"
)

var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
	BuiltBy = "unknown"
)

// SetVersionInfo sets the build-time version information.
func SetVersionInfo(v, c, d, b string) {
	if v != "" {
		Version = v
	}
	if c != "" {
		Commit = c
	}
	if d != "" {
		Date = d
	}
	if b != "" {
		BuiltBy = b
	}
}

// VersionCmd implements the version subcommand.
type VersionCmd struct{}

// Run executes the version subcommand.
func (v *VersionCmd) Run(g *Globals) error {
	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	_, _ = fmt.Fprintf(stdout, "pnbapp version: %s\n", Version)
	_, _ = fmt.Fprintf(stdout, "commit: %s\n", Commit)
	_, _ = fmt.Fprintf(stdout, "built: %s\n", Date)
	_, _ = fmt.Fprintf(stdout, "built by: %s\n", BuiltBy)
	_, _ = fmt.Fprintf(stdout, "go version: %s\n", runtime.Version())
	return nil
}

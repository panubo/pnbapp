package cmd

import (
	"fmt"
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
	fmt.Printf("pnbapp version: %s\n", Version)
	fmt.Printf("commit: %s\n", Commit)
	fmt.Printf("built: %s\n", Date)
	fmt.Printf("built by: %s\n", BuiltBy)
	fmt.Printf("go version: %s\n", runtime.Version())
	return nil
}

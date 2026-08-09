package cmd

// Globals holds options that apply across all subcommands.
type Globals struct {
	DryRun  bool `name:"dryrun"  help:"Show what would be done without actually doing it."`
	Verbose bool `name:"verbose" help:"Enable verbose output."                             short:"v"`
}

// CLI represents the command-line interface.
type CLI struct {
	Globals

	Template TemplateCmd `cmd:"" help:"Performs a helm template on a pnbapp directory and outputs the templated Kubernetes manifests."`
	Version  VersionCmd  `cmd:"" help:"Print version information."`
}

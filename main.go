package main

import (
	"errors"
	"os"

	"github.com/alecthomas/kong"
	kongcompletion "github.com/jotaen/kong-completion"
	"github.com/panubo/pnbapp/cmd"
	"github.com/panubo/pnbapp/pkg/sys"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
	builtBy = "unknown"
)

func main() {
	cmd.SetVersionInfo(version, commit, date, builtBy)

	var cli cmd.CLI

	parser, err := kong.New(
		&cli,
		kong.Name("pnbapp"),
		kong.Description(
			"CLI tool for managing Kubernetes applications with Helm v3 and ArgoCD. Helm v4 is not supported.",
		),
		kong.UsageOnError(),
	)
	if err != nil {
		panic(err)
	}

	// Register completion handlers
	kongcompletion.Register(parser)

	// kong v1.16 does not treat -- as end-of-flags, so split the command line
	// on the first -- and pass the remainder to commands that support it.
	args := os.Args[1:]
	passthrough := []string{}
	for i, arg := range args {
		if arg == "--" {
			passthrough = args[i+1:]
			args = args[:i]
			break
		}
	}
	cli.Passthrough = passthrough

	ctx, err := parser.Parse(args)
	if err != nil {
		parser.FatalIfErrorf(err)
	}

	sys.Verbose = cli.Verbose

	err = ctx.Run(&cli.Globals)
	if err != nil {
		// Commands that already reported the failure in their own output
		// (e.g. the update summary table) exit non-zero silently.
		var silent cmd.SilentExit
		if errors.As(err, &silent) {
			os.Exit(1)
		}
	}
	ctx.FatalIfErrorf(err)
}

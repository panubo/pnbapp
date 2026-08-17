package main

import (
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

	parser, err := kong.New(&cli,
		kong.Name("pnbapp"),
		kong.Description("CLI tool for managing Kubernetes applications with Helm and ArgoCD."),
		kong.UsageOnError(),
	)
	if err != nil {
		panic(err)
	}

	// Register completion handlers
	kongcompletion.Register(parser)

	ctx, err := parser.Parse(os.Args[1:])
	if err != nil {
		parser.FatalIfErrorf(err)
	}

	sys.Verbose = cli.Verbose

	err = ctx.Run(&cli.Globals)
	ctx.FatalIfErrorf(err)
}

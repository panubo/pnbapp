package main

import (
	"github.com/alecthomas/kong"
	"github.com/panubo/pnbapp/cmd"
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

	ctx := kong.Parse(&cli,
		kong.Name("pnbapp"),
		kong.Description("CLI tool for managing Kubernetes applications with Helm and ArgoCD."),
		kong.UsageOnError(),
	)

	err := ctx.Run(&cli.Globals)
	ctx.FatalIfErrorf(err)
}

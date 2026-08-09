package cmd

import (
	"fmt"
)

// TemplateCmd implements the template subcommand.
type TemplateCmd struct {
	Path string `arg:"" optional:"" default:"." help:"Path to the pnbapp directory containing config.yaml."`
}

// Run executes the template subcommand.
func (c *TemplateCmd) Run(g *Globals) error {
	if g.DryRun {
		fmt.Println("[Dryrun] Running helm template on:", c.Path)
		return nil
	}
	fmt.Println("Templating pnbapp directory:", c.Path)
	return nil
}

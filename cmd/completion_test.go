package cmd

import (
	"testing"

	"github.com/alecthomas/kong"
	kongcompletion "github.com/jotaen/kong-completion"
)

func TestCompletionCmdRegistration(t *testing.T) {
	var cli CLI

	parser, err := kong.New(&cli,
		kong.Name("pnbapp"),
		kong.UsageOnError(),
	)
	if err != nil {
		t.Fatalf("failed to create kong parser: %v", err)
	}

	kongcompletion.Register(parser)

	// Verify that "completion" is registered under the children of the parser model
	found := false
	for _, child := range parser.Model.Children {
		if child.Name == "completion" {
			found = true
			break
		}
	}

	if !found {
		t.Error("expected 'completion' command to be registered in the CLI parser")
	}
}

package cmd

import (
	"strings"
	"testing"

	"github.com/alecthomas/kong"
)

// legacySubcommands lists the commands retained only as legacy transition
// helpers. Their short help must carry the "(LEGACY) " prefix.
var legacySubcommands = map[string]bool{
	"install": true,
	"migrate": true,
}

// TestSubcommandHelpOrder ensures `pnbapp --help` lists non-legacy commands
// first and legacy commands last, with each group sorted alphabetically.
func TestSubcommandHelpOrder(t *testing.T) {
	var cli CLI
	parser, err := kong.New(&cli, kong.Name("pnbapp"))
	if err != nil {
		t.Fatalf("failed to build parser: %v", err)
	}

	seenLegacy := make(map[string]bool, len(legacySubcommands))
	seenLegacyGroup := false
	var lastNonLegacy, lastLegacy string

	for _, leaf := range parser.Model.Leaves(true) {
		path := leaf.Path()

		if legacySubcommands[path] {
			seenLegacy[path] = true
			seenLegacyGroup = true

			if !strings.HasPrefix(leaf.Help, "(LEGACY) ") {
				t.Errorf(
					"legacy subcommand %q short help %q does not start with %q",
					path,
					leaf.Help,
					"(LEGACY) ",
				)
			}
			if lastLegacy != "" && path < lastLegacy {
				t.Errorf(
					"legacy subcommand %q is out of alphabetical order after %q",
					path,
					lastLegacy,
				)
			}
			lastLegacy = path
			continue
		}

		if seenLegacyGroup {
			t.Errorf("non-legacy subcommand %q appears after legacy subcommands", path)
		}
		if lastNonLegacy != "" && path < lastNonLegacy {
			t.Errorf(
				"non-legacy subcommand %q is out of alphabetical order after %q",
				path,
				lastNonLegacy,
			)
		}
		lastNonLegacy = path
	}

	for path := range legacySubcommands {
		if !seenLegacy[path] {
			t.Errorf("legacy subcommand %q not found in parser model", path)
		}
	}
}

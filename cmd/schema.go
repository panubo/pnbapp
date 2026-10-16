package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/invopop/jsonschema"
	"github.com/panubo/pnbapp/pkg/app"
)

// SchemaCmd implements the schema subcommand.
type SchemaCmd struct{}

// Help provides the long-form manual displayed on "pnbapp schema --help".
func (s *SchemaCmd) Help() string {
	return `Description:
  Prints the JSON Schema for a pnbapp config.yaml to stdout. Custom
  x-* extension keys are permitted; any other unknown top-level property is
  rejected. Useful for feeding to editors and linters for autocomplete and
  validation.

Prerequisites:
  - none; the schema is generated in-process from the config type.

Examples:
  # Print the full schema
  pnbapp schema

  # Inspect a single property with jq
  pnbapp schema | jq .properties.chart

  # Save the schema for editor/linter integration
  pnbapp schema > config.schema.json`
}

// Run executes the schema subcommand.
func (s *SchemaCmd) Run(g *Globals) error {
	stdout := g.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	r := &jsonschema.Reflector{
		DoNotReference:             true,
		ExpandedStruct:             true,
		RequiredFromJSONSchemaTags: true,
	}
	schema := r.Reflect(&app.Config{})
	schema.Description = "JSON Schema for pnbapp config.yaml"

	// Allow patternProperties for "x-" keys
	if schema.PatternProperties == nil {
		schema.PatternProperties = make(map[string]*jsonschema.Schema)
	}
	schema.PatternProperties["^x-"] = &jsonschema.Schema{
		Description: "Custom extension fields",
	}

	// Disallow any other additional top-level properties
	schema.AdditionalProperties = jsonschema.FalseSchema

	data, err := json.MarshalIndent(schema, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal JSON schema: %w", err)
	}

	_, _ = fmt.Fprintln(stdout, string(data))
	return nil
}

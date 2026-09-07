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

package cmd

import (
	"io"

	kongcompletion "github.com/jotaen/kong-completion"
)

// Globals holds options that apply across all subcommands.
type Globals struct {
	DryRun      bool      `name:"dryrun"       help:"Show what would be done without actually doing it."`
	Verbose     bool      `name:"verbose"      help:"Enable verbose output."                             short:"v"`
	KubeVersion string    `name:"kube-version" help:"Target Kubernetes version (default: 1.34)."                   default:"1.34" env:"TARGET_K8S_VERSION"`
	Sops        bool      `name:"sops"         help:"Enable SOPS decryption of secrets (default: true)."           default:"true" env:"SOPS"               negatable:""`
	Stdin       io.Reader `                                                                                                                                             kong:"-"`
	Stdout      io.Writer `                                                                                                                                             kong:"-"`
	Stderr      io.Writer `                                                                                                                                             kong:"-"`
}

// CLI represents the command-line interface.
type CLI struct {
	Globals

	Template     TemplateCmd               `cmd:"" help:"Performs a helm template on a pnbapp directory and outputs the templated Kubernetes manifests."`
	Install      InstallCmd                `cmd:"" help:"Performs a helm upgrade --install on a pnbapp directory."`
	Validate     ValidateCmd               `cmd:"" help:"Validates a pnbapp config.yaml."`
	Schema       SchemaCmd                 `cmd:"" help:"Prints the JSON Schema of the pnbapp config.yaml."`
	Version      VersionCmd                `cmd:"" help:"Print version information."`
	Completion   kongcompletion.Completion `cmd:"" help:"Outputs shell code for initialising tab completions"                                            name:"completion"`
	PostRenderer PostRendererCmd           `cmd:"" help:"Internal post-renderer command utilized by helm."                                               name:"_post_renderer" hidden:""`
	Diff         DiffCmd                   `cmd:"" help:"Compares templated outputs."`
	Migrate      MigrateCmd                `cmd:"" help:"Migrates a legacy config.sh to a modern config.yaml."`
	Bundle       BundleCmd                 `cmd:"" help:"Bundles pnbapps into an OCI artifact and manages pulling and applying them."`
}

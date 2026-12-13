package cmd

import (
	"io"

	kongcompletion "github.com/jotaen/kong-completion"
)

// Globals holds options that apply across all subcommands.
type Globals struct {
	DryRun      bool   `name:"dryrun"       help:"Show what would be done without actually doing it."`
	Verbose     bool   `name:"verbose"      help:"Enable verbose output."                             short:"v"`
	KubeVersion string `name:"kube-version" help:"Target Kubernetes version (default: 1.34)."                   default:"1.34" env:"TARGET_K8S_VERSION"`
	Sops        bool   `name:"sops"         help:"Enable SOPS decryption of secrets (default: true)."           default:"true" env:"SOPS"               negatable:""`

	KubeconformCRDs            bool     `name:"kubeconform-crds"            help:"Add the Datree CRDs catalog schema location so third-party resources are validated (default: enabled). Use --no-kubeconform-crds to validate with only kubeconform's bundled schemas."                  default:"true"                 negatable:""`
	KubeconformSchemaLocations []string `name:"kubeconform-schema-location" help:"Kubeconform schema location (repeatable). When set, overrides the built-in locations entirely. Pass 'default' to use only kubeconform's bundled schemas, which is equivalent to --no-kubeconform-crds."                                             sep:"none"`
	KubeconformCache           bool     `name:"kubeconform-cache"           help:"Cache remotely downloaded kubeconform schemas on disk (default: enabled)."                                                                                                                              default:"true"                 negatable:""`
	KubeconformCacheDir        string   `name:"kubeconform-cache-dir"       help:"Directory for the kubeconform schema cache (default: ~/.cache/kubeconform). Used when schema caching is enabled."                                                                                       default:"~/.cache/kubeconform"`
	// Passthrough holds the raw arguments after a -- separator on the command
	// line (e.g. the extra helm args of "template chart"). kong v1.16 does not
	// treat -- as end-of-flags, so main splits them off before parsing.
	Passthrough []string  `kong:"-"`
	Stdin       io.Reader `kong:"-"`
	Stdout      io.Writer `kong:"-"`
	Stderr      io.Writer `kong:"-"`
}

// CLI represents the command-line interface.
//
// Subcommands are listed in the order they appear in `pnbapp --help`:
// non-legacy commands first, then legacy commands, each group sorted
// alphabetically. Subcommands retained only as legacy transition helpers must
// prefix their cmd help tag with "(LEGACY) " so they are obvious in the list.
type CLI struct {
	Globals

	App          AppCmd                    `cmd:"" help:"Inspects a pnbapp's resolved Helm chart and container images."`
	Bundle       BundleCmd                 `cmd:"" help:"Bundles pnbapps into an OCI artifact and manages pulling and applying them."`
	Completion   kongcompletion.Completion `cmd:"" help:"Outputs shell code for initialising tab completions"                                            name:"completion"`
	Diff         DiffCmd                   `cmd:"" help:"Compares templated outputs."`
	Schema       SchemaCmd                 `cmd:"" help:"Prints the JSON Schema of the pnbapp config.yaml."`
	Template     TemplateCmd               `cmd:"" help:"Performs a helm template on a pnbapp directory and outputs the templated Kubernetes manifests."`
	Update       UpdateCmd                 `cmd:"" help:"Updates a pnbapp's config.yaml and values-base.yaml from a reference source."`
	Validate     ValidateCmd               `cmd:"" help:"Validates a pnbapp config.yaml, chart reference, and YAML files."`
	Version      VersionCmd                `cmd:"" help:"Print version information."`
	PostRenderer PostRendererCmd           `cmd:"" help:"Internal post-renderer command utilized by helm."                                               name:"_post_renderer" hidden:""`

	Install InstallCmd `cmd:"" help:"(LEGACY) Performs a helm upgrade --install on a pnbapp directory."`
	Migrate MigrateCmd `cmd:"" help:"(LEGACY) Migrates a legacy config.sh to a modern config.yaml."`
}

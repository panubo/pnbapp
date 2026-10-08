// Package bundle implements the pnbapp bundle subsystem: packaging a directory
// of pnbapps (plus any raw first-level Kubernetes manifests) into an OCI
// artifact with optional SOPS encryption of embedded secrets, and managing
// pull/watch application of pulled bundles.
package bundle

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// ConfigFileName is the bundle configuration file name.
const ConfigFileName = ".pnbapp-bundle.yaml"

// ListFileName is written into the pull destination directory and records the
// manifest file list of the most recently applied bundle. It is used to
// truncate files that were removed from newer bundles.
const ListFileName = "pnbapp-bundle-list.txt"

// SopsConfig holds SOPS encryption settings for bundle secrets.
type SopsConfig struct {
	KMSKey            string   `yaml:"kms_key"`
	AgeKeys           []string `yaml:"age_keys"`
	EncryptionContext string   `yaml:"encryption_context"`
}

// EncryptionConfig holds the bundle encryption settings. When the whole block
// is absent the bundle is pushed unencrypted.
type EncryptionConfig struct {
	Sops SopsConfig `yaml:"sops"`
}

// PullConfig holds pull-side defaults. CLI flags override these values.
type PullConfig struct {
	DestDir       string `yaml:"destDir"`
	VersionFile   string `yaml:"versionFile"`
	WatchInterval string `yaml:"watchInterval"`
}

// Config is the parsed .pnbapp-bundle.yaml content.
type Config struct {
	Repo       string            `yaml:"repo"`
	Encryption *EncryptionConfig `yaml:"encryption"`
	Pull       PullConfig        `yaml:"pull"`
}

// EncryptionEnabled reports whether SOPS encryption is configured.
func (c *Config) EncryptionEnabled() bool {
	return c.Encryption != nil &&
		(c.Encryption.Sops.KMSKey != "" || len(c.Encryption.Sops.AgeKeys) > 0)
}

// SopsArgs assembles the sops CLI arguments for the configured encryption.
// It returns nil when encryption is not enabled.
func (c *Config) SopsArgs() []string {
	if !c.EncryptionEnabled() {
		return nil
	}
	var args []string
	if c.Encryption.Sops.KMSKey != "" {
		args = append(args, "--kms", c.Encryption.Sops.KMSKey)
	}
	for _, key := range c.Encryption.Sops.AgeKeys {
		args = append(args, "--age", key)
	}
	if c.Encryption.Sops.EncryptionContext != "" {
		args = append(args, "--encryption-context", c.Encryption.Sops.EncryptionContext)
	}
	return args
}

// Validate checks the config for mandatory fields and coherent values.
func (c *Config) Validate() error {
	if c.Repo == "" {
		return fmt.Errorf("repo is required")
	}
	if c.Encryption != nil && !c.EncryptionEnabled() {
		return fmt.Errorf("encryption.sops requires at least one of kms_key or age_keys")
	}
	if c.Pull.WatchInterval != "" {
		if _, err := time.ParseDuration(c.Pull.WatchInterval); err != nil {
			return fmt.Errorf("pull.watchInterval %q is not a valid duration: %w",
				c.Pull.WatchInterval, err)
		}
	}
	return nil
}

// Read parses the bundle config from a reader.
func Read(r io.Reader) (*Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	// An empty file decodes as io.EOF; treat it as an empty config so that
	// Validate reports the missing repo.
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("failed to parse bundle config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// ReadFile parses the bundle config from a file path.
func ReadFile(path string) (*Config, error) {
	// #nosec G304 -- path is supplied by user input and cleaned securely
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open bundle config %s: %w", path, err)
	}
	defer func() { _ = file.Close() }()

	cfg, err := Read(file)
	if err != nil {
		return nil, fmt.Errorf("invalid bundle config %s: %w", path, err)
	}
	return cfg, nil
}

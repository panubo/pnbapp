package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// IgnoreDifference represents ArgoCD Application ignoreDifferences yaml structure.
type IgnoreDifference struct {
	Group        string   `yaml:"group,omitempty"        json:"group,omitempty"`
	Kind         string   `yaml:"kind,omitempty"         json:"kind,omitempty"`
	Name         string   `yaml:"name,omitempty"         json:"name,omitempty"`
	Namespace    string   `yaml:"namespace,omitempty"    json:"namespace,omitempty"`
	JSONPointers []string `yaml:"jsonPointers,omitempty" json:"jsonPointers,omitempty"`
}

// ManagedNamespaceMetadata represents metadata for the managed namespace.
type ManagedNamespaceMetadata struct {
	Labels      map[string]string `yaml:"labels,omitempty"      json:"labels,omitempty"`
	Annotations map[string]string `yaml:"annotations,omitempty" json:"annotations,omitempty"`
}

// AdditionalHelmOptions represents options to pass to helm.
type AdditionalHelmOptions struct {
	SkipCrds             *bool  `yaml:"skipCrds,omitempty"             json:"skipCrds,omitempty"`
	SkipTests            *bool  `yaml:"skipTests,omitempty"            json:"skipTests,omitempty"`
	PassCredentials      *bool  `yaml:"passCredentials,omitempty"      json:"passCredentials,omitempty"`
	SkipSchemaValidation *bool  `yaml:"skipSchemaValidation,omitempty" json:"skipSchemaValidation,omitempty"`
	Version              string `yaml:"version,omitempty"              json:"version,omitempty"`
}

// Config represents the complete pnbapp config.yaml format.
type Config struct {
	Chart                       string                    `yaml:"chart"                                 json:"chart"`
	RepoURL                     string                    `yaml:"repoURL,omitempty"                     json:"repoURL,omitempty"`
	TargetRevision              string                    `yaml:"targetRevision,omitempty"              json:"targetRevision,omitempty"`
	ExtraValues                 []string                  `yaml:"extraValues,omitempty"                 json:"extraValues,omitempty"`
	ExtrasDir                   *bool                     `yaml:"extrasDir,omitempty"                   json:"extrasDir,omitempty"`
	ReleaseName                 string                    `yaml:"releaseName,omitempty"                 json:"releaseName,omitempty"`
	CreateNamespace             *bool                     `yaml:"createNamespace,omitempty"             json:"createNamespace,omitempty"`
	DestNamespace               string                    `yaml:"destNamespace,omitempty"               json:"destNamespace,omitempty"`
	AppName                     string                    `yaml:"appName,omitempty"                     json:"appName,omitempty"`
	PreserveResourcesOnDeletion *bool                     `yaml:"preserveResourcesOnDeletion,omitempty" json:"preserveResourcesOnDeletion,omitempty"`
	AdditionalSyncOptions       []string                  `yaml:"additionalSyncOptions,omitempty"       json:"additionalSyncOptions,omitempty"`
	AutoSync                    *bool                     `yaml:"autoSync,omitempty"                    json:"autoSync,omitempty"`
	IgnoreDifferences           []IgnoreDifference        `yaml:"ignoreDifferences,omitempty"           json:"ignoreDifferences,omitempty"`
	DestServer                  string                    `yaml:"destServer,omitempty"                  json:"destServer,omitempty"`
	Labels                      map[string]string         `yaml:"labels,omitempty"                      json:"labels,omitempty"`
	Annotations                 map[string]string         `yaml:"annotations,omitempty"                 json:"annotations,omitempty"`
	ManagedNamespaceMetadata    *ManagedNamespaceMetadata `yaml:"managedNamespaceMetadata,omitempty"    json:"managedNamespaceMetadata,omitempty"`
	AdditionalHelmOptions       *AdditionalHelmOptions    `yaml:"additionalHelmOptions,omitempty"       json:"additionalHelmOptions,omitempty"`
	Extensions                  map[string]interface{}    `yaml:",inline"                               json:"-"`
}

// ErrDecode indicates that a config.yaml failed strict decoding (malformed
// YAML, duplicate keys, unknown top-level fields, or fields without the
// required "x-" extension prefix). Check the config with "pnbapp validate"
// for details.
var ErrDecode = errors.New("failed to decode config.yaml")

// Read parses the YAML configuration from an io.Reader.
func Read(r io.Reader) (*Config, error) {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true) // Enforce strict field checking to help catch spelling typos!

	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDecode, err)
	}

	// Validate extensions - only allow keys prefixed with "x-"
	for k := range cfg.Extensions {
		if !strings.HasPrefix(k, "x-") {
			return nil, fmt.Errorf(
				"%w: unknown field %q (top-level fields must be valid config keys or prefixed with 'x-')",
				ErrDecode,
				k,
			)
		}
	}

	return &cfg, nil
}

// ReadFile reads and parses the YAML configuration from a file path.
func ReadFile(filePath string) (*Config, error) {
	// #nosec G304 -- filePath is supplied by user input and cleaned securely
	f, err := os.Open(filepath.Clean(filePath))
	if err != nil {
		return nil, fmt.Errorf("failed to open config file: %w", err)
	}
	defer func() { _ = f.Close() }()

	return Read(f)
}

// ValidateYAMLFile reads a file and checks that every YAML document in it is
// syntactically valid. It does not interpret the content.
func ValidateYAMLFile(filePath string) error {
	// #nosec G304 -- filePath is supplied by user input and cleaned securely
	f, err := os.Open(filepath.Clean(filePath))
	if err != nil {
		return fmt.Errorf("failed to open YAML file: %w", err)
	}
	defer func() { _ = f.Close() }()

	dec := yaml.NewDecoder(f)
	for {
		var doc interface{}
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("invalid YAML: %w", err)
		}
	}
}

// Validate checks the configuration for semantic correctness and required fields.
func (c *Config) Validate() error {
	if c.Chart == "" {
		return fmt.Errorf("validation error: 'chart' field is required and cannot be empty")
	}
	return nil
}

// CreateNamespaceEnabled reports whether namespace creation is enabled.
// The `createNamespace` key is optional and defaults to true, matching the
// ArgoCD appset default (absent or true enable the CreateNamespace=true sync
// option); only an explicit `createNamespace: false` disables it.
func (c *Config) CreateNamespaceEnabled() bool {
	return c.CreateNamespace == nil || *c.CreateNamespace
}

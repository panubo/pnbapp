package sops

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// CleanFakeKeys recursively walks a YAML node map/slice and deletes "sops"
// and any keys with a value containing "type:comment".
func CleanFakeKeys(node interface{}) interface{} {
	switch typedNode := node.(type) {
	case map[string]interface{}:
		delete(typedNode, "sops")
		for k, v := range typedNode {
			if strVal, ok := v.(string); ok && strings.Contains(strVal, "type:comment") {
				delete(typedNode, k)
			} else {
				typedNode[k] = CleanFakeKeys(v)
			}
		}
		return typedNode

	case []interface{}:
		for i, v := range typedNode {
			typedNode[i] = CleanFakeKeys(v)
		}
		return typedNode
	}

	return node
}

// CleanFakeContent reads a YAML byte stream and returns a cleaned version
// with SOPS metadata and comment keys removed.
func CleanFakeContent(data []byte) ([]byte, error) {
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("failed to unmarshal YAML for SOPS fake cleaning: %w", err)
	}

	cleaned := CleanFakeKeys(raw)

	out, err := yaml.Marshal(cleaned)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal cleaned YAML: %w", err)
	}

	return out, nil
}

// CleanFakeFile reads, cleans, and returns the cleaned YAML file content.
func CleanFakeFile(filePath string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Clean(filePath))
	if err != nil {
		return nil, err
	}
	return CleanFakeContent(data)
}

// IsSopsFile returns true if the YAML file contains a top-level "sops" key.
func IsSopsFile(filePath string) bool {
	data, err := os.ReadFile(filepath.Clean(filePath))
	if err != nil {
		return false
	}
	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		if strings.TrimSpace(line) == "sops:" {
			return true
		}
	}
	return false
}

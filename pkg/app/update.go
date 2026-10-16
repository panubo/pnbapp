package app

import (
	"bytes"
	"fmt"
	"reflect"

	"gopkg.in/yaml.v3"
)

// PnbRef returns the value of the "x-pnb-ref" extension in the config. The
// value is the relative path of this pnbapp under a reference source
// (e.g. "apps/argocd" within a reference-kubernetes checkout). The boolean
// result reports whether a non-empty string value is present.
func PnbRef(c *Config) (string, bool) {
	if c == nil || c.Extensions == nil {
		return "", false
	}
	v, ok := c.Extensions["x-pnb-ref"]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return "", false
	}
	return s, true
}

// Merge deep-merges two YAML documents and returns the merged document.
//
// The reference document takes priority over the local document:
//   - nested mappings are merged recursively,
//   - any other value (scalars, sequences) in the reference replaces the
//     local value wholesale,
//   - keys only present in the local document are preserved,
//   - keys only present in the reference document are appended.
//
// This mirrors the behaviour of the legacy pnbapp script's
// `yq eval-all '. as $item ireduce ({}; . * $item)' local ref` merge.
func Merge(local, ref []byte) ([]byte, error) {
	localNode, err := parseDocument(local)
	if err != nil {
		return nil, fmt.Errorf("failed to parse local YAML document: %w", err)
	}
	refNode, err := parseDocument(ref)
	if err != nil {
		return nil, fmt.Errorf("failed to parse reference YAML document: %w", err)
	}

	merged := mergeNodes(localNode, refNode)

	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	if err := enc.Encode(merged); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("failed to encode merged YAML document: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("failed to encode merged YAML document: %w", err)
	}
	return out.Bytes(), nil
}

// YAMLEqual reports whether two YAML documents decode to equivalent values,
// ignoring formatting differences (indentation, quoting, key order).
// Documents that fail to decode are only equal when they are identical
// byte-for-byte.
func YAMLEqual(a, b []byte) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var da, db interface{}
	if err := yaml.Unmarshal(a, &da); err != nil {
		return false
	}
	if err := yaml.Unmarshal(b, &db); err != nil {
		return false
	}
	return reflect.DeepEqual(da, db)
}

// parseDocument unmarshals data into a root yaml.Node. Empty or missing
// documents are normalised to an empty mapping node so they can be merged
// with any other mapping.
func parseDocument(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			doc = yaml.Node{Kind: yaml.MappingNode}
		} else {
			doc = *doc.Content[0]
		}
	}
	if doc.Kind == 0 {
		doc.Kind = yaml.MappingNode
	}
	return &doc, nil
}

// mergeNodes merges ref on top of local, with ref taking priority on any
// conflict. Both nodes are assumed to have been normalised by
// parseDocument.
func mergeNodes(local, ref *yaml.Node) *yaml.Node {
	if local.Kind != yaml.MappingNode || ref.Kind != yaml.MappingNode {
		// The reference wins for anything that is not a mapping on both sides.
		return ref
	}

	out := *local
	out.Content = make([]*yaml.Node, len(local.Content), len(local.Content)+len(ref.Content))
	copy(out.Content, local.Content)

	for i := 0; i+1 < len(ref.Content); i += 2 {
		refKey := ref.Content[i]
		refVal := ref.Content[i+1]

		localIdx := -1
		for j := 0; j+1 < len(local.Content); j += 2 {
			if local.Content[j].Value == refKey.Value {
				localIdx = j
				break
			}
		}

		if localIdx >= 0 {
			// Keep the local key node (preserves key formatting/comments) and
			// replace the value with the merged result.
			out.Content[localIdx+1] = mergeNodes(local.Content[localIdx+1], refVal)
		} else {
			out.Content = append(out.Content, refKey, refVal)
		}
	}

	return &out
}

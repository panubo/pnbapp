// Package filter implements conjunctive manifest filtering for rendered
// Kubernetes YAML streams.
//
// Semantics (Conjunctive Normal Form):
//   - Comma-separated constraints within a single --filter flag act as a
//     logical AND boundary.
//   - Repeated --filter flags act as a logical OR boundary.
//
// Supported constraint syntax:
//   - kind=<value>: resource kind (case-insensitive).
//   - name=<value>: metadata.name (case-insensitive).
//   - label:<key>=<value>: label key/value pair (exact match).
//   - label:<key>: label key existence.
//   - annotation:<key>=<value>: annotation key/value pair (exact match).
//   - annotation:<key>: annotation key existence.
package filter

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrEmptyConstraint is returned when a filter flag contains an empty
// constraint (e.g. a trailing comma).
var ErrEmptyConstraint = errors.New("empty filter constraint")

// ErrBadConstraint is returned when a constraint does not match the expected
// syntax.
var ErrBadConstraint = errors.New("invalid filter constraint syntax")

// Constraint is a single filter predicate against a Kubernetes manifest.
// Zero-value fields are not matched.
type Constraint struct {
	Kind              string
	Name              string
	LabelKey          string
	LabelValue        string
	AnnotationKey     string
	AnnotationValue   string
	LabelKeyOnly      bool
	AnnotationKeyOnly bool
}

// ParseFilters parses --filter flags into OR groups of AND constraints.
// Each flag is split on commas into an AND group; the returned slice contains
// one group per flag.
func ParseFilters(flags []string) ([][]Constraint, error) {
	var groups [][]Constraint
	for i, flag := range flags {
		group := []Constraint{}
		for _, part := range strings.Split(flag, ",") {
			c, err := ParseConstraint(part)
			if err != nil {
				return nil, fmt.Errorf("--filter %d: %w", i+1, err)
			}
			group = appendConstraint(group, c)
		}
		groups = append(groups, group)
	}
	return groups, nil
}

// appendConstraint adds c to group, with last-one-wins semantics for the
// single-valued kind/name constraints (consistent with label/annotation
// handling, where a duplicate key keeps its last occurrence). This prevents
// repeated keys like "kind=Pod,kind=Service" from silently AND-ing together.
func appendConstraint(group []Constraint, c Constraint) []Constraint {
	for i := range group {
		switch {
		case c.Kind != "" && group[i].Kind != "":
			group[i] = c
			return group
		case c.Name != "" && group[i].Name != "":
			group[i] = c
			return group
		}
	}
	return append(group, c)
}

// ParseConstraint parses a single constraint such as "kind=Deployment" or
// "label:tier=backend".
func ParseConstraint(s string) (Constraint, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Constraint{}, ErrEmptyConstraint
	}

	if v, ok := strings.CutPrefix(s, "kind="); ok {
		if v == "" {
			return Constraint{}, fmt.Errorf("%w: %q (expected kind=<value>)", ErrBadConstraint, s)
		}
		return Constraint{Kind: v}, nil
	}
	if s == "kind" {
		return Constraint{}, fmt.Errorf("%w: %q (expected kind=<value>)", ErrBadConstraint, s)
	}

	if v, ok := strings.CutPrefix(s, "name="); ok {
		if v == "" {
			return Constraint{}, fmt.Errorf("%w: %q (expected name=<value>)", ErrBadConstraint, s)
		}
		return Constraint{Name: v}, nil
	}
	if s == "name" {
		return Constraint{}, fmt.Errorf("%w: %q (expected name=<value>)", ErrBadConstraint, s)
	}

	var c Constraint
	if v, ok := strings.CutPrefix(s, "label:"); ok {
		key, value, keyOnly, err := parseKeyValue("label", v, s)
		if err != nil {
			return Constraint{}, err
		}
		c = Constraint{LabelKey: key, LabelValue: value, LabelKeyOnly: keyOnly}
		return c, nil
	}

	if v, ok := strings.CutPrefix(s, "annotation:"); ok {
		key, value, keyOnly, err := parseKeyValue("annotation", v, s)
		if err != nil {
			return Constraint{}, err
		}
		c = Constraint{AnnotationKey: key, AnnotationValue: value, AnnotationKeyOnly: keyOnly}
		return c, nil
	}

	return Constraint{}, fmt.Errorf(
		"%w: %q (expected kind=<value>, name=<value>, label:<key>[=<value>], or annotation:<key>[=<value>])",
		ErrBadConstraint,
		s,
	)
}

// parseKeyValue parses "<key>" or "<key>=<value>" for label/annotation
// constraints, returning the key, the value (empty when key-only), and
// whether the constraint is a key-existence check.
func parseKeyValue(kindName, v, original string) (key, value string, keyOnly bool, err error) {
	if v == "" {
		err = fmt.Errorf(
			"%w: %q (expected %s:<key>[=<value>])",
			ErrBadConstraint,
			original,
			kindName,
		)
		return "", "", false, err
	}
	key, value, hasValue := strings.Cut(v, "=")
	if key == "" {
		err = fmt.Errorf(
			"%w: %q (empty key in %s constraint)",
			ErrBadConstraint,
			original,
			kindName,
		)
		return "", "", false, err
	}
	if !hasValue {
		return key, "", true, nil
	}
	return key, value, false, nil
}

// FilterYAML filters a multi-document Kubernetes YAML stream, returning only
// the documents that match at least one AND group (groups are ORed together).
// Non-matching documents, empty documents, and non-mapping documents are
// dropped. Matching documents are emitted as their original text so that the
// helm-formatted output (key order, quoting, comments, indentation) is
// preserved byte-for-byte; only trailing whitespace at document boundaries is
// normalised.
func FilterYAML(raw []byte, groups [][]Constraint) ([]byte, error) {
	var out bytes.Buffer
	for _, chunk := range splitDocuments(string(raw)) {
		matched, err := docMatchesChunk([]byte(chunk), groups)
		if err != nil {
			return nil, err
		}
		if !matched {
			continue
		}
		out.WriteString(strings.TrimRight(chunk, " \t\r\n"))
		out.WriteByte('\n')
	}
	return out.Bytes(), nil
}

// docMatchesChunk parses a raw document chunk (comments and blank lines
// allowed) and reports whether it matches any of the OR groups. Chunks that
// contain no YAML document (e.g. only comments or whitespace) never match.
// A chunk with real YAML content that fails to parse is a hard error.
func docMatchesChunk(chunk []byte, groups [][]Constraint) (bool, error) {
	if isBlankChunk(chunk) {
		return false, nil
	}
	var node yaml.Node
	if decErr := yaml.Unmarshal(chunk, &node); decErr != nil {
		return false, fmt.Errorf("failed to parse YAML stream: %w", decErr)
	}
	if node.Kind == 0 {
		return false, nil
	}
	return matchesDoc(&node, groups), nil
}

// isBlankChunk reports whether the chunk contains no YAML content at all.
func isBlankChunk(chunk []byte) bool {
	for _, line := range strings.Split(string(chunk), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			return false
		}
	}
	return true
}

// splitDocuments splits a YAML stream into raw per-document chunks at
// column-0 "---" separator lines. Embedded "---" lines inside block scalars
// or multi-line quoted scalars are always indented, so this is safe. Each
// chunk keeps its leading "---" line when present.
func splitDocuments(raw string) []string {
	var chunks []string
	var cur *strings.Builder
	flush := func() {
		if cur != nil {
			chunks = append(chunks, cur.String())
			cur = nil
		}
	}
	for _, line := range strings.Split(raw, "\n") {
		if isDocSeparator(line) {
			flush()
			cur = &strings.Builder{}
			cur.WriteString(line)
			continue
		}
		if cur == nil {
			cur = &strings.Builder{}
		}
		if cur.Len() > 0 {
			cur.WriteByte('\n')
		}
		cur.WriteString(line)
	}
	flush()
	return chunks
}

// isDocSeparator reports whether the line is a YAML document start marker.
func isDocSeparator(line string) bool {
	if !strings.HasPrefix(line, "---") {
		return false
	}
	if len(line) > 3 && line[3] != ' ' && line[3] != '\t' {
		return false
	}
	return true
}

// matchesDoc reports whether the given YAML node matches any of the OR groups.
func matchesDoc(node *yaml.Node, groups [][]Constraint) bool {
	if len(groups) == 0 {
		return true
	}
	root := node
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		root = root.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return false
	}

	doc := mappingIndex(root)
	kind := scalarValue(doc["kind"])
	meta := doc["metadata"]

	for _, group := range groups {
		if matchesGroup(group, kind, meta) {
			return true
		}
	}
	return false
}

// matchesGroup reports whether all constraints in the group hold (AND).
func matchesGroup(group []Constraint, kind string, meta *yaml.Node) bool {
	for _, c := range group {
		switch {
		case c.Kind != "":
			if !strings.EqualFold(c.Kind, kind) {
				return false
			}
		case c.Name != "":
			name := scalarValue(mappingValue(meta, "name"))
			if !strings.EqualFold(c.Name, name) {
				return false
			}
		case c.LabelKey != "":
			labels := mappingValue(meta, "labels")
			if labels == nil {
				return false
			}
			lv := mappingValue(labels, c.LabelKey)
			if c.LabelKeyOnly {
				if lv == nil {
					return false
				}
			} else if scalarValue(lv) != c.LabelValue {
				return false
			}
		case c.AnnotationKey != "":
			annotations := mappingValue(meta, "annotations")
			if annotations == nil {
				return false
			}
			av := mappingValue(annotations, c.AnnotationKey)
			if c.AnnotationKeyOnly {
				if av == nil {
					return false
				}
			} else if scalarValue(av) != c.AnnotationValue {
				return false
			}
		}
	}
	return true
}

// mappingIndex builds a key-name to value-node index for a mapping node.
// Duplicate keys are ignored (last occurrence wins).
func mappingIndex(n *yaml.Node) map[string]*yaml.Node {
	m := make(map[string]*yaml.Node, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Kind == yaml.ScalarNode {
			m[n.Content[i].Value] = n.Content[i+1]
		}
	}
	return m
}

// mappingValue returns the value node for key in a mapping node, or nil if
// the node is not a mapping or the key is absent.
func mappingValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	if v, ok := mappingIndex(n)[key]; ok {
		return v
	}
	return nil
}

// scalarValue returns the string value of a scalar node, or "" for nil or
// non-scalar nodes.
func scalarValue(n *yaml.Node) string {
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return n.Value
}

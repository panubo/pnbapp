// Package chart parses Helm chart metadata and extracts the container images
// used by a chart.
package chart

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

// ImagesAnnotation is the Chart.yaml annotation that lists the container
// images published by a chart (used by Artifact Hub).
const ImagesAnnotation = "artifacthub.io/images"

// Image source types.
const (
	SourceTypeChartYAML = "chart.yaml"
	SourceTypeManifest  = "manifest"
)

// Metadata holds the chart metadata fields used by pnbapp.
type Metadata struct {
	APIVersion  string            `yaml:"apiVersion"`
	Name        string            `yaml:"name"`
	Version     string            `yaml:"version"`
	AppVersion  string            `yaml:"appVersion"`
	Annotations map[string]string `yaml:"annotations"`
}

// Image describes a container image reference and every place it is defined.
type Image struct {
	Image   string        `json:"image"   yaml:"image"`
	Sources []ImageSource `json:"sources" yaml:"sources"`
}

// ImageSource describes one place where an image reference was found. It is a
// union of Chart.yaml-annotation and rendered-manifest source details; the
// marshalling methods emit only the fields relevant to the source Type.
type ImageSource struct {
	Type string
	// Chart.yaml annotation source fields.
	Annotation string
	EntryName  string
	// Rendered manifest source fields.
	Document      int
	APIVersion    string
	Kind          string
	Namespace     *string
	Name          string
	FieldPath     string
	ContainerType string
	ContainerName string
}

// String renders the source for the human-readable table output.
func (s ImageSource) String() string {
	switch s.Type {
	case SourceTypeChartYAML:
		if s.EntryName != "" {
			return fmt.Sprintf("Chart.yaml (%s: %s)", s.Annotation, s.EntryName)
		}
		return fmt.Sprintf("Chart.yaml (%s)", s.Annotation)
	case SourceTypeManifest:
		source := fmt.Sprintf("rendered manifest #%d", s.Document)
		switch {
		case s.Kind != "" && s.Name != "":
			return fmt.Sprintf("%s (%s/%s)", source, s.Kind, s.Name)
		case s.Kind != "":
			return fmt.Sprintf("%s (%s)", source, s.Kind)
		default:
			return source
		}
	default:
		return s.Type
	}
}

// MarshalJSON emits a flat source object tailored to the source type.
func (s ImageSource) MarshalJSON() ([]byte, error) {
	switch s.Type {
	case SourceTypeChartYAML:
		return json.Marshal(struct {
			Type       string `json:"type"`
			Annotation string `json:"annotation"`
			EntryName  string `json:"entryName,omitempty"`
		}{
			Type:       s.Type,
			Annotation: s.Annotation,
			EntryName:  s.EntryName,
		})
	case SourceTypeManifest:
		return json.Marshal(struct {
			Type          string  `json:"type"`
			Document      int     `json:"document"`
			APIVersion    string  `json:"apiVersion"`
			Kind          string  `json:"kind"`
			Namespace     *string `json:"namespace"`
			Name          string  `json:"name"`
			FieldPath     string  `json:"fieldPath"`
			ContainerType string  `json:"containerType,omitempty"`
			ContainerName string  `json:"containerName,omitempty"`
		}{
			Type:          s.Type,
			Document:      s.Document,
			APIVersion:    s.APIVersion,
			Kind:          s.Kind,
			Namespace:     s.Namespace,
			Name:          s.Name,
			FieldPath:     s.FieldPath,
			ContainerType: s.ContainerType,
			ContainerName: s.ContainerName,
		})
	default:
		return json.Marshal(struct {
			Type string `json:"type"`
		}{Type: s.Type})
	}
}

// MarshalYAML emits a flat source object tailored to the source type.
func (s ImageSource) MarshalYAML() (interface{}, error) {
	switch s.Type {
	case SourceTypeChartYAML:
		return struct {
			Type       string `yaml:"type"`
			Annotation string `yaml:"annotation"`
			EntryName  string `yaml:"entryName,omitempty"`
		}{
			Type:       s.Type,
			Annotation: s.Annotation,
			EntryName:  s.EntryName,
		}, nil
	case SourceTypeManifest:
		return struct {
			Type          string  `yaml:"type"`
			Document      int     `yaml:"document"`
			APIVersion    string  `yaml:"apiVersion"`
			Kind          string  `yaml:"kind"`
			Namespace     *string `yaml:"namespace"`
			Name          string  `yaml:"name"`
			FieldPath     string  `yaml:"fieldPath"`
			ContainerType string  `yaml:"containerType,omitempty"`
			ContainerName string  `yaml:"containerName,omitempty"`
		}{
			Type:          s.Type,
			Document:      s.Document,
			APIVersion:    s.APIVersion,
			Kind:          s.Kind,
			Namespace:     s.Namespace,
			Name:          s.Name,
			FieldPath:     s.FieldPath,
			ContainerType: s.ContainerType,
			ContainerName: s.ContainerName,
		}, nil
	default:
		return struct {
			Type string `yaml:"type"`
		}{Type: s.Type}, nil
	}
}

// MetadataFromYAML parses chart metadata from Chart.yaml.
func MetadataFromYAML(data []byte) (*Metadata, error) {
	var metadata Metadata
	if err := yaml.Unmarshal(data, &metadata); err != nil {
		return nil, fmt.Errorf("failed to parse Chart.yaml: %w", err)
	}
	return &metadata, nil
}

// AnnotationImagesFromYAML returns the images declared in the chart's
// artifacthub.io/images annotation. Charts without the annotation (or with an
// empty one) return no images.
func AnnotationImagesFromYAML(data []byte) ([]Image, error) {
	metadata, err := MetadataFromYAML(data)
	if err != nil {
		return nil, err
	}

	raw, ok := metadata.Annotations[ImagesAnnotation]
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, nil
	}

	images, err := parseAnnotationImages(raw)
	if err != nil {
		return nil, fmt.Errorf(
			"failed to parse Chart.yaml annotation %s: %w",
			ImagesAnnotation,
			err,
		)
	}
	return images, nil
}

// parseAnnotationImages parses the YAML document stored in the
// artifacthub.io/images annotation. The conventional form is a list of
// mappings with "name" and "image" keys; a list of plain image strings is also
// accepted.
func parseAnnotationImages(raw string) ([]Image, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}

	root := doc.Content[0]
	if root.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("expected a YAML list of images")
	}

	var images []Image
	for _, item := range root.Content {
		switch item.Kind {
		case yaml.MappingNode:
			image := mappingScalar(item, "image")
			if image == "" {
				continue
			}
			images = append(images, Image{
				Image: image,
				Sources: []ImageSource{{
					Type:       SourceTypeChartYAML,
					Annotation: ImagesAnnotation,
					EntryName:  mappingScalar(item, "name"),
				}},
			})
		case yaml.ScalarNode:
			image := strings.TrimSpace(item.Value)
			if image != "" {
				images = append(images, Image{
					Image: image,
					Sources: []ImageSource{{
						Type:       SourceTypeChartYAML,
						Annotation: ImagesAnnotation,
					}},
				})
			}
		}
	}
	return images, nil
}

// ImagesFromManifests extracts image references from rendered Kubernetes YAML.
// It walks every YAML document recursively and records each mapping value whose
// key is "image", including the rendered resource identity and field path.
func ImagesFromManifests(data []byte) ([]Image, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var images []Image
	documentIndex := 0

	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("failed to parse rendered YAML: %w", err)
		}
		if len(doc.Content) == 0 {
			continue
		}

		root := doc.Content[0]
		if isEmptyYAMLNode(root) {
			continue
		}
		documentIndex++

		context := manifestContextFor(documentIndex, root)
		if context.Kind == "List" {
			items := mappingValue(root, "items")
			if items != nil && items.Kind == yaml.SequenceNode {
				for _, item := range items.Content {
					walkManifestImages(item, manifestContextFor(documentIndex, item), &images)
				}
				continue
			}
		}

		walkManifestImages(root, context, &images)
	}
	return images, nil
}

// MergeImages merges image groups, grouping sources by image reference and
// dropping duplicate sources.
func MergeImages(groups ...[]Image) []Image {
	merged := make([]Image, 0)
	index := make(map[string]int)

	for _, group := range groups {
		for _, image := range group {
			position, ok := index[image.Image]
			if !ok {
				image.Sources = append([]ImageSource(nil), image.Sources...)
				index[image.Image] = len(merged)
				merged = append(merged, image)
				continue
			}
			merged[position].Sources = appendUniqueSources(merged[position].Sources, image.Sources)
		}
	}
	return merged
}

func appendUniqueSources(existing, incoming []ImageSource) []ImageSource {
	for _, source := range incoming {
		found := false
		for _, current := range existing {
			if sameSource(current, source) {
				found = true
				break
			}
		}
		if !found {
			existing = append(existing, source)
		}
	}
	return existing
}

func sameSource(a, b ImageSource) bool {
	return a.Type == b.Type &&
		a.Annotation == b.Annotation &&
		a.EntryName == b.EntryName &&
		a.Document == b.Document &&
		a.APIVersion == b.APIVersion &&
		a.Kind == b.Kind &&
		sameOptionalString(a.Namespace, b.Namespace) &&
		a.Name == b.Name &&
		a.FieldPath == b.FieldPath &&
		a.ContainerType == b.ContainerType &&
		a.ContainerName == b.ContainerName
}

func sameOptionalString(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

type manifestContext struct {
	Document      int
	APIVersion    string
	Kind          string
	Namespace     *string
	Name          string
	FieldPath     string
	ContainerType string
	ContainerName string
}

func manifestContextFor(documentIndex int, node *yaml.Node) manifestContext {
	return manifestContext{
		Document:   documentIndex,
		APIVersion: mappingScalar(node, "apiVersion"),
		Kind:       mappingScalar(node, "kind"),
		Namespace:  optionalString(nestedScalar(node, "metadata", "namespace")),
		Name:       nestedScalar(node, "metadata", "name"),
	}
}

func isEmptyYAMLNode(node *yaml.Node) bool {
	return node.Kind == 0 ||
		(node.Kind == yaml.ScalarNode && node.Tag == "!!null" && strings.TrimSpace(node.Value) == "")
}

func walkManifestImages(node *yaml.Node, context manifestContext, images *[]Image) {
	if node == nil {
		return
	}

	switch node.Kind {
	case yaml.DocumentNode:
		for _, child := range node.Content {
			walkManifestImages(child, context, images)
		}
	case yaml.SequenceNode:
		for index, child := range node.Content {
			childContext := context
			childContext.FieldPath = sequenceFieldPath(context.FieldPath, index)
			walkManifestImages(child, childContext, images)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i]
			value := node.Content[i+1]
			if key.Kind != yaml.ScalarNode {
				continue
			}

			fieldPath := joinFieldPath(context.FieldPath, key.Value)
			if key.Value == "image" && value.Kind == yaml.ScalarNode {
				image := strings.TrimSpace(value.Value)
				if image != "" {
					*images = append(*images, Image{
						Image: image,
						Sources: []ImageSource{{
							Type:          SourceTypeManifest,
							Document:      context.Document,
							APIVersion:    context.APIVersion,
							Kind:          context.Kind,
							Namespace:     context.Namespace,
							Name:          context.Name,
							FieldPath:     fieldPath,
							ContainerType: context.ContainerType,
							ContainerName: context.ContainerName,
						}},
					})
				}
			}

			if isContainerListKey(key.Value) && value.Kind == yaml.SequenceNode {
				for index, item := range value.Content {
					itemContext := context
					itemContext.FieldPath = sequenceFieldPath(fieldPath, index)
					itemContext.ContainerType = key.Value
					itemContext.ContainerName = mappingScalar(item, "name")
					walkManifestImages(item, itemContext, images)
				}
				continue
			}

			childContext := context
			childContext.FieldPath = fieldPath
			walkManifestImages(value, childContext, images)
		}
	}
}

func isContainerListKey(key string) bool {
	switch key {
	case "containers", "initContainers", "ephemeralContainers":
		return true
	default:
		return false
	}
}

func joinFieldPath(parent, key string) string {
	if parent == "" {
		return key
	}
	return parent + "." + key
}

func sequenceFieldPath(parent string, index int) string {
	return fmt.Sprintf("%s[%d]", parent, index)
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Kind == yaml.ScalarNode && node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func mappingScalar(node *yaml.Node, key string) string {
	value := mappingValue(node, key)
	if value == nil || value.Kind != yaml.ScalarNode {
		return ""
	}
	return strings.TrimSpace(value.Value)
}

func nestedScalar(node *yaml.Node, keys ...string) string {
	current := node
	for _, key := range keys {
		current = mappingValue(current, key)
		if current == nil {
			return ""
		}
	}
	if current.Kind != yaml.ScalarNode {
		return ""
	}
	return strings.TrimSpace(current.Value)
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

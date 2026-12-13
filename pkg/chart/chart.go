// Package chart parses Helm chart metadata and extracts the container images
// used by a chart.
package chart

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

// ImagesAnnotation is the Chart.yaml annotation that lists the container
// images published by a chart (used by Artifact Hub).
const ImagesAnnotation = "artifacthub.io/images"

// ImageUse describes a single container image reference and where it is
// defined.
type ImageUse struct {
	// Image is the image reference exactly as written in the source.
	Image string
	// Source identifies where the image was found, such as a Chart.yaml
	// annotation or a rendered Kubernetes resource.
	Source string
}

// AnnotationImagesFromYAML returns the images declared in the chart's
// artifacthub.io/images annotation. Charts without the annotation (or with an
// empty one) return no images.
func AnnotationImagesFromYAML(data []byte) ([]ImageUse, error) {
	var meta struct {
		Annotations map[string]string `yaml:"annotations"`
	}
	if err := yaml.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("failed to parse Chart.yaml: %w", err)
	}

	raw, ok := meta.Annotations[ImagesAnnotation]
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
func parseAnnotationImages(raw string) ([]ImageUse, error) {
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

	var images []ImageUse
	for _, item := range root.Content {
		switch item.Kind {
		case yaml.MappingNode:
			image := mappingScalar(item, "image")
			if image == "" {
				continue
			}
			source := fmt.Sprintf("Chart.yaml (%s", ImagesAnnotation)
			if name := mappingScalar(item, "name"); name != "" {
				source += ": " + name
			}
			source += ")"
			images = append(images, ImageUse{Image: image, Source: source})
		case yaml.ScalarNode:
			image := strings.TrimSpace(item.Value)
			if image != "" {
				images = append(images, ImageUse{
					Image:  image,
					Source: fmt.Sprintf("Chart.yaml (%s)", ImagesAnnotation),
				})
			}
		}
	}
	return images, nil
}

// ImagesFromManifests extracts image references from rendered Kubernetes YAML.
// It walks every YAML document recursively and records each mapping value whose
// key is "image". Document/resource identity is used to describe where the
// image was found.
func ImagesFromManifests(data []byte) ([]ImageUse, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var images []ImageUse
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
		source := resourceSource(documentIndex, root)

		// A kind: List wraps resources whose own identity is more useful than
		// the list's identity.
		if mappingScalar(root, "kind") == "List" {
			items := mappingValue(root, "items")
			if items != nil && items.Kind == yaml.SequenceNode {
				for _, item := range items.Content {
					walkImages(item, resourceSource(documentIndex, item), &images)
				}
				continue
			}
		}

		walkImages(root, source, &images)
	}
	return images, nil
}

func isEmptyYAMLNode(node *yaml.Node) bool {
	return node.Kind == 0 ||
		(node.Kind == yaml.ScalarNode && node.Tag == "!!null" && strings.TrimSpace(node.Value) == "")
}

func resourceSource(documentIndex int, node *yaml.Node) string {
	source := fmt.Sprintf("rendered manifest #%d", documentIndex)
	kind := mappingScalar(node, "kind")
	name := nestedScalar(node, "metadata", "name")

	switch {
	case kind != "" && name != "":
		return fmt.Sprintf("%s (%s/%s)", source, kind, name)
	case kind != "":
		return fmt.Sprintf("%s (%s)", source, kind)
	default:
		return source
	}
}

func walkImages(node *yaml.Node, source string, images *[]ImageUse) {
	if node == nil {
		return
	}

	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, child := range node.Content {
			walkImages(child, source, images)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i]
			value := node.Content[i+1]
			if key.Kind == yaml.ScalarNode && key.Value == "image" &&
				value.Kind == yaml.ScalarNode {
				if image := strings.TrimSpace(value.Value); image != "" {
					*images = append(*images, ImageUse{Image: image, Source: source})
				}
			}
			walkImages(value, source, images)
		}
	}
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

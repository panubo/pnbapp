package chart

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAnnotationImages(t *testing.T) {
	t.Run("name and image list", func(t *testing.T) {
		chartYAML := `apiVersion: v2
name: privatebin
version: 0.1.0
annotations:
  artifacthub.io/images: |
    - name: privatebin
      image: privatebin/nginx-fpm-alpine:2.1.1
    - name: helper
      image: ghcr.io/example/helper:v2
`

		images, err := AnnotationImagesFromYAML([]byte(chartYAML))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(images) != 2 {
			t.Fatalf("expected 2 images, got %d: %+v", len(images), images)
		}
		if images[0].Image != "privatebin/nginx-fpm-alpine:2.1.1" {
			t.Errorf("unexpected first image: %+v", images[0])
		}
		if len(images[0].Sources) != 1 ||
			images[0].Sources[0].Annotation != ImagesAnnotation ||
			images[0].Sources[0].EntryName != "privatebin" {
			t.Errorf("unexpected first source: %+v", images[0].Sources)
		}
		if images[1].Image != "ghcr.io/example/helper:v2" {
			t.Errorf("unexpected second image: %+v", images[1])
		}
	})

	t.Run("plain image strings", func(t *testing.T) {
		chartYAML := `apiVersion: v2
name: mychart
version: 0.1.0
annotations:
  artifacthub.io/images: |
    - busybox:1.36
`

		images, err := AnnotationImagesFromYAML([]byte(chartYAML))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(images) != 1 || images[0].Image != "busybox:1.36" {
			t.Errorf("unexpected images: %+v", images)
		}
		if images[0].Sources[0].EntryName != "" {
			t.Errorf("expected empty entry name: %+v", images[0].Sources[0])
		}
	})

	t.Run("no annotation", func(t *testing.T) {
		images, err := AnnotationImagesFromYAML(
			[]byte("apiVersion: v2\nname: mychart\nversion: 0.1.0\n"),
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(images) != 0 {
			t.Errorf("expected no images, got %+v", images)
		}
	})

	t.Run("different format", func(t *testing.T) {
		chartYAML := `apiVersion: v2
name: mychart
version: 0.1.0
annotations:
  artifacthub.io/images: not-a-list
`
		_, err := AnnotationImagesFromYAML([]byte(chartYAML))
		if err == nil || !strings.Contains(err.Error(), "expected a YAML list") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("mapping instead of list", func(t *testing.T) {
		chartYAML := `apiVersion: v2
name: mychart
version: 0.1.0
annotations:
  artifacthub.io/images: |
    name: privatebin
    image: privatebin/nginx-fpm-alpine:2.1.1
`
		_, err := AnnotationImagesFromYAML([]byte(chartYAML))
		if err == nil || !strings.Contains(err.Error(), "expected a YAML list") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("malformed annotation YAML", func(t *testing.T) {
		chartYAML := `apiVersion: v2
name: mychart
version: 0.1.0
annotations:
  artifacthub.io/images: |
    - name: privatebin
      image: [unterminated
`
		_, err := AnnotationImagesFromYAML([]byte(chartYAML))
		if err == nil || !strings.Contains(err.Error(), "failed to parse Chart.yaml annotation") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("non-string annotation value", func(t *testing.T) {
		chartYAML := `apiVersion: v2
name: mychart
version: 0.1.0
annotations:
  artifacthub.io/images:
    - name: privatebin
      image: privatebin/nginx-fpm-alpine:2.1.1
`
		_, err := AnnotationImagesFromYAML([]byte(chartYAML))
		if err == nil || !strings.Contains(err.Error(), "failed to parse Chart.yaml") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestMetadataFromYAML(t *testing.T) {
	metadata, err := MetadataFromYAML([]byte(`apiVersion: v2
name: privatebin
version: 0.23.8
appVersion: 2.1.1
annotations:
  artifacthub.io/images: |
    - image: privatebin/nginx-fpm-alpine:2.1.1
`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if metadata.Name != "privatebin" || metadata.Version != "0.23.8" {
		t.Errorf("unexpected metadata: %+v", metadata)
	}
}

func TestImagesFromManifests(t *testing.T) {
	rendered := `---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: privatebin
  namespace: privatebin-prod
spec:
  template:
    spec:
      initContainers:
        - name: init
          image: busybox:1.36
      containers:
        - name: web
          image: privatebin/nginx-fpm-alpine:2.1.1
          imagePullPolicy: IfNotPresent
---
apiVersion: v1
kind: List
items:
  - apiVersion: v1
    kind: Pod
    metadata:
      name: listed
    spec:
      containers:
        - image: nginx:1.27
`

	images, err := ImagesFromManifests([]byte(rendered))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(images) != 3 {
		t.Fatalf("expected 3 images, got %d: %+v", len(images), images)
	}

	assertManifestImage(t, images[0], "busybox:1.36", ImageSource{
		Type:          SourceTypeManifest,
		Document:      1,
		APIVersion:    "apps/v1",
		Kind:          "Deployment",
		Namespace:     optionalString("privatebin-prod"),
		Name:          "privatebin",
		FieldPath:     "spec.template.spec.initContainers[0].image",
		ContainerType: "initContainers",
		ContainerName: "init",
	})
	assertManifestImage(t, images[1], "privatebin/nginx-fpm-alpine:2.1.1", ImageSource{
		Type:          SourceTypeManifest,
		Document:      1,
		APIVersion:    "apps/v1",
		Kind:          "Deployment",
		Namespace:     optionalString("privatebin-prod"),
		Name:          "privatebin",
		FieldPath:     "spec.template.spec.containers[0].image",
		ContainerType: "containers",
		ContainerName: "web",
	})
	assertManifestImage(t, images[2], "nginx:1.27", ImageSource{
		Type:          SourceTypeManifest,
		Document:      2,
		APIVersion:    "v1",
		Kind:          "Pod",
		Name:          "listed",
		FieldPath:     "spec.containers[0].image",
		ContainerType: "containers",
	})
}

func assertManifestImage(t *testing.T, image Image, wantImage string, wantSource ImageSource) {
	t.Helper()
	if image.Image != wantImage {
		t.Fatalf("image = %q, want %q", image.Image, wantImage)
	}
	if len(image.Sources) != 1 {
		t.Fatalf("expected 1 source for %s, got %+v", wantImage, image.Sources)
	}
	if !sameSource(image.Sources[0], wantSource) {
		t.Errorf("source for %s = %+v, want %+v", wantImage, image.Sources[0], wantSource)
	}
}

func TestMergeImages(t *testing.T) {
	chartSource := ImageSource{
		Type:       SourceTypeChartYAML,
		Annotation: ImagesAnnotation,
		EntryName:  "privatebin",
	}
	manifestSource := ImageSource{
		Type:      SourceTypeManifest,
		Document:  6,
		Kind:      "Deployment",
		Name:      "privatebin-prod",
		FieldPath: "spec.template.spec.containers[0].image",
	}

	images := MergeImages(
		[]Image{{Image: "privatebin/nginx-fpm-alpine:2.1.1", Sources: []ImageSource{chartSource}}},
		[]Image{
			{
				Image:   "privatebin/nginx-fpm-alpine:2.1.1",
				Sources: []ImageSource{manifestSource, manifestSource},
			},
			{Image: "busybox:1.36", Sources: []ImageSource{manifestSource}},
		},
	)

	if len(images) != 2 {
		t.Fatalf("expected 2 images, got %+v", images)
	}
	if len(images[0].Sources) != 2 {
		t.Errorf("expected grouped sources, got %+v", images[0].Sources)
	}
	if images[1].Image != "busybox:1.36" {
		t.Errorf("unexpected second image: %+v", images[1])
	}
}

func TestImageSourceJSON(t *testing.T) {
	manifest := ImageSource{
		Type:          SourceTypeManifest,
		Document:      6,
		APIVersion:    "apps/v1",
		Kind:          "Deployment",
		Name:          "privatebin-prod",
		FieldPath:     "spec.template.spec.containers[0].image",
		ContainerType: "containers",
		ContainerName: "privatebin",
	}

	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{
		`"type":"manifest"`,
		`"namespace":null`,
		`"fieldPath":"spec.template.spec.containers[0].image"`,
		`"containerType":"containers"`,
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("JSON missing %q: %s", want, data)
		}
	}
}

func TestImagesFromManifestsEmpty(t *testing.T) {
	for _, input := range []string{"", "---\n---\n", "# comments only\n"} {
		images, err := ImagesFromManifests([]byte(input))
		if err != nil {
			t.Fatalf("unexpected error for %q: %v", input, err)
		}
		if len(images) != 0 {
			t.Errorf("expected no images for %q, got %+v", input, images)
		}
	}
}

func TestImagesFromManifestsInvalidYAML(t *testing.T) {
	_, err := ImagesFromManifests([]byte("image: [unterminated\n"))
	if err == nil || !strings.Contains(err.Error(), "failed to parse rendered YAML") {
		t.Fatalf("unexpected error: %v", err)
	}
}

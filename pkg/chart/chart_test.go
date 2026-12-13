package chart

import (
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
		if images[0].Image != "privatebin/nginx-fpm-alpine:2.1.1" ||
			!strings.Contains(images[0].Source, "privatebin") {
			t.Errorf("unexpected first image: %+v", images[0])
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

	t.Run("invalid annotation", func(t *testing.T) {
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
}

func TestImagesFromManifests(t *testing.T) {
	rendered := `---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: privatebin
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

	want := []ImageUse{
		{
			Image:  "busybox:1.36",
			Source: "rendered manifest #1 (Deployment/privatebin)",
		},
		{
			Image:  "privatebin/nginx-fpm-alpine:2.1.1",
			Source: "rendered manifest #1 (Deployment/privatebin)",
		},
		{
			Image:  "nginx:1.27",
			Source: "rendered manifest #2 (Pod/listed)",
		},
	}
	if len(images) != len(want) {
		t.Fatalf("expected %d images, got %d: %+v", len(want), len(images), images)
	}
	for i := range want {
		if images[i] != want[i] {
			t.Errorf("image %d: got %+v, want %+v", i, images[i], want[i])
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

package diff

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/pkg/helmdiff/manifest"
)

var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;]*m")

func renderCompact(t *testing.T, oldManifest, newManifest string, level int) string {
	t.Helper()
	var out bytes.Buffer
	diffOption := &Options{OutputContext: -1, Compact: level}
	Manifests(
		manifest.Parse([]byte(oldManifest), "default", true),
		manifest.Parse([]byte(newManifest), "default", true),
		diffOption,
		&out,
	)
	return ansiEscape.ReplaceAllString(out.String(), "")
}

func countPathHeaders(output string) int {
	return strings.Count(output, "\n@@ ")
}

const compactDeploymentBase = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: default
  labels:
    app: old
    tier: frontend
spec:
  replicas: 2
  template:
    spec:
      containers:
      - name: web
        image: img:v1
`

func TestCompactMetadataOnlyChange(t *testing.T) {
	newManifest := strings.Replace(compactDeploymentBase, "app: old", "app: new", 1)

	compact := renderCompact(t, compactDeploymentBase, newManifest, 1)
	if !strings.Contains(compact, "@@ metadata.labels.app @@") {
		t.Errorf("expected metadata path header, got:\n%s", compact)
	}
	if !strings.Contains(compact, "-     app: old") ||
		!strings.Contains(compact, "+     app: new") {
		t.Errorf("expected the label change, got:\n%s", compact)
	}
	if strings.Contains(compact, "replicas") || strings.Contains(compact, "img:v1") {
		t.Errorf("compact output should not include unrelated spec content, got:\n%s", compact)
	}

	extraCompact := renderCompact(t, compactDeploymentBase, newManifest, 2)
	if strings.Contains(extraCompact, "\n@@ ") {
		t.Errorf("extra compact output should not include path context, got:\n%s", extraCompact)
	}
	if strings.Contains(extraCompact, "  metadata:") {
		t.Errorf("extra compact output should not include context lines, got:\n%s", extraCompact)
	}
	if !strings.Contains(extraCompact, "-     app: old") ||
		!strings.Contains(extraCompact, "+     app: new") {
		t.Errorf("extra compact output should keep the changed lines, got:\n%s", extraCompact)
	}
}

const compactService = `apiVersion: v1
kind: Service
metadata:
  name: svc
  namespace: default
spec:
  ports:
  - port: 80
`

func TestCompactWholeObjectsAddedAndRemoved(t *testing.T) {
	t.Run("addition keeps the full object", func(t *testing.T) {
		for _, level := range []int{1, 2} {
			out := renderCompact(t, "", compactService, level)
			if !strings.Contains(out, "+ apiVersion: v1") ||
				!strings.Contains(out, "+   ports:") ||
				!strings.Contains(out, "+   - port: 80") {
				t.Errorf("level %d should include the full added object, got:\n%s", level, out)
			}
		}
	})

	t.Run("compact removal keeps the full object", func(t *testing.T) {
		out := renderCompact(t, compactService, "", 1)
		if !strings.Contains(out, "- spec:") || !strings.Contains(out, "-   - port: 80") {
			t.Errorf("compact removal should include the deleted body, got:\n%s", out)
		}
	})

	t.Run("extra compact removal keeps only identity metadata", func(t *testing.T) {
		out := renderCompact(t, compactService, "", 2)
		for _, want := range []string{
			"- apiVersion: v1",
			"- kind: Service",
			"- metadata:",
			"-   name: svc",
			"-   namespace: default",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("extra compact removal missing %q, got:\n%s", want, out)
			}
		}
		if strings.Contains(out, "spec:") || strings.Contains(out, "port: 80") {
			t.Errorf("extra compact removal should omit the object body, got:\n%s", out)
		}
	})
}

const compactConfigMap = `apiVersion: v1
kind: ConfigMap
metadata:
  name: cm
  namespace: default
data:
  a: "1"
  b: "2"
  c: "3"
  d: "4"
  e: "5"
  f: "6"
  g: "7"
  h: "8"
  i: "9"
`

func TestCompactMultipleChangesWithinContext(t *testing.T) {
	newManifest := strings.Replace(compactConfigMap, `a: "1"`, "a: 1x", 1)
	newManifest = strings.Replace(newManifest, `b: "2"`, "b: 2x", 1)

	out := renderCompact(t, compactConfigMap, newManifest, 1)
	if countPathHeaders(out) != 1 {
		t.Errorf("expected one merged hunk, got:\n%s", out)
	}
	if strings.Contains(out, "\n...\n") {
		t.Errorf("changes within context should not be split by an omission marker, got:\n%s", out)
	}
	for _, want := range []string{"-   a: \"1\"", "+   a: 1x", "-   b: \"2\"", "+   b: 2x"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in output, got:\n%s", want, out)
		}
	}
}

func TestCompactMultipleChangesOutsideContext(t *testing.T) {
	newManifest := strings.Replace(compactConfigMap, `a: "1"`, "a: 1x", 1)
	newManifest = strings.Replace(newManifest, `i: "9"`, "i: 9x", 1)

	out := renderCompact(t, compactConfigMap, newManifest, 1)
	if countPathHeaders(out) != 2 {
		t.Errorf("expected two separate hunks, got:\n%s", out)
	}
	if !strings.Contains(out, "\n...\n") {
		t.Errorf("changes outside context should be separated by an omission marker, got:\n%s", out)
	}
	if !strings.Contains(out, "@@ data.a @@") || !strings.Contains(out, "@@ data.i @@") {
		t.Errorf("expected a path header for each hunk, got:\n%s", out)
	}
}

func TestCompactContextOverlappingMetadata(t *testing.T) {
	oldManifest := `apiVersion: v1
kind: ConfigMap
metadata:
  name: cm
`
	newManifest := `apiVersion: v1
kind: ConfigMap
metadata:
  annotations:
    foo: bar
  name: cm
`

	out := renderCompact(t, oldManifest, newManifest, 1)
	for _, key := range []string{"apiVersion:", "kind:", "metadata:"} {
		if count := strings.Count(out, key); count != 1 {
			t.Errorf(
				"expected %q once when context overlaps metadata, got %d:\n%s",
				key,
				count,
				out,
			)
		}
	}
	if !strings.Contains(out, "+   annotations:") || !strings.Contains(out, "+     foo: bar") {
		t.Errorf("expected the metadata annotations change, got:\n%s", out)
	}
}

func TestCompactNestedHierarchyPath(t *testing.T) {
	oldManifest := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: default
spec:
  template:
    spec:
      containers:
      - name: web
        image: img:v1
        env:
        - name: A
          value: "1"
        - name: B
          value: "2"
`
	newManifest := strings.Replace(oldManifest, `value: "1"`, "value: 1x", 1)

	out := renderCompact(t, oldManifest, newManifest, 1)
	wantPath := "@@ spec.template.spec.containers[0].env[0].value @@"
	if !strings.Contains(out, wantPath) {
		t.Errorf("expected nested path %q, got:\n%s", wantPath, out)
	}
}

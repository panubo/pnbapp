package filter

import (
	"errors"
	"strings"
	"testing"
)

func TestParseConstraint_Kind(t *testing.T) {
	c, err := ParseConstraint("kind=Deployment")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.Kind != "Deployment" || c.Name != "" || c.LabelKey != "" || c.AnnotationKey != "" {
		t.Errorf("unexpected constraint: %+v", c)
	}
}

func TestParseConstraint_Name(t *testing.T) {
	c, err := ParseConstraint("name=httpbin")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.Name != "httpbin" || c.Kind != "" {
		t.Errorf("unexpected constraint: %+v", c)
	}
}

func TestParseConstraint_LabelKeyValue(t *testing.T) {
	c, err := ParseConstraint("label:tier=backend")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.LabelKey != "tier" || c.LabelValue != "backend" || c.LabelKeyOnly {
		t.Errorf("unexpected constraint: %+v", c)
	}
}

func TestParseConstraint_LabelKeyOnly(t *testing.T) {
	c, err := ParseConstraint("label:monitoring.coreos.com/scrape")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.LabelKey != "monitoring.coreos.com/scrape" || !c.LabelKeyOnly || c.LabelValue != "" {
		t.Errorf("unexpected constraint: %+v", c)
	}
}

func TestParseConstraint_AnnotationKeyValue(t *testing.T) {
	c, err := ParseConstraint("annotation:env=prod")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.AnnotationKey != "env" || c.AnnotationValue != "prod" || c.AnnotationKeyOnly {
		t.Errorf("unexpected constraint: %+v", c)
	}
}

func TestParseConstraint_AnnotationKeyOnly(t *testing.T) {
	c, err := ParseConstraint("annotation:vault.hashicorp.com/agent-inject")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.AnnotationKey != "vault.hashicorp.com/agent-inject" || !c.AnnotationKeyOnly {
		t.Errorf("unexpected constraint: %+v", c)
	}
}

func TestParseConstraint_ValueContainingEquals(t *testing.T) {
	c, err := ParseConstraint("label:token=abc=def")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.LabelKey != "token" || c.LabelValue != "abc=def" {
		t.Errorf("unexpected constraint: %+v", c)
	}
}

func TestParseConstraint_EmptyValueAllowed(t *testing.T) {
	c, err := ParseConstraint("label:tier=")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.LabelKey != "tier" || c.LabelValue != "" || c.LabelKeyOnly {
		t.Errorf("unexpected constraint: %+v", c)
	}
}

func TestParseConstraint_Invalid(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"kind",
		"kind=",
		"name",
		"name=",
		"label:",
		"label:=v",
		"annotation:",
		"annotation:=v",
		"foo=bar",
		"kind:Deployment",
	}
	for _, tc := range cases {
		_, err := ParseConstraint(tc)
		if err == nil {
			t.Errorf("ParseConstraint(%q): expected error, got nil", tc)
		} else if !errors.Is(err, ErrBadConstraint) && !errors.Is(err, ErrEmptyConstraint) {
			t.Errorf("ParseConstraint(%q): unexpected error type: %v", tc, err)
		}
	}
}

func TestParseFilters_ANDGroups(t *testing.T) {
	groups, err := ParseFilters([]string{"kind=Deployment,label:tier=backend"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(groups) != 1 {
		t.Fatalf("expected 1 group, got %d", len(groups))
	}
	if len(groups[0]) != 2 {
		t.Fatalf("expected 2 constraints in group, got %d", len(groups[0]))
	}
	if groups[0][0].Kind != "Deployment" {
		t.Errorf("unexpected constraint: %+v", groups[0][0])
	}
	if groups[0][1].LabelKey != "tier" || groups[0][1].LabelValue != "backend" {
		t.Errorf("unexpected constraint: %+v", groups[0][1])
	}
}

func TestParseFilters_ORGroups(t *testing.T) {
	groups, err := ParseFilters([]string{"kind=Deployment,label:tier=backend", "kind=Service"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("expected 2 groups, got %d", len(groups))
	}
	if len(groups[0]) != 2 || len(groups[1]) != 1 {
		t.Errorf("unexpected group sizes: %d, %d", len(groups[0]), len(groups[1]))
	}
	if groups[1][0].Kind != "Service" {
		t.Errorf("unexpected constraint: %+v", groups[1][0])
	}
}

func TestParseFilters_ErrorIncludesFlagIndex(t *testing.T) {
	_, err := ParseFilters([]string{"kind=Deployment", "bogus"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "--filter 2") {
		t.Errorf("expected error to reference the second flag, got: %v", err)
	}
}

const sampleStream = `---
# Source: mychart/templates/service.yaml
apiVersion: v1
kind: Service
metadata:
  name: httpbin
  labels:
    app: httpbin
    tier: backend
spec:
  ports:
    - port: 80
---
# Source: mychart/templates/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: httpbin
  labels:
    app: httpbin
    tier: backend
  annotations:
    prometheus.io/scrape: "true"
    env: prod
spec:
  replicas: 1
---
# Source: mychart/templates/ingress.yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: other
  annotations:
    vault.hashicorp.com/agent-inject: "true"
spec: {}
`

func TestFilterYAML_NoFilters(t *testing.T) {
	out, err := FilterYAML([]byte(sampleStream), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{"kind: Service", "kind: Deployment", "kind: Ingress"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("expected output to contain %q, got:\n%s", want, out)
		}
	}
}

func TestFilterYAML_KindCaseInsensitive(t *testing.T) {
	groups, err := ParseFilters([]string{"kind=deployment"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(sampleStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "kind: Deployment") {
		t.Errorf("expected Deployment in output, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Service") || strings.Contains(s, "kind: Ingress") {
		t.Errorf("expected only Deployment in output, got:\n%s", s)
	}
}

func TestFilterYAML_NameCaseInsensitive(t *testing.T) {
	groups, err := ParseFilters([]string{"name=HTTPBIN"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(sampleStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "kind: Service") || !strings.Contains(s, "kind: Deployment") {
		t.Errorf("expected Service and Deployment, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Ingress") {
		t.Errorf("expected no Ingress in output, got:\n%s", s)
	}
}

func TestFilterYAML_LabelKeyValue(t *testing.T) {
	groups, err := ParseFilters([]string{"label:tier=backend"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(sampleStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "kind: Service") || !strings.Contains(s, "kind: Deployment") {
		t.Errorf("expected Service and Deployment, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Ingress") {
		t.Errorf("expected no Ingress in output, got:\n%s", s)
	}
}

func TestFilterYAML_LabelKeyExistence(t *testing.T) {
	groups, err := ParseFilters([]string{"label:tier"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(sampleStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "kind: Service") || !strings.Contains(s, "kind: Deployment") {
		t.Errorf("expected Service and Deployment, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Ingress") {
		t.Errorf("expected no Ingress in output, got:\n%s", s)
	}
}

func TestFilterYAML_AnnotationKeyValue(t *testing.T) {
	groups, err := ParseFilters([]string{"annotation:env=prod"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(sampleStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "kind: Deployment") {
		t.Errorf("expected Deployment, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Service") || strings.Contains(s, "kind: Ingress") {
		t.Errorf("expected only Deployment in output, got:\n%s", s)
	}
}

func TestFilterYAML_AnnotationKeyExistence(t *testing.T) {
	groups, err := ParseFilters([]string{"annotation:vault.hashicorp.com/agent-inject"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(sampleStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "kind: Ingress") {
		t.Errorf("expected Ingress, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Service") || strings.Contains(s, "kind: Deployment") {
		t.Errorf("expected only Ingress in output, got:\n%s", s)
	}
}

func TestFilterYAML_ANDWithinGroup(t *testing.T) {
	groups, err := ParseFilters([]string{"kind=deployment,label:tier=backend"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(sampleStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "kind: Deployment") {
		t.Errorf("expected Deployment, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Service") {
		t.Errorf("Service should be excluded (AND requires kind=Deployment), got:\n%s", s)
	}
}

func TestFilterYAML_ANDGroupNoMatch(t *testing.T) {
	groups, err := ParseFilters([]string{"kind=deployment,label:tier=frontend"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(sampleStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("expected empty output, got:\n%s", out)
	}
}

func TestFilterYAML_ORAcrossGroups(t *testing.T) {
	groups, err := ParseFilters([]string{"kind=deployment,label:tier=backend", "kind=service"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(sampleStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "kind: Deployment") || !strings.Contains(s, "kind: Service") {
		t.Errorf("expected Deployment and Service, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Ingress") {
		t.Errorf("expected no Ingress in output, got:\n%s", s)
	}
}

func TestFilterYAML_ORGroupFallback(t *testing.T) {
	// First group matches nothing; second group matches an Ingress.
	groups, err := ParseFilters([]string{"kind=DaemonSet", "annotation:env=prod"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(sampleStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "kind: Deployment") {
		t.Errorf("expected Deployment via second OR group, got:\n%s", s)
	}
	if strings.Contains(s, "kind: Service") || strings.Contains(s, "kind: Ingress") {
		t.Errorf("unexpected extra manifests in output, got:\n%s", s)
	}
}

func TestFilterYAML_NoMatches(t *testing.T) {
	groups, err := ParseFilters([]string{"kind=DaemonSet"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(sampleStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("expected empty output, got:\n%s", out)
	}
}

func TestFilterYAML_EmptyInput(t *testing.T) {
	groups, err := ParseFilters([]string{"kind=Pod"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte("   \n"), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("expected empty output, got:\n%s", out)
	}
}

func TestFilterYAML_CommentsOnly(t *testing.T) {
	groups, err := ParseFilters([]string{"kind=Pod"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte("---\n# just a comment\n---\n"), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("expected empty output, got:\n%s", out)
	}
}

func TestFilterYAML_MalformedYAML(t *testing.T) {
	groups, err := ParseFilters([]string{"kind=Pod"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err = FilterYAML([]byte("kind: [unclosed"), groups)
	if err == nil {
		t.Fatal("expected error for malformed YAML, got nil")
	}
}

func TestFilterYAML_NonMatchingDocDropped(t *testing.T) {
	// A list document is not a Kubernetes mapping and cannot match.
	stream := "---\nkind: Pod\nmetadata:\n  name: p\n---\n- not\n- a\n- mapping\n"
	groups, err := ParseFilters([]string{"kind=pod"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(stream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "kind: Pod") {
		t.Errorf("expected Pod in output, got:\n%s", s)
	}
	if strings.Contains(s, "not") || strings.Contains(s, "mapping") {
		t.Errorf("expected non-mapping document dropped, got:\n%s", s)
	}
}

func TestFilterYAML_EmptyKindMatchesNothing(t *testing.T) {
	// A document without a kind can never match a kind constraint.
	stream := "---\nmetadata:\n  name: x\n"
	groups, err := ParseFilters([]string{"kind=pod"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(stream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("expected empty output, got:\n%s", out)
	}
}

// preservedStream uses non-default formatting (quoted booleans, 4-space
// indent, flow-style list, internal blank line) that re-marshalling would
// normalise. Filtered output must be byte-identical to the input document.
const preservedStream = `---
# Source: chart/templates/svc.yaml
apiVersion: v1
kind: Service
metadata:
    name: httpbin
    labels:
        tier: backend
spec:
    ports:
        - port: 80
          protocol: "TCP"

---
apiVersion: v1
kind: ConfigMap
metadata:
    name: other
data:
    foo: "bar"
`

func TestFilterYAML_PreservesOriginalFormatting(t *testing.T) {
	groups, err := ParseFilters([]string{"kind=service"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(preservedStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := `---
# Source: chart/templates/svc.yaml
apiVersion: v1
kind: Service
metadata:
    name: httpbin
    labels:
        tier: backend
spec:
    ports:
        - port: 80
          protocol: "TCP"
`
	if string(out) != want {
		t.Errorf(
			"filtered output is not byte-identical to the original document.\n--- got ---\n%s\n--- want ---\n%s",
			out,
			want,
		)
	}
}

func TestFilterYAML_PreservesMultipleDocuments(t *testing.T) {
	groups, err := ParseFilters([]string{"kind=service", "kind=configmap"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(preservedStream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, `protocol: "TCP"`) || !strings.Contains(s, `foo: "bar"`) {
		t.Errorf("expected both documents preserved verbatim, got:\n%s", s)
	}
	// Documents must remain separated.
	if strings.Count(s, "---") < 2 {
		t.Errorf("expected both document separators preserved, got:\n%s", s)
	}
}

func TestFilterYAML_SingleDocNoSeparator_Match(t *testing.T) {
	// A single document with no leading "---" must be emitted as-is,
	// without injecting a separator.
	stream := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\n"
	groups, err := ParseFilters([]string{"kind=pod"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(stream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\n"
	if string(out) != want {
		t.Errorf("expected verbatim single document without '---', got:\n%q", out)
	}
}

func TestFilterYAML_SingleDocNoSeparator_NoMatch(t *testing.T) {
	stream := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\n"
	groups, err := ParseFilters([]string{"kind=service"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(stream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("expected empty output, got:\n%s", out)
	}
}

func TestFilterYAML_FirstDocNoSeparator_BothMatch(t *testing.T) {
	// First document lacks a leading "---"; the separator between the two
	// documents must survive, and no leading "---" may be invented.
	stream := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\n---\napiVersion: v1\nkind: Service\nmetadata:\n  name: s\n"
	groups, err := ParseFilters([]string{"kind=pod", "kind=service"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := FilterYAML([]byte(stream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\n---\napiVersion: v1\nkind: Service\nmetadata:\n  name: s\n"
	if string(out) != want {
		t.Errorf("unexpected output:\n%q\nwant:\n%q", out, want)
	}
}

func TestParseFilters_DuplicateKindLastWins(t *testing.T) {
	// Repeated kind= within one AND group must not AND both together
	// (which can never match); the last occurrence wins.
	groups, err := ParseFilters([]string{"kind=pod,kind=service"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(groups) != 1 || len(groups[0]) != 1 {
		t.Fatalf("expected 1 group with 1 constraint, got %#v", groups)
	}
	if groups[0][0].Kind != "service" {
		t.Errorf("expected last kind to win, got %+v", groups[0][0])
	}

	// And it must behave like a plain "kind=service" filter.
	stream := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\n---\napiVersion: v1\nkind: Service\nmetadata:\n  name: s\n"
	out, err := FilterYAML([]byte(stream), groups)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(string(out), "kind: Service") ||
		strings.Contains(string(out), "kind: Pod") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestParseFilters_DuplicateNameLastWins(t *testing.T) {
	groups, err := ParseFilters([]string{"name=pod-a,name=pod-b"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(groups) != 1 || len(groups[0]) != 1 {
		t.Fatalf("expected 1 group with 1 constraint, got %#v", groups)
	}
	if groups[0][0].Name != "pod-b" {
		t.Errorf("expected last name to win, got %+v", groups[0][0])
	}
}

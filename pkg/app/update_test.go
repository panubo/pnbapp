package app

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestPnbRef(t *testing.T) {
	tests := []struct {
		name   string
		cfg    *Config
		want   string
		wantOK bool
	}{
		{
			name:   "nil config",
			cfg:    nil,
			wantOK: false,
		},
		{
			name:   "no extensions",
			cfg:    &Config{Chart: "chart"},
			wantOK: false,
		},
		{
			name:   "missing x-pnb-ref",
			cfg:    &Config{Chart: "chart", Extensions: map[string]interface{}{"x-other": "v"}},
			wantOK: false,
		},
		{
			name:   "empty string value",
			cfg:    &Config{Chart: "chart", Extensions: map[string]interface{}{"x-pnb-ref": ""}},
			wantOK: false,
		},
		{
			name:   "non-string value",
			cfg:    &Config{Chart: "chart", Extensions: map[string]interface{}{"x-pnb-ref": 42}},
			wantOK: false,
		},
		{
			name: "valid value",
			cfg: &Config{
				Chart:      "chart",
				Extensions: map[string]interface{}{"x-pnb-ref": "apps/argocd"},
			},
			want:   "apps/argocd",
			wantOK: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := PnbRef(tt.cfg)
			if ok != tt.wantOK || got != tt.want {
				t.Errorf("PnbRef() = (%q, %v), want (%q, %v)", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// mergeToMap merges the two documents and decodes the result into a
// map[string]interface{} for easier assertions.
func mergeToMap(t *testing.T, local, ref string) map[string]interface{} {
	t.Helper()
	merged, err := Merge([]byte(local), []byte(ref))
	if err != nil {
		t.Fatalf("Merge() failed: %v", err)
	}
	var m map[string]interface{}
	if err := yaml.Unmarshal(merged, &m); err != nil {
		t.Fatalf("merged output failed to decode: %v\n%s", err, merged)
	}
	return m
}

func TestMerge_ReferenceWinsOnConflict(t *testing.T) {
	local := "chart: localchart\nrepoURL: https://local.example\nx-pnb-ref: apps/test\n"
	ref := "chart: refchart\nrepoURL: https://local.example\n"

	m := mergeToMap(t, local, ref)
	if m["chart"] != "refchart" {
		t.Errorf("chart = %v, want refchart (reference wins)", m["chart"])
	}
	if m["repoURL"] != "https://local.example" {
		t.Errorf("repoURL = %v, want unchanged value", m["repoURL"])
	}
}

func TestMerge_LocalOnlyKeysPreserved(t *testing.T) {
	local := "chart: mychart\ndestNamespace: localns\n"
	ref := "chart: mychart\n"

	m := mergeToMap(t, local, ref)
	if m["destNamespace"] != "localns" {
		t.Errorf(
			"destNamespace = %v, want localns (local-only keys are preserved)",
			m["destNamespace"],
		)
	}
	if m["chart"] != "mychart" {
		t.Errorf("chart = %v, want mychart", m["chart"])
	}
}

func TestMerge_ReferenceOnlyKeysAppended(t *testing.T) {
	local := "chart: mychart\n"
	ref := "chart: mychart\nreleaseName: newname\n"

	m := mergeToMap(t, local, ref)
	if m["releaseName"] != "newname" {
		t.Errorf("releaseName = %v, want newname (reference-only keys are added)", m["releaseName"])
	}
}

func TestMerge_NestedMapsMergedRecursively(t *testing.T) {
	local := "managedNamespaceMetadata:\n  labels:\n    keep: yes\n    overridden: old\n"
	ref := "managedNamespaceMetadata:\n  labels:\n    overridden: new\n    added: by-ref\n"

	m := mergeToMap(t, local, ref)
	meta, ok := m["managedNamespaceMetadata"].(map[string]interface{})
	if !ok {
		t.Fatalf("managedNamespaceMetadata is not a map: %v", m["managedNamespaceMetadata"])
	}
	labels, ok := meta["labels"].(map[string]interface{})
	if !ok {
		t.Fatalf("labels is not a map: %v", meta["labels"])
	}
	if labels["keep"] != "yes" {
		t.Errorf("labels.keep = %v, want yes (local-only key preserved)", labels["keep"])
	}
	if labels["overridden"] != "new" {
		t.Errorf("labels.overridden = %v, want new (reference wins)", labels["overridden"])
	}
	if labels["added"] != "by-ref" {
		t.Errorf("labels.added = %v, want by-ref (reference-only key added)", labels["added"])
	}
}

func TestMerge_SequenceReplacedByReference(t *testing.T) {
	local := "extraValues:\n  - old.yaml\n"
	ref := "extraValues:\n  - new.yaml\n"

	m := mergeToMap(t, local, ref)
	ev, ok := m["extraValues"].([]interface{})
	if !ok {
		t.Fatalf("extraValues is not a sequence: %v", m["extraValues"])
	}
	if len(ev) != 1 || ev[0] != "new.yaml" {
		t.Errorf("extraValues = %v, want [new.yaml] (reference replaces sequences wholesale)", ev)
	}
}

func TestMerge_EmptyLocal(t *testing.T) {
	ref := "chart: mychart\n"

	m := mergeToMap(t, "", ref)
	if m["chart"] != "mychart" {
		t.Errorf("chart = %v, want mychart", m["chart"])
	}
}

func TestMerge_EmptyReference(t *testing.T) {
	local := "chart: mychart\n"

	m := mergeToMap(t, local, "")
	if m["chart"] != "mychart" {
		t.Errorf("chart = %v, want mychart (local preserved)", m["chart"])
	}
}

func TestMerge_BothEmpty(t *testing.T) {
	merged, err := Merge(nil, nil)
	if err != nil {
		t.Fatalf("Merge() failed: %v", err)
	}
	var m map[string]interface{}
	if err := yaml.Unmarshal(merged, &m); err != nil {
		t.Fatalf("merged output failed to decode: %v\n%s", err, merged)
	}
}

func TestYAMLEqual(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want bool
	}{
		{
			name: "identical", a: "chart: x\n", b: "chart: x\n", want: true,
		},
		{
			name: "formatting differences only",
			a:    "chart: x\nlabels:\n  a: b\n",
			b:    "chart: x\nlabels:\n  a: 'b'\n",
			want: true,
		},
		{
			name: "different values",
			a:    "chart: x\n", b: "chart: y\n", want: false,
		},
		{
			name: "missing key",
			a:    "chart: x\nrelease: r\n", b: "chart: x\n", want: false,
		},
		{
			name: "different nested value",
			a:    "labels:\n  a: b\n", b: "labels:\n  a: c\n", want: false,
		},
		{
			name: "identical bytes, even if invalid", a: "chart: [", b: "chart: [", want: true,
		},
		{
			name: "different invalid yaml", a: "chart: [", b: "chart: ]", want: false,
		},
		{
			name: "both empty", a: "", b: "", want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := YAMLEqual([]byte(tt.a), []byte(tt.b)); got != tt.want {
				t.Errorf("YAMLEqual() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMerge_InvalidYAML(t *testing.T) {
	if _, err := Merge([]byte("chart: [unclosed"), nil); err == nil {
		t.Error("Merge() with invalid local YAML: expected error")
	}
	if _, err := Merge(nil, []byte("chart: [unclosed")); err == nil {
		t.Error("Merge() with invalid reference YAML: expected error")
	}
}

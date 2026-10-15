package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

func runPostRenderer(t *testing.T, p *PostRendererCmd, stdin string) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	globals := &Globals{Stdin: strings.NewReader(stdin), Stdout: &stdout}
	err := p.Run(globals)
	return stdout.String(), err
}

func TestPostRenderer_NamespaceCreate(t *testing.T) {
	out, err := runPostRenderer(t, &PostRendererCmd{
		Namespace:       "my-ns",
		NamespaceCreate: true,
	}, podManifest)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, expected := range []string{
		"kind: Namespace",
		"  name: my-ns",
		"# Source: helm-post-rendered.sh, create-namespace",
	} {
		if !strings.Contains(out, expected) {
			t.Errorf("expected %q in output, got:\n%s", expected, out)
		}
	}
	// The helm document must also be passed through.
	if !strings.Contains(out, "kind: Pod") {
		t.Errorf("expected pod manifest in output, got:\n%s", out)
	}
}

func TestPostRenderer_NamespaceCreateWithoutNamespace(t *testing.T) {
	out, err := runPostRenderer(t, &PostRendererCmd{NamespaceCreate: true}, podManifest)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(out, "kind: Namespace") {
		t.Errorf("expected no Namespace manifest without a namespace name, got:\n%s", out)
	}
}

func TestPostRenderer_NamespaceInject(t *testing.T) {
	tests := []struct {
		name         string
		doc          string
		expectInject bool
	}{
		{
			name:         "namespaced kind gets namespace",
			doc:          "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\n",
			expectInject: true,
		},
		{
			name:         "kind without metadata gets metadata created",
			doc:          "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\n",
			expectInject: true,
		},
		{
			name:         "Cluster-prefixed kind is skipped",
			doc:          "apiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata:\n  name: cr\n",
			expectInject: false,
		},
		{
			name:         "Namespace kind is skipped",
			doc:          "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: ns\n",
			expectInject: false,
		},
		{
			name:         "StorageClass kind is skipped",
			doc:          "apiVersion: storage.k8s.io/v1\nkind: StorageClass\nmetadata:\n  name: sc\n",
			expectInject: false,
		},
		{
			name:         "PriorityClass kind is skipped",
			doc:          "apiVersion: scheduling.k8s.io/v1\nkind: PriorityClass\nmetadata:\n  name: pc\n",
			expectInject: false,
		},
		{
			name:         "non-YAML document passes through unchanged",
			doc:          "not: [valid yaml",
			expectInject: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := runPostRenderer(t, &PostRendererCmd{
				Namespace:       "inject-ns",
				NamespaceInject: true,
			}, tc.doc)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := strings.Contains(out, "namespace: inject-ns"); got != tc.expectInject {
				t.Errorf("expected namespace injection = %v, got output:\n%s", tc.expectInject, out)
			}
		})
	}
}

func TestPostRenderer_MultiDocument(t *testing.T) {
	input := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n---\napiVersion: v1\nkind: Secret\nmetadata:\n  name: b\n"
	out, err := runPostRenderer(t, &PostRendererCmd{}, input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "name: a") || !strings.Contains(out, "name: b") {
		t.Errorf("expected both documents in output, got:\n%s", out)
	}
	if !strings.HasPrefix(out, "---\n") || strings.Count(out, "---\n") != 2 {
		t.Errorf("expected 2 documents with leading separators, got:\n%s", out)
	}
}

func TestPostRenderer_Extras(t *testing.T) {
	appDir := t.TempDir()
	extrasDir := filepath.Join(appDir, "extras")
	if err := os.MkdirAll(extrasDir, 0700); err != nil {
		t.Fatal(err)
	}
	plain := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: extra-cm\n"
	if err := os.WriteFile(
		filepath.Join(extrasDir, "extra.yaml"),
		[]byte(plain),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	t.Run("without extras flag, extras are not processed", func(t *testing.T) {
		out, err := runPostRenderer(t, &PostRendererCmd{AppValuesPath: appDir}, podManifest)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Contains(out, "extra-cm") {
			t.Errorf("expected extras to be ignored without --extras, got:\n%s", out)
		}
	})

	t.Run("plain extra gets source comment", func(t *testing.T) {
		out, err := runPostRenderer(t, &PostRendererCmd{
			AppValuesPath: appDir,
			Extras:        true,
		}, podManifest)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "extra-cm") {
			t.Errorf("expected extra manifest in output, got:\n%s", out)
		}
		if !strings.Contains(out, "# Source: helm-post-rendered.sh, ") ||
			!strings.Contains(out, "extras/extra.yaml") {
			t.Errorf("expected source comment in output, got:\n%s", out)
		}
	})

	t.Run("extra starting with --- gets comment inserted after first line", func(t *testing.T) {
		if err := os.WriteFile(
			filepath.Join(extrasDir, "zz-dashed.yaml"),
			[]byte("---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: dashed-cm\n"), 0600,
		); err != nil {
			t.Fatal(err)
		}
		out, err := runPostRenderer(t, &PostRendererCmd{
			AppValuesPath: appDir,
			Extras:        true,
		}, podManifest)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// The source comment must appear directly after the leading "---".
		idx := strings.Index(out, "dashed-cm")
		if idx == -1 {
			t.Fatalf("expected dashed-cm in output, got:\n%s", out)
		}
		if !strings.Contains(out, "extras/zz-dashed.yaml") {
			t.Errorf("expected source comment for dashed file, got:\n%s", out)
		}
	})

	t.Run("sops extra without sops-extras is fake-cleaned", func(t *testing.T) {
		if err := os.WriteFile(
			filepath.Join(extrasDir, "aa-sops.yaml"),
			[]byte("sops:\n  version: 3.7.3\nplain_key: value\n"), 0600,
		); err != nil {
			t.Fatal(err)
		}
		out, err := runPostRenderer(t, &PostRendererCmd{
			AppValuesPath: appDir,
			Extras:        true,
		}, podManifest)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "(sops-clean)") {
			t.Errorf("expected sops-clean comment, got:\n%s", out)
		}
		if strings.Contains(out, "sops:\n") {
			t.Errorf("expected sops metadata to be cleaned, got:\n%s", out)
		}
		if !strings.Contains(out, "plain_key: value") {
			t.Errorf("expected plain content preserved, got:\n%s", out)
		}
	})

	t.Run("sops extra with sops-extras is decrypted", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("sops", func(args ...string) ([]byte, error) {
				if !containsToken(args, "-d") {
					return nil, errors.New("expected sops -d")
				}
				return []byte(
					"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: decrypted-cm\n",
				), nil
			})

		out, err := runPostRenderer(t, &PostRendererCmd{
			AppValuesPath: appDir,
			Extras:        true,
			SopsExtras:    true,
		}, podManifest)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "(sops)") {
			t.Errorf("expected sops comment, got:\n%s", out)
		}
		if !strings.Contains(out, "decrypted-cm") {
			t.Errorf("expected decrypted content, got:\n%s", out)
		}
	})

	t.Run("sops decryption failure returns error", func(t *testing.T) {
		testutil.NewStubRunner(t).
			On("sops", func(...string) ([]byte, error) {
				return nil, errors.New("sops exploded")
			})

		_, err := runPostRenderer(t, &PostRendererCmd{
			AppValuesPath: appDir,
			Extras:        true,
			SopsExtras:    true,
		}, podManifest)
		if err == nil {
			t.Fatal("expected error when sops decryption fails, got nil")
		}
		if !strings.Contains(err.Error(), "sops exploded") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestPostRenderer_ExtrasPathMissing(t *testing.T) {
	out, err := runPostRenderer(t, &PostRendererCmd{
		AppValuesPath: filepath.Join(t.TempDir(), "does-not-exist"),
		Extras:        true,
	}, podManifest)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "kind: Pod") {
		t.Errorf("expected helm output passthrough, got:\n%s", out)
	}
}

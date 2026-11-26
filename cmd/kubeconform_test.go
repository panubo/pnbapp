package cmd

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/panubo/pnbapp/internal/testutil"
)

func TestGlobalsKubeconformSchemaLocations(t *testing.T) {
	tests := []struct {
		name string
		g    Globals
		want []string
	}{
		{
			name: "defaults include bundled schemas and Datree catalog",
			g:    Globals{KubeconformCRDs: true},
			want: []string{
				bundledKubeconformSchemaLocation,
				datreeCRDCatalogSchemaLocation,
			},
		},
		{
			name: "CRDs disabled uses only bundled schemas",
			g:    Globals{KubeconformCRDs: false},
			want: []string{bundledKubeconformSchemaLocation},
		},
		{
			name: "explicit locations override defaults",
			g: Globals{
				KubeconformCRDs:            true,
				KubeconformSchemaLocations: []string{"https://example.com/a.json"},
			},
			want: []string{"https://example.com/a.json"},
		},
		{
			name: "explicit default is equivalent to disabling CRDs",
			g: Globals{
				KubeconformCRDs:            true,
				KubeconformSchemaLocations: []string{bundledKubeconformSchemaLocation},
			},
			want: []string{bundledKubeconformSchemaLocation},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.g.kubeconformSchemaLocations()
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("location %d: got %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// flagValues returns all values following flag in args.
func flagValues(args []string, flag string) []string {
	var values []string
	for i, arg := range args {
		if arg == flag && i+1 < len(args) {
			values = append(values, args[i+1])
		}
	}
	return values
}

func TestRunKubeconformArgs(t *testing.T) {
	const validJSON = `{"resources":[],"summary":{"valid":1,"invalid":0,"errors":0,"skipped":0}}`

	tests := []struct {
		name          string
		opts          KubeconformOptions
		wantLocations []string
		wantCache     bool
	}{
		{
			name: "defaults",
			opts: KubeconformOptions{
				KubeVersion:     "1.34",
				SchemaLocations: (&Globals{KubeconformCRDs: true}).kubeconformSchemaLocations(),
			},
			wantLocations: []string{
				bundledKubeconformSchemaLocation,
				datreeCRDCatalogSchemaLocation,
			},
		},
		{
			name: "bundled schemas only",
			opts: KubeconformOptions{
				KubeVersion:     "1.34",
				SchemaLocations: (&Globals{KubeconformCRDs: false}).kubeconformSchemaLocations(),
			},
			wantLocations: []string{bundledKubeconformSchemaLocation},
		},
		{
			name: "custom locations",
			opts: KubeconformOptions{
				KubeVersion:     "1.34",
				SchemaLocations: []string{"https://example.com/schemas/{{.ResourceKind}}.json"},
			},
			wantLocations: []string{"https://example.com/schemas/{{.ResourceKind}}.json"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := testutil.NewStubRunner(t)
			r.OnStream("kubeconform", func(
				stdout, stderr io.Writer, stdin io.Reader, args ...string,
			) error {
				_, _ = stdout.Write([]byte(validJSON))
				return nil
			})

			if _, err := runKubeconform(
				context.Background(),
				tc.opts,
				[]byte("kind: Pod\n"),
			); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			call, ok := r.CallMatching("kubeconform")
			if !ok {
				t.Fatal("expected kubeconform to be called")
			}
			got := flagValues(call.Args, "-schema-location")
			if len(got) != len(tc.wantLocations) {
				t.Fatalf("got -schema-location values %v, want %v", got, tc.wantLocations)
			}
			for i := range tc.wantLocations {
				if got[i] != tc.wantLocations[i] {
					t.Errorf("schema location %d: got %q, want %q", i, got[i], tc.wantLocations[i])
				}
			}
			if tc.wantCache && !hasFlagWithValue(call.Args, "-cache", tc.opts.CacheDir) {
				t.Errorf("expected -cache %q in args: %v", tc.opts.CacheDir, call.Args)
			}
			if !tc.wantCache {
				if containsToken(call.Args, "-cache") {
					t.Errorf("did not expect -cache in args: %v", call.Args)
				}
			}
		})
	}
}

func TestRunKubeconformCache(t *testing.T) {
	const validJSON = `{"resources":[],"summary":{"valid":1,"invalid":0,"errors":0,"skipped":0}}`

	t.Run("creates cache directory when enabled", func(t *testing.T) {
		cacheDir := filepath.Join(t.TempDir(), "kubeconform-cache")
		r := testutil.NewStubRunner(t)
		r.OnStream("kubeconform", func(
			stdout, stderr io.Writer, stdin io.Reader, args ...string,
		) error {
			_, _ = stdout.Write([]byte(validJSON))
			return nil
		})

		opts := KubeconformOptions{
			KubeVersion:     "1.34",
			SchemaLocations: []string{datreeCRDCatalogSchemaLocation},
			Cache:           true,
			CacheDir:        cacheDir,
		}
		if _, err := runKubeconform(context.Background(), opts, []byte("kind: Pod\n")); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		info, err := os.Stat(cacheDir)
		if err != nil {
			t.Fatalf("expected cache directory to be created: %v", err)
		}
		if !info.IsDir() {
			t.Fatalf("expected %s to be a directory", cacheDir)
		}

		call, ok := r.CallMatching("kubeconform")
		if !ok {
			t.Fatal("expected kubeconform to be called")
		}
		if !hasFlagWithValue(call.Args, "-cache", cacheDir) {
			t.Errorf("expected -cache %q in args: %v", cacheDir, call.Args)
		}
	})

	t.Run("does not create cache directory when disabled", func(t *testing.T) {
		cacheDir := filepath.Join(t.TempDir(), "kubeconform-cache")
		r := testutil.NewStubRunner(t)
		r.OnStream("kubeconform", func(
			stdout, stderr io.Writer, stdin io.Reader, args ...string,
		) error {
			_, _ = stdout.Write([]byte(validJSON))
			return nil
		})

		opts := KubeconformOptions{
			KubeVersion:     "1.34",
			SchemaLocations: []string{datreeCRDCatalogSchemaLocation},
			Cache:           false,
			CacheDir:        cacheDir,
		}
		if _, err := runKubeconform(context.Background(), opts, []byte("kind: Pod\n")); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if _, err := os.Stat(cacheDir); !os.IsNotExist(err) {
			t.Fatalf("expected cache directory not to exist, stat err: %v", err)
		}

		call, ok := r.CallMatching("kubeconform")
		if !ok {
			t.Fatal("expected kubeconform to be called")
		}
		if containsToken(call.Args, "-cache") {
			t.Errorf("did not expect -cache in args: %v", call.Args)
		}
	})
}

func TestExpandHomeDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	tests := []struct {
		in   string
		want string
	}{
		{in: "~", want: home},
		{in: "~/.cache/kubeconform", want: filepath.Join(home, ".cache", "kubeconform")},
		{in: "/var/cache/kubeconform", want: "/var/cache/kubeconform"},
		{in: "relative/cache", want: "relative/cache"},
	}
	for _, tc := range tests {
		got, err := expandHomeDir(tc.in)
		if err != nil {
			t.Fatalf("expandHomeDir(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("expandHomeDir(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestKubeconformFlagsKong verifies the flag defaults and repeatable parsing.
func TestKubeconformFlagsKong(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		var cli CLI
		parser, err := kong.New(&cli, kong.Name("pnbapp"))
		if err != nil {
			t.Fatalf("failed to create kong parser: %v", err)
		}
		if _, err := parser.Parse([]string{"template"}); err != nil {
			t.Fatalf("failed to parse: %v", err)
		}
		if !cli.KubeconformCRDs {
			t.Error("expected --kubeconform-crds to default to true")
		}
		if !cli.KubeconformCache {
			t.Error("expected --kubeconform-cache to default to true")
		}
		if cli.KubeconformCacheDir != defaultKubeconformCacheDir {
			t.Errorf("expected cache dir %q, got %q",
				defaultKubeconformCacheDir, cli.KubeconformCacheDir)
		}
		if len(cli.KubeconformSchemaLocations) != 0 {
			t.Errorf("expected no explicit schema locations, got %v",
				cli.KubeconformSchemaLocations)
		}
	})

	t.Run("explicit and negated flags", func(t *testing.T) {
		var cli CLI
		parser, err := kong.New(&cli, kong.Name("pnbapp"))
		if err != nil {
			t.Fatalf("failed to create kong parser: %v", err)
		}
		args := []string{
			"template",
			"--no-kubeconform-crds",
			"--kubeconform-schema-location", "default",
			"--kubeconform-schema-location", "https://example.com/{{.ResourceKind}}.json",
			"--no-kubeconform-cache",
			"--kubeconform-cache-dir", "/tmp/kc",
		}
		if _, err := parser.Parse(args); err != nil {
			t.Fatalf("failed to parse: %v", err)
		}
		if cli.KubeconformCRDs {
			t.Error("expected --no-kubeconform-crds to set CRDs false")
		}
		if cli.KubeconformCache {
			t.Error("expected --no-kubeconform-cache to set cache false")
		}
		if cli.KubeconformCacheDir != "/tmp/kc" {
			t.Errorf("expected cache dir /tmp/kc, got %q", cli.KubeconformCacheDir)
		}
		want := []string{
			"default",
			"https://example.com/{{.ResourceKind}}.json",
		}
		if len(cli.KubeconformSchemaLocations) != len(want) {
			t.Fatalf("got %v, want %v", cli.KubeconformSchemaLocations, want)
		}
		for i := range want {
			if cli.KubeconformSchemaLocations[i] != want[i] {
				t.Errorf("location %d: got %q, want %q",
					i, cli.KubeconformSchemaLocations[i], want[i])
			}
		}
	})
}

// TestRunKubeconformCacheDirFailure ensures a clear error when the cache
// directory cannot be created.
func TestRunKubeconformCacheDirFailure(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(parent, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := KubeconformOptions{
		KubeVersion: "1.34",
		Cache:       true,
		CacheDir:    filepath.Join(parent, "cache"),
	}
	_, err := runKubeconform(context.Background(), opts, []byte("kind: Pod\n"))
	if err == nil {
		t.Fatal("expected an error when the cache directory cannot be created")
	}
	if !strings.Contains(err.Error(), "failed to create kubeconform cache directory") {
		t.Errorf("unexpected error: %v", err)
	}
}

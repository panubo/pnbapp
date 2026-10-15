package bundle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

func TestListTags_Crane(t *testing.T) {
	stubLookPath(t, "crane")
	r := testutil.NewRunner(t)
	r.On("crane", func(args ...string) ([]byte, error) {
		if !strings.Contains(strings.Join(args, " "), "ls") {
			t.Fatalf("unexpected crane args: %v", args)
		}
		return []byte("1\nv2\n10\n\nlatest\n3\n"), nil
	}, "ls")

	tags, err := ListTags(context.Background(), "registry.example.com/bundle")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"1", "v2", "10", "latest", "3"}
	if len(tags) != len(want) {
		t.Fatalf("expected %d tags, got %v", len(want), tags)
	}
	for i := range want {
		if tags[i] != want[i] {
			t.Errorf("tag %d = %q, want %q", i, tags[i], want[i])
		}
	}
}

func TestListTags_SkopeoFallback(t *testing.T) {
	stubLookPath(t, "skopeo")
	r := testutil.NewRunner(t)
	r.On("skopeo", func(args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "list-tags") || !strings.Contains(joined, "docker://") {
			t.Fatalf("unexpected skopeo args: %v", args)
		}
		return []byte(`{"Tags":["0","7","14","v1.0"]}`), nil
	}, "list-tags")

	tags, err := ListTags(context.Background(), "registry.example.com/bundle")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tags) != 4 || tags[0] != "0" || tags[2] != "14" {
		t.Errorf("unexpected tags: %v", tags)
	}
}

func TestListTags_NeitherTool(t *testing.T) {
	stubLookPath(t)
	testutil.NewRunner(t)

	_, err := ListTags(context.Background(), "registry.example.com/bundle")
	if err == nil || !strings.Contains(err.Error(), "neither crane nor skopeo") {
		t.Errorf("expected tooling error, got %v", err)
	}
}

func TestListTags_Errors(t *testing.T) {

	t.Run("crane fails", func(t *testing.T) {
		stubLookPath(t, "crane")
		r := testutil.NewRunner(t)
		r.On("crane", func(...string) ([]byte, error) {
			return nil, errors.New("boom")
		}, "ls")
		if _, err := ListTags(context.Background(), "repo"); err == nil {
			t.Error("expected error")
		}
	})

	t.Run("skopeo bad json", func(t *testing.T) {
		stubLookPath(t, "skopeo")
		r := testutil.NewRunner(t)
		r.On("skopeo", func(...string) ([]byte, error) {
			return []byte("not json"), nil
		}, "list-tags")
		if _, err := ListTags(context.Background(), "repo"); err == nil {
			t.Error("expected error")
		}
	})
}

func TestLatestTag(t *testing.T) {
	stubLookPath(t, "crane")
	r := testutil.NewRunner(t)
	r.On("crane", func(...string) ([]byte, error) {
		return []byte("1\n3\nv2\n10\n-1\n0\njunk\n"), nil
	}, "ls")

	got, err := LatestTag(context.Background(), "repo")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 10 {
		t.Errorf("LatestTag = %d, want 10", got)
	}
}

func TestLatestTag_Empty(t *testing.T) {
	stubLookPath(t, "crane")
	r := testutil.NewRunner(t)
	r.On("crane", func(...string) ([]byte, error) {
		return []byte(""), nil
	}, "ls")

	got, err := LatestTag(context.Background(), "repo")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 0 {
		t.Errorf("LatestTag = %d, want 0", got)
	}
}

func TestPush(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		r := testutil.NewRunner(t)
		r.On("oras", func(args ...string) ([]byte, error) {
			joined := strings.Join(args, " ")
			for _, want := range []string{
				"push", "--image-spec", "v1.0",
				"--artifact-type=application/vnd.panubo.pnbapp.bundle",
				"repo:7", ".",
			} {
				if !strings.Contains(joined, want) {
					t.Errorf("oras push args %q missing %q", joined, want)
				}
			}
			return nil, nil
		})
		if err := Push(context.Background(), "repo", 7, "/scratch"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// oras must run from the scratch dir and push "." (relative), so the
		// pushed content paths do not trip oras' absolute-path validation.
		call, ok := r.CallMatching("oras", "push")
		if !ok {
			t.Fatal("expected an oras push call")
		}
		if call.Dir != "/scratch" {
			t.Errorf("oras push working dir = %q, want /scratch", call.Dir)
		}
	})

	t.Run("error", func(t *testing.T) {
		r := testutil.NewRunner(t)
		r.On("oras", func(...string) ([]byte, error) { return nil, errors.New("boom") })
		if err := Push(context.Background(), "repo", 7, "/scratch"); err == nil {
			t.Error("expected error")
		}
	})
}

func TestPull(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		r := testutil.NewRunner(t)
		r.On("oras", func(args ...string) ([]byte, error) {
			joined := strings.Join(args, " ")
			for _, want := range []string{"pull", "repo:7", "-o", "/scratch"} {
				if !strings.Contains(joined, want) {
					t.Errorf("oras pull args %q missing %q", joined, want)
				}
			}
			return nil, nil
		})
		if err := Pull(context.Background(), "repo", 7, "/scratch"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("error", func(t *testing.T) {
		r := testutil.NewRunner(t)
		r.On("oras", func(...string) ([]byte, error) { return nil, errors.New("boom") })
		if err := Pull(context.Background(), "repo", 7, "/scratch"); err == nil {
			t.Error("expected error")
		}
	})
}

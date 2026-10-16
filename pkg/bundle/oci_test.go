package bundle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

func TestListTags(t *testing.T) {
	r := testutil.NewStubRunner(t)
	r.On("oras", func(args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "repo") || !strings.Contains(joined, "tags") {
			t.Fatalf("unexpected oras args: %v", args)
		}
		return []byte("1\nv2\n10\n\nlatest\n3\n"), nil
	}, "repo", "tags")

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

func TestListTags_Error(t *testing.T) {
	r := testutil.NewStubRunner(t)
	r.On("oras", func(...string) ([]byte, error) {
		return nil, errors.New("boom")
	}, "repo", "tags")
	if _, err := ListTags(context.Background(), "repo"); err == nil {
		t.Error("expected error")
	}
}

func TestLatestTag(t *testing.T) {
	r := testutil.NewStubRunner(t)
	r.On("oras", func(...string) ([]byte, error) {
		return []byte("1\n3\nv2\n10\n-1\n0\njunk\n"), nil
	}, "repo", "tags")

	got, err := LatestTag(context.Background(), "repo")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 10 {
		t.Errorf("LatestTag = %d, want 10", got)
	}
}

func TestLatestTag_Empty(t *testing.T) {
	r := testutil.NewStubRunner(t)
	r.On("oras", func(...string) ([]byte, error) {
		return []byte(""), nil
	}, "repo", "tags")

	got, err := LatestTag(context.Background(), "repo")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 0 {
		t.Errorf("LatestTag = %d, want 0", got)
	}
}

func TestTagToolingAvailable(t *testing.T) {
	t.Run("oras present", func(t *testing.T) {
		stubLookPath(t, "oras")
		if !TagToolingAvailable() {
			t.Error("expected TagToolingAvailable true when oras is on PATH")
		}
	})
	t.Run("oras absent", func(t *testing.T) {
		stubLookPath(t)
		if TagToolingAvailable() {
			t.Error("expected TagToolingAvailable false when oras is not on PATH")
		}
	})
}

func TestPush(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		r := testutil.NewStubRunner(t)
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
		r := testutil.NewStubRunner(t)
		r.On("oras", func(...string) ([]byte, error) { return nil, errors.New("boom") })
		if err := Push(context.Background(), "repo", 7, "/scratch"); err == nil {
			t.Error("expected error")
		}
	})
}

func TestPull(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		r := testutil.NewStubRunner(t)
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
		r := testutil.NewStubRunner(t)
		r.On("oras", func(...string) ([]byte, error) { return nil, errors.New("boom") })
		if err := Pull(context.Background(), "repo", 7, "/scratch"); err == nil {
			t.Error("expected error")
		}
	})
}

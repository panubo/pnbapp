package sops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanFakeContent(t *testing.T) {
	t.Parallel()
	yamlData := `
chart: testchart
sops:
  version: 3.7.3
  pgp: []
secret_key: "ENC[AES256_GCM,data:1234,tag:abc]"
secret_key_comment: "this is a comment"
secret_key_comment_type: "type:comment"
nested:
  nested_secret: "ENC[AES256]"
  nested_secret_comment: "another"
  nested_secret_comment_type: "type:comment"
`

	cleaned, err := CleanFakeContent([]byte(yamlData))
	if err != nil {
		t.Fatalf("failed to clean sops content: %v", err)
	}

	cleanedStr := string(cleaned)

	// Verify sops key was deleted
	if strings.Contains(cleanedStr, "sops:") {
		t.Error("expected 'sops:' block to be deleted")
	}

	// Verify type:comment keys were deleted
	if strings.Contains(cleanedStr, "secret_key_comment_type") ||
		strings.Contains(cleanedStr, "nested_secret_comment_type") {
		t.Error("expected keys with 'type:comment' value to be deleted")
	}

	// Verify other keys are preserved
	if !strings.Contains(cleanedStr, "secret_key:") ||
		!strings.Contains(cleanedStr, "nested_secret:") {
		t.Error("expected standard keys to be preserved")
	}
}

func TestCleanFakeContent_InvalidYAML(t *testing.T) {
	t.Parallel()
	_, err := CleanFakeContent([]byte(":\tnot: [valid yaml"))
	if err == nil {
		t.Fatal("expected error for invalid YAML, got nil")
	}
}

func TestCleanFakeFile(t *testing.T) {
	t.Run("existing file", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "secrets.yaml")
		if err := os.WriteFile(
			path, []byte("sops:\n  version: 3.7.3\nkey: ENC[AES256_GCM,data:x]\n"), 0600,
		); err != nil {
			t.Fatal(err)
		}

		cleaned, err := CleanFakeFile(path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Contains(string(cleaned), "sops:") {
			t.Errorf("expected sops key to be cleaned, got: %s", cleaned)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		t.Parallel()
		if _, err := CleanFakeFile("non-existent-file.yaml"); err == nil {
			t.Fatal("expected error for missing file, got nil")
		}
	})
}

func TestIsSopsFile(t *testing.T) {
	t.Run("top level sops key", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "sops.yaml")
		if err := os.WriteFile(path, []byte("sops:\n  version: 3.7.3\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if !IsSopsFile(path) {
			t.Error("expected IsSopsFile to return true")
		}
	})

	t.Run("no sops key", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "normal.yaml")
		if err := os.WriteFile(path, []byte("key: value\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if IsSopsFile(path) {
			t.Error("expected IsSopsFile to return false")
		}
	})

	t.Run("missing file", func(t *testing.T) {
		t.Parallel()
		if IsSopsFile("non-existent-file.yaml") {
			t.Error("expected IsSopsFile to return false for missing file")
		}
	})

	// Documents current behaviour: the scan matches a line that trims to
	// "sops:", so an *indented* (nested) sops key also reports true. This is
	// a known false-positive risk (see ISSUES.md) pinned here on purpose.
	t.Run("indented sops key (documents current behaviour)", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "nested.yaml")
		if err := os.WriteFile(
			path,
			[]byte("chart:\n  sops:\n    version: 3\n"),
			0600,
		); err != nil {
			t.Fatal(err)
		}
		if !IsSopsFile(path) {
			t.Error("expected IsSopsFile to return true for indented sops key (current behaviour)")
		}
	})
}

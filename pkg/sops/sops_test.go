package sops

import (
	"strings"
	"testing"
)

func TestCleanFakeContent(t *testing.T) {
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

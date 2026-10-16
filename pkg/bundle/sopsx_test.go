package bundle

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panubo/pnbapp/internal/testutil"
)

// #nosec G101 -- fake secret content used only inside unit tests
const (
	configMapDoc = `apiVersion: v1
kind: ConfigMap
metadata:
  name: cm
data:
  key: value
`
	secretDoc = `apiVersion: v1
kind: Secret
metadata:
  name: topsecret
type: Opaque
data:
  password: cGFzc3c=
`
	listDoc = `apiVersion: v1
kind: List
items:
  - apiVersion: v1
    kind: ConfigMap
    metadata:
      name: cm
`
)

func TestSplitYAMLDocs(t *testing.T) {

	tests := []struct {
		name string
		raw  string
		want int
	}{
		{"empty", "", 0},
		{"single doc", configMapDoc, 1},
		{"two docs", configMapDoc + "---\n" + secretDoc, 2},
		{"leading separator", "---\n" + secretDoc, 1},
		{"separator with trailing space", configMapDoc + "--- \n" + secretDoc, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {

			docs := splitYAMLDocs([]byte(tc.raw))
			if len(docs) != tc.want {
				t.Fatalf("expected %d docs, got %d: %q", tc.want, len(docs), docs)
			}
			// Lossless rejoin: joining with "\n" must reconstruct the input.
			if joined := strings.Join(docs, "\n"); joined != tc.raw {
				t.Errorf("rejoin mismatch:\ngot:  %q\nwant: %q", joined, tc.raw)
			}
		})
	}
}

func TestIsDocSeparator(t *testing.T) {

	tests := []struct {
		line string
		want bool
	}{
		{"---", true},
		{"--- ", true},
		{"---\t", true},
		{"----", false},
		{"---foo", false},
		{"--", false},
		{"abc", false},
	}
	for _, tc := range tests {
		if got := isDocSeparator(tc.line); got != tc.want {
			t.Errorf("isDocSeparator(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

func TestDocKind(t *testing.T) {

	if kind, err := docKind(secretDoc); err != nil || kind != "Secret" {
		t.Errorf("docKind(secret) = %q, %v", kind, err)
	}
	if kind, err := docKind(configMapDoc); err != nil || kind != "ConfigMap" {
		t.Errorf("docKind(configmap) = %q, %v", kind, err)
	}
	if kind, err := docKind(""); err != nil || kind != "" {
		t.Errorf("docKind(empty) = %q, %v", kind, err)
	}
	if kind, err := docKind("# just a comment\n"); err != nil || kind != "" {
		t.Errorf("docKind(comment) = %q, %v", kind, err)
	}
	if _, err := docKind(":\n  bad: [yaml"); err == nil {
		t.Error("expected parse error for invalid yaml")
	}
}

func TestCheckDocs(t *testing.T) {

	if err := checkDocs([]string{configMapDoc, secretDoc}, "f"); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if err := checkDocs([]string{listDoc}, "f"); err == nil ||
		!strings.Contains(err.Error(), "List") {
		t.Errorf("expected List error, got %v", err)
	}
}

// stubSops registers sops handlers: filestatus reports not-encrypted, and
// -e/-i and -d -i calls are simulated by rewriting the target file with a
// marker prefix. It records the sops calls for assertion.
func stubSops(t *testing.T, marker string) *testutil.StubRunner {
	t.Helper()
	r := testutil.NewStubRunner(t)
	r.On("sops", func(args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "filestatus"):
			return []byte(`{"encrypted":false}`), nil
		case strings.Contains(joined, "-e"):
			return simulateSopsFile(args, "ENCRYPTED("+marker+")")
		case strings.Contains(joined, "-d"):
			return simulateSopsFile(args, "DECRYPTED("+marker+")")
		}
		t.Fatalf("unexpected sops args: %v", args)
		return nil, nil
	})
	return r
}

// simulateSopsFile finds the -i target file and rewrites its content with a
// marker prefix, simulating sops' in-place operation. A leading "---" document
// separator (if any) is kept ahead of the marker, mirroring how sops leaves
// document structure intact.
func simulateSopsFile(args []string, marker string) ([]byte, error) {
	for i, a := range args {
		if a != "-i" || i+1 >= len(args) {
			continue
		}
		data, err := os.ReadFile(args[i+1]) // #nosec G304 -- test fixture path
		if err != nil {
			return nil, err
		}
		s := string(data)
		sep := ""
		if strings.HasPrefix(s, "---\n") {
			sep = "---\n"
			s = s[len(sep):]
		}
		// #nosec G306,G703 -- simulated sops in-place edit of a test temp file
		if err := os.WriteFile(args[i+1], []byte(sep+marker+s), 0o600); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func TestProcessDir_Encrypt(t *testing.T) {

	dir := t.TempDir()
	// Mixed: configmap + secret in one file.
	if err := writeFile(dir+"/mixed.yaml", configMapDoc+"---\n"+secretDoc); err != nil {
		t.Fatal(err)
	}
	// No secrets at all.
	if err := writeFile(dir+"/plain.yaml", configMapDoc); err != nil {
		t.Fatal(err)
	}
	// Two secrets in one file.
	if err := writeFile(dir+"/dual.yaml", secretDoc+"---\n"+secretDoc); err != nil {
		t.Fatal(err)
	}

	sopsArgs := []string{"--kms", "arn:xyz", "--encryption-context", "ctx"}
	r := stubSops(t, "A")
	_ = r

	if err := ProcessDir(context.Background(), dir, EncryptMode, sopsArgs, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	mixed, err := readFile(t, dir+"/mixed.yaml")
	if err != nil {
		t.Fatal(err)
	}
	mixedStr := mixed
	// ConfigMap doc untouched, Secret doc encrypted (the marker prefixes the
	// doc chunk, which includes its leading "---" separator), order preserved.
	if !strings.Contains(mixedStr, "kind: ConfigMap") ||
		!strings.Contains(mixedStr, "  key: value") {
		t.Errorf("configmap doc was modified: %q", mixedStr)
	}
	if !strings.Contains(mixedStr, "---\nENCRYPTED(A)"+secretDoc) {
		t.Errorf("secret doc was not encrypted: %q", mixedStr)
	}
	if idx := strings.Index(mixedStr, "kind: ConfigMap"); idx == -1 ||
		strings.Index(mixedStr, "ENCRYPTED(A)") < idx {
		t.Errorf("document order not preserved: %q", mixedStr)
	}
	// Encryption args must include the encrypted-regex and config null.
	call, ok := r.CallMatching("sops", "--encrypted-regex", "^(data|stringData)$", "-e")
	if !ok {
		t.Fatal("expected sops encrypt call with encrypted-regex")
	}
	for _, want := range []string{"--config", "/dev/null", "--kms", "arn:xyz",
		"--encryption-context", "ctx"} {
		if !contains(call.Args, want) {
			t.Errorf("sops encrypt args %v missing %q", call.Args, want)
		}
	}

	plain, err := readFile(t, dir+"/plain.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if plain != configMapDoc {
		t.Errorf("plain file was modified: %q", plain)
	}

	dual, err := readFile(t, dir+"/dual.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(dual, "ENCRYPTED(A)") != 2 {
		t.Errorf("expected both secret docs encrypted: %q", dual)
	}
}

// simulateSopsFileStripSeparator mimics real sops: it rewrites the -i target
// in place, prefixing the marker and dropping a leading "---" document
// separator, as sops does when rewriting a single-document file.
func simulateSopsFileStripSeparator(args []string, marker string) ([]byte, error) {
	for i, a := range args {
		if a != "-i" || i+1 >= len(args) {
			continue
		}
		data, err := os.ReadFile(args[i+1]) // #nosec G304 -- test fixture path
		if err != nil {
			return nil, err
		}
		data = bytes.TrimPrefix(data, []byte("---\n"))
		// #nosec G306,G703 -- simulated sops in-place edit of a test temp file
		if err := os.WriteFile(args[i+1], []byte(marker+string(data)), 0o600); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// TestProcessDir_Encrypt_SeparatorPreservedWhenSopsStripsIt is a regression
// test: sops drops the leading "---" when rewriting a single-document file, so
// a Secret doc that is not first in the file would lose its document
// separator on reassembly and merge into the preceding document.
func TestProcessDir_Encrypt_SeparatorPreservedWhenSopsStripsIt(t *testing.T) {
	dir := t.TempDir()
	if err := writeFile(dir+"/mixed.yaml", configMapDoc+"---\n"+secretDoc); err != nil {
		t.Fatal(err)
	}

	marker := "ENCRYPTED(sep)"
	r := testutil.NewStubRunner(t)
	r.On("sops", func(args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "filestatus"):
			return []byte(`{"encrypted":false}`), nil
		case strings.Contains(joined, "-e"):
			return simulateSopsFileStripSeparator(args, marker)
		}
		t.Fatalf("unexpected sops args: %v", args)
		return nil, nil
	})
	_ = r

	if err := ProcessDir(
		context.Background(),
		dir,
		EncryptMode,
		[]string{"--age", "age1test"},
		nil,
	); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	out, err := readFile(t, dir+"/mixed.yaml")
	if err != nil {
		t.Fatal(err)
	}
	want := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\ndata:\n  key: value\n" +
		"---\n" + marker +
		"apiVersion: v1\nkind: Secret\nmetadata:\n  name: topsecret\ntype: Opaque\ndata:\n  password: cGFzc3c=\n"
	if out != want {
		t.Errorf("reassembled file:\ngot:  %q\nwant: %q", out, want)
	}
}

func TestProcessDir_EncryptAlreadyEncrypted(t *testing.T) {

	dir := t.TempDir()
	// A sops-encrypted secret: parseable YAML with ENC[...] values.
	if err := writeFile(
		dir+"/enc.yaml",
		"apiVersion: v1\nkind: Secret\nmetadata:\n  name: topsecret\ndata:\n  password: ENC[PRE]\n",
	); err != nil {
		t.Fatal(err)
	}

	r := testutil.NewStubRunner(t)
	r.On("sops", func(args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "filestatus"):
			return []byte(`{"encrypted":true}`), nil
		case strings.Contains(joined, "-e"):
			return simulateSopsFile(args, "ENCRYPTED(re)")
		case strings.Contains(joined, "-d"):
			// Whole-file normalisation decrypt: ENC[PRE] -> plaintext.
			for i, a := range args {
				if a == "-i" && i+1 < len(args) {
					data, err := os.ReadFile(args[i+1]) // #nosec G304 -- test fixture path
					if err != nil {
						return nil, err
					}
					cleaned := strings.ReplaceAll(string(data), "ENC[PRE]", "cGFzc3c=")
					// #nosec G306,G703 -- simulated in-place edit of a test temp file
					if err := os.WriteFile(args[i+1], []byte(cleaned), 0o600); err != nil {
						return nil, err
					}
				}
			}
			return nil, nil
		}
		t.Fatalf("unexpected sops args: %v", args)
		return nil, nil
	})

	if err := ProcessDir(
		context.Background(),
		dir,
		EncryptMode,
		[]string{"--kms", "k"},
		nil,
	); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	out, err := readFile(t, dir+"/enc.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "ENCRYPTED(re)") {
		t.Errorf("expected re-encrypted secret, got %q", out)
	}
	if !strings.Contains(out, "cGFzc3c=") {
		t.Errorf("normalisation decrypt did not run, got %q", out)
	}
	if strings.Contains(out, "ENC[PRE]") {
		t.Errorf("old encrypted value survived, got %q", out)
	}
}

func TestProcessDir_Decrypt(t *testing.T) {

	dir := t.TempDir()
	if err := writeFile(dir+"/enc.yaml",
		"ENCRYPTED(x)"+configMapDoc+"---\nENCRYPTED(x)"+secretDoc); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(dir+"/clean.yaml", configMapDoc); err != nil {
		t.Fatal(err)
	}

	_ = stubSops(t, "B")

	if err := ProcessDir(context.Background(), dir, DecryptMode, nil, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	outStr, err := readFile(t, dir+"/enc.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// The configmap doc was not a Secret: it keeps its original (fake-encrypted)
	// content untouched; only the secret doc went through sops -d.
	if !strings.Contains(outStr, "ENCRYPTED(x)"+configMapDoc[:40]) {
		t.Errorf("non-secret doc should be untouched: %q", outStr)
	}
	if !strings.Contains(outStr, "---\nDECRYPTED(B)ENCRYPTED(x)"+secretDoc) {
		t.Errorf("secret doc was not decrypted: %q", outStr)
	}

	clean, err := readFile(t, dir+"/clean.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if clean != configMapDoc {
		t.Errorf("clean file was modified: %q", clean)
	}
}

func TestProcessDir_ListError(t *testing.T) {

	dir := t.TempDir()
	if err := writeFile(dir+"/list.yaml", listDoc); err != nil {
		t.Fatal(err)
	}
	testutil.NewStubRunner(t)

	for _, mode := range []SopsMode{EncryptMode, DecryptMode} {
		if err := ProcessDir(context.Background(), dir, mode, nil, nil); err == nil ||
			!strings.Contains(err.Error(), "List") {
			t.Errorf("mode %v: expected List error, got %v", mode, err)
		}
	}
}

func TestProcessDir_ParseError(t *testing.T) {

	dir := t.TempDir()
	if err := writeFile(dir+"/bad.yaml", ": bad [yaml\n"); err != nil {
		t.Fatal(err)
	}
	testutil.NewStubRunner(t)

	if err := ProcessDir(context.Background(), dir, EncryptMode, nil, nil); err == nil {
		t.Error("expected parse error")
	}
}

func TestFileIsSopsEncrypted(t *testing.T) {

	r := testutil.NewStubRunner(t)
	r.On("sops", func(args ...string) ([]byte, error) {
		if !strings.Contains(strings.Join(args, " "), "filestatus") {
			t.Fatalf("unexpected sops args: %v", args)
		}
		return []byte(`{"encrypted":true}`), nil
	}, "filestatus")

	enc, err := fileIsSopsEncrypted(context.Background(), "/tmp/f")
	if err != nil || !enc {
		t.Errorf("expected encrypted=true, got %v, %v", enc, err)
	}
}

func TestFilesWithSecrets(t *testing.T) {

	dir := t.TempDir()
	_ = writeFile(dir+"/a.yaml", configMapDoc)
	_ = writeFile(dir+"/b.yaml", configMapDoc+"---\n"+secretDoc)
	_ = writeFile(dir+"/c.yaml", secretDoc)

	got, err := FilesWithSecrets([]string{
		dir + "/a.yaml", dir + "/b.yaml", dir + "/c.yaml",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 files with secrets, got %v", got)
	}
	for _, p := range got {
		if filepath.Base(p) == "a.yaml" {
			t.Errorf("a.yaml should not be in the list: %v", got)
		}
	}
}

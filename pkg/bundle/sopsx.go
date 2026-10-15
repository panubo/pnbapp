package bundle

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/panubo/pnbapp/pkg/sys"
	"gopkg.in/yaml.v3"
)

// SopsMode selects the direction of secret processing.
type SopsMode int

const (
	// EncryptMode encrypts kind: Secret documents (push path).
	EncryptMode SopsMode = iota
	// DecryptMode decrypts kind: Secret documents (pull path).
	DecryptMode
)

// Logf is a progress logger; pass nil to disable.
type Logf func(format string, args ...any)

// ProcessDir processes every file under dir (sorted) in place.
// sopsArgs are the encryption args from the bundle config (kms/age/context);
// they are only consulted in EncryptMode.
func ProcessDir(
	ctx context.Context,
	dir string,
	mode SopsMode,
	sopsArgs []string,
	logf Logf,
) error {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to walk %s: %w", dir, err)
	}
	sort.Strings(files)

	for _, file := range files {
		if err := processFile(ctx, file, mode, sopsArgs, logf); err != nil {
			return fmt.Errorf("failed to process %s: %w", file, err)
		}
	}
	return nil
}

func processFile(
	ctx context.Context,
	path string,
	mode SopsMode,
	sopsArgs []string,
	logf Logf,
) error {
	log := logf
	if log == nil {
		log = func(string, ...any) {}
	}

	docs, err := readDocs(path)
	if err != nil {
		return err
	}
	if err := checkDocs(docs, path); err != nil {
		return err
	}

	switch mode {
	case EncryptMode:
		// Normalise: if the file is already sops-encrypted (e.g. an
		// already-encrypted extras manifest), decrypt it first so that the
		// per-document encryption below always starts from plaintext.
		encrypted, err := fileIsSopsEncrypted(ctx, path)
		if err != nil {
			return err
		}
		if encrypted {
			log(">> Encrypt: %s is already encrypted, decrypting before re-encrypt", path)
			if err := runSops(ctx, path, sopsArgs, false); err != nil {
				return err
			}
			docs, err = readDocs(path)
			if err != nil {
				return err
			}
			if err := checkDocs(docs, path); err != nil {
				return err
			}
		}
		return encryptSecretDocs(ctx, path, docs, sopsArgs, log)

	case DecryptMode:
		return decryptSecretDocs(ctx, path, docs, sopsArgs, log)

	default:
		return fmt.Errorf("unknown sops mode %d", mode)
	}
}

func readDocs(path string) ([]string, error) {
	// #nosec G304 -- path is a bundle manifest inside the scratch dir
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return splitYAMLDocs(data), nil
}

// checkDocs rejects kind: List documents, which cannot be handled because it
// is not possible to find and encrypt/decrypt the embedded secrets.
func checkDocs(docs []string, path string) error {
	for i, doc := range docs {
		kind, err := docKind(doc)
		if err != nil {
			return fmt.Errorf("%s: failed to parse document %d: %w", path, i+1, err)
		}
		if kind == "List" {
			return fmt.Errorf("%s: found a k8s List object in document %d; lists are not supported",
				path, i+1)
		}
	}
	return nil
}

func hasSecretDocs(docs []string) bool {
	for _, doc := range docs {
		if kind, err := docKind(doc); err == nil && kind == "Secret" {
			return true
		}
	}
	return false
}

// encryptSecretDocs encrypts every kind: Secret document in the file. Files
// without Secret documents are left untouched.
func encryptSecretDocs(
	ctx context.Context,
	path string,
	docs []string,
	sopsArgs []string,
	logf Logf,
) error {
	if !hasSecretDocs(docs) {
		return nil
	}
	return rewriteSecretDocs(ctx, path, docs, func(ctx context.Context, f string) error {
		args := append([]string{"--config", "/dev/null"}, sopsArgs...)
		args = append(args, "--encrypted-regex", "^(data|stringData)$", "-e", "-i", f)
		return runSopsArgs(ctx, args)
	}, logf)
}

// decryptSecretDocs decrypts every kind: Secret document in the file.
func decryptSecretDocs(
	ctx context.Context,
	path string,
	docs []string,
	sopsArgs []string,
	logf Logf,
) error {
	if !hasSecretDocs(docs) {
		return nil
	}
	return rewriteSecretDocs(ctx, path, docs, func(ctx context.Context, f string) error {
		args := append([]string{"--config", "/dev/null"}, sopsArgs...)
		args = append(args, "-d", "-i", f)
		return runSopsArgs(ctx, args)
	}, logf)
}

// rewriteSecretDocs splits the file into single-document temp files, runs the
// given sops action on each Secret document, and writes the reassembled file
// back preserving document order.
func rewriteSecretDocs(
	ctx context.Context,
	path string,
	docs []string,
	action func(ctx context.Context, file string) error,
	logf Logf,
) error {
	logf(">> SOPS: processing %s", path)

	tmpDir, err := os.MkdirTemp("", "pnbapp-bundle-sops-*")
	if err != nil {
		return fmt.Errorf("failed to create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	for i, doc := range docs {
		kind, err := docKind(doc)
		if err != nil {
			return fmt.Errorf("failed to parse document %d: %w", i+1, err)
		}
		if kind != "Secret" {
			continue
		}
		// Documents other than the first carry their leading "---" separator.
		// sops rewrites a single-document file without that separator, which
		// would merge this document into the previous one on reassembly; it is
		// restored below if missing.
		hadSeparator := isDocSeparator(firstLine(doc))
		docFile := filepath.Join(tmpDir, fmt.Sprintf("%04d.yml", i))
		// #nosec G306 -- temp file holds transient manifest content, removed on exit
		if err := os.WriteFile(docFile, []byte(doc), 0o600); err != nil {
			return err
		}
		if err := action(ctx, docFile); err != nil {
			return fmt.Errorf("sops failed on document %d of %s: %w", i+1, path, err)
		}
		// #nosec G304 -- docFile is a single-document split inside the temp dir
		out, err := os.ReadFile(docFile)
		if err != nil {
			return err
		}
		if hadSeparator && !isDocSeparator(firstLine(string(out))) {
			out = append([]byte("---\n"), out...)
		}
		docs[i] = string(out)
	}

	// #nosec G306 -- bundle manifest file inside a controlled scratch dir
	if err := os.WriteFile(path, []byte(strings.Join(docs, "\n")), 0o600); err != nil {
		return err
	}
	return nil
}

func runSops(ctx context.Context, path string, sopsArgs []string, encrypt bool) error {
	args := append([]string{"--config", "/dev/null"}, sopsArgs...)
	if encrypt {
		args = append(args, "--encrypted-regex", "^(data|stringData)$", "-e")
	} else {
		args = append(args, "-d")
	}
	args = append(args, "-i", path)
	return runSopsArgs(ctx, args)
}

func runSopsArgs(ctx context.Context, args []string) error {
	// #nosec G204 -- sops args are assembled from validated bundle config
	if _, err := sys.Runner.Run(ctx, "sops", args...); err != nil {
		return err
	}
	return nil
}

// fileIsSopsEncrypted reports whether the file carries SOPS encryption
// metadata, parsed from `sops filestatus` JSON output.
func fileIsSopsEncrypted(ctx context.Context, path string) (bool, error) {
	out, err := sys.Runner.Run(ctx, "sops", "filestatus", path)
	if err != nil {
		return false, fmt.Errorf("sops filestatus %s failed: %w", path, err)
	}
	var res struct {
		Encrypted bool `json:"encrypted"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return false, fmt.Errorf("failed to parse sops filestatus output for %s: %w", path, err)
	}
	return res.Encrypted, nil
}

// docKind returns the kind of a single YAML document, or "" for documents
// that are not k8s objects (e.g. comments or empty docs).
func docKind(raw string) (string, error) {
	var doc struct {
		Kind string `yaml:"kind"`
	}
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return "", err
	}
	return doc.Kind, nil
}

// splitYAMLDocs splits raw YAML into documents. Each "---" separator starts a
// new document and is preserved inside it, so joining the returned docs with
// "\n" losslessly reconstructs the original layout.
func splitYAMLDocs(raw []byte) []string {
	if strings.TrimSpace(string(raw)) == "" {
		return nil
	}
	var docs []string
	var cur []string
	for _, line := range strings.Split(string(raw), "\n") {
		if isDocSeparator(line) && len(cur) > 0 {
			docs = append(docs, strings.Join(cur, "\n"))
			cur = nil
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		docs = append(docs, strings.Join(cur, "\n"))
	}
	return docs
}

// firstLine returns the first line of s without its newline.
func firstLine(s string) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return s[:idx]
	}
	return s
}

// isDocSeparator reports whether the line is a YAML document start marker.
func isDocSeparator(line string) bool {
	if !strings.HasPrefix(line, "---") {
		return false
	}
	return len(line) == 3 || line[3] == ' ' || line[3] == '\t'
}

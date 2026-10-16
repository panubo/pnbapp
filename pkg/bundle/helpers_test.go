package bundle

import (
	"errors"
	"os"
	"testing"
)

// writeFile writes content to path for test fixture setup.
func writeFile(path, content string) error {
	// #nosec G306 -- test fixture file inside t.TempDir
	return os.WriteFile(path, []byte(content), 0o600)
}

// readFile reads a test fixture; path is always under t.TempDir.
func readFile(t *testing.T, path string) (string, error) {
	t.Helper()
	// #nosec G304 -- test fixture path under t.TempDir
	data, err := os.ReadFile(path)
	return string(data), err
}

// stubLookPath overrides tool discovery for the duration of the test.
// present lists the tool names that should be found on PATH.
func stubLookPath(t *testing.T, present ...string) {
	t.Helper()
	orig := lookPath
	lookPath = func(name string) (string, error) {
		for _, p := range present {
			if name == p {
				return "/usr/bin/" + name, nil
			}
		}
		return "", errors.New("not found")
	}
	t.Cleanup(func() { lookPath = orig })
}

package bundle

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/panubo/pnbapp/pkg/sys"
)

// lookPath is a package-level variable so tests can stub tool discovery
// (the PATH on a dev machine is otherwise test-fragile).
var lookPath = exec.LookPath

// ListTags lists the tags of an OCI repository using oras. The default text
// output is one tag per line (unsorted); callers compute what they need from
// the full list (see LatestTag).
func ListTags(ctx context.Context, repo string) ([]string, error) {
	out, err := sys.Runner.Run(ctx, "oras", "repo", "tags", repo)
	if err != nil {
		return nil, fmt.Errorf("oras repo tags %s failed: %w", repo, err)
	}
	return splitLines(out), nil
}

// LatestTag returns the highest integer-only tag in the repository, or 0 when
// no integer tags exist (the repository is empty of bundle pushes).
func LatestTag(ctx context.Context, repo string) (int, error) {
	tags, err := ListTags(ctx, repo)
	if err != nil {
		return 0, err
	}
	latest := 0
	for _, tag := range tags {
		n, err := strconv.Atoi(tag)
		if err != nil || n < 0 {
			continue
		}
		if n > latest {
			latest = n
		}
	}
	return latest, nil
}

// ArtifactType is the OCI artifact type recorded for pnbapp bundles.
const ArtifactType = "application/vnd.panubo.pnbapp.bundle"

// Push pushes the scratch directory (containing the manifests/) to the
// repository under the given tag using oras. oras runs with scratchDir as its
// working directory and pushes "." so the pushed content paths stay relative
// (oras rejects absolute paths by default).
func Push(ctx context.Context, repo string, tag int, scratchDir string) error {
	ref := fmt.Sprintf("%s:%d", repo, tag)
	// #nosec G204 -- repo and path are controlled by validated config and a fresh temp dir
	if _, err := sys.Runner.RunIn(
		ctx,
		scratchDir,
		"oras",
		"push",
		"--image-spec",
		"v1.0",
		"--artifact-type="+ArtifactType,
		ref,
		".",
	); err != nil {
		return fmt.Errorf("oras push %s failed: %w", ref, err)
	}
	return nil
}

// Pull downloads the repository tag into the scratch directory using oras.
func Pull(ctx context.Context, repo string, tag int, scratchDir string) error {
	ref := fmt.Sprintf("%s:%d", repo, tag)
	// #nosec G204 -- repo is validated config, path is a fresh temp dir
	if _, err := sys.Runner.Run(
		ctx,
		"oras",
		"pull",
		ref,
		"-o",
		scratchDir,
	); err != nil {
		return fmt.Errorf("oras pull %s failed: %w", ref, err)
	}
	return nil
}

func splitLines(out []byte) []string {
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// TagToolingAvailable reports whether oras (used to list repository tags)
// is on PATH.
func TagToolingAvailable() bool {
	_, err := lookPath("oras")
	return err == nil
}

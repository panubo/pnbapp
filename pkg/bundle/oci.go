package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/panubo/pnbapp/pkg/sys"
)

// lookPath is a package-level variable so tests can stub tool discovery
// (the PATH on a dev machine is otherwise test-fragile).
var lookPath = exec.LookPath

// ListTags lists the tags of an OCI repository, preferring `crane` and falling
// back to `skopeo` when crane is not available. Skopeo's JSON output is parsed
// natively; no external JSON tooling is required.
func ListTags(ctx context.Context, repo string) ([]string, error) {
	if _, err := lookPath("crane"); err == nil {
		out, err := sys.Runner.Run(ctx, "crane", "ls", repo)
		if err != nil {
			return nil, fmt.Errorf("crane ls %s failed: %w", repo, err)
		}
		return splitLines(out), nil
	}

	if _, err := lookPath("skopeo"); err == nil {
		out, err := sys.Runner.Run(ctx, "skopeo", "list-tags", "--json", "docker://"+repo)
		if err != nil {
			return nil, fmt.Errorf("skopeo list-tags %s failed: %w", repo, err)
		}
		var res struct {
			Tags []string `json:"Tags"`
		}
		if err := json.Unmarshal(out, &res); err != nil {
			return nil, fmt.Errorf("failed to parse skopeo list-tags output: %w", err)
		}
		return res.Tags, nil
	}

	return nil, errors.New(
		"neither crane nor skopeo found on PATH; " +
			"install crane or skopeo to use bundle tag listing",
	)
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

// TagToolingAvailable reports whether at least one tag-listing tool
// (crane or skopeo) is on PATH.
func TagToolingAvailable() bool {
	if _, err := lookPath("crane"); err == nil {
		return true
	}
	_, err := lookPath("skopeo")
	return err == nil
}

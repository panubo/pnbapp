#!/usr/bin/env bash
set -euo pipefail

# Generate portable shell completions for the pnbapp CLI.
#
# Executed as a GoReleaser before-hook (see .goreleaser.yaml). The completions
# are packaged statically in the release archives and installed by the Homebrew
# cask: we cannot use homebrew_casks.generate_completions_from_executable
# because the released binary is not code-signed, so macOS quarantines it
# during install and running it to generate completions fails.
#
# The generator is built for the host platform only; the generated dynamic
# completion calls `pnbapp` from $PATH (not this temporary artifact).
#
# Usage: scripts/generate-completions.sh

cd "$(dirname "$0")/.."

generator="pnbapp-gen"
outdir="completions"

cleanup() {
	rm -f "$generator"
}
trap cleanup EXIT

mkdir -p "$outdir"
go build -o "$generator" .

for shell in bash zsh fish; do
	./"$generator" completion "$shell" -c \
		| sed "s|[^ ]*/${generator}|pnbapp|g" \
		> "$outdir/pnbapp.$shell"
done

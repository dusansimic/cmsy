#!/bin/sh
# Prints the image of the last published release, or nothing if there is no
# release. It needs gh. GITHUB_REPOSITORY is the repository.
set -eu
repo=${GITHUB_REPOSITORY:-dusansimic/cmsy}
errors=$(mktemp)
trap 'rm -f "$errors"' EXIT

# The latest release that is not a pre-release. Without one, GitHub answers 404.
if ! tag=$(gh api "repos/$repo/releases/latest" --jq .tag_name 2>"$errors"); then
	grep -q 'HTTP 404' "$errors" || { cat "$errors" >&2; exit 1; }
	tag=$(gh api "repos/$repo/releases" --jq '[.[] | select(.draft | not)][0].tag_name // ""')
fi
[ -z "$tag" ] || echo "ghcr.io/$repo:${tag#v}"

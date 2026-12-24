#!/bin/sh
# Makes the GitHub release of TAG with the files given as arguments. The notes
# are made from the pull requests since PREVIOUS_TAG. A published release is not
# changed. The release is not "latest" if a newer one is. It needs gh.
# GITHUB_REPOSITORY is the repository.
#   TAG, VERSION          of the release
#   PRERELEASE, LATEST    true or false
#   PREVIOUS_TAG          optional
#   IMAGE_DIGEST          optional: the digest of the image of the version
#   DRY_RUN=true          only print the command
set -eu
# shellcheck source=scripts/release-newer.sh
. "$(dirname "$0")/release-newer.sh"
: "${TAG:?set TAG}" "${VERSION:?set VERSION}" "${PRERELEASE:?set PRERELEASE}" "${LATEST:?set LATEST}"
[ "$#" -gt 0 ] || { echo "Give the files of the release." >&2; exit 2; }
for file in "$@"; do
	[ -f "$file" ] || { echo "There is no file $file." >&2; exit 1; }
done

errors=$(mktemp)
trap 'rm -f "$errors"' EXIT
if [ "$LATEST" = true ] && [ "${DRY_RUN:-false}" != true ]; then
	repo=${GITHUB_REPOSITORY:-dusansimic/cmsy}
	if current=$(gh api "repos/$repo/releases/latest" --jq .tag_name 2>"$errors"); then
		if newer "${current#v}" "$VERSION"; then
			LATEST=false
		fi
	else
		# There is no release yet.
		grep -q 'HTTP 404' "$errors" || { cat "$errors" >&2; exit 1; }
	fi
fi

image=ghcr.io/dusansimic/cmsy:$VERSION
notes="Image: \`$image${IMAGE_DIGEST:+@$IMAGE_DIGEST}\`

To check the source of a file: \`gh attestation verify FILE --repo dusansimic/cmsy\`"

set -- --verify-tag --title "cmsy $VERSION" --notes "$notes" --generate-notes \
	--latest="$LATEST" --prerelease="$PRERELEASE" "$@"
[ -z "${PREVIOUS_TAG:-}" ] || set -- --notes-start-tag "$PREVIOUS_TAG" "$@"

if [ "${DRY_RUN:-false}" = true ]; then
	echo "Dry run: would run gh release create $TAG $*"
	exit 0
fi

if draft=$(gh release view "$TAG" --json isDraft --jq .isDraft 2>"$errors"); then
	if [ "$draft" != true ]; then
		echo "The release $TAG exists. It is not changed."
		exit 0
	fi
	# A run that stopped before the end leaves a draft.
	gh release delete "$TAG" --yes
else
	grep -q 'release not found' "$errors" || { cat "$errors" >&2; exit 1; }
fi
gh release create "$TAG" "$@"

#!/bin/sh
# Gives the images of a release, one for each CPU type, one manifest with the
# public tags. A version that exists is never changed, and a moving tag moves
# only to a newer version.
#   IMAGE     the name without a tag, for example ghcr.io/dusansimic/cmsy
#   TAGS      the version first, then the moving tags, for example "1.2.3 1.2"
#   REVISION  the commit of the release
#   arguments: the digest of each image
# It prints digest=..., the digest of the version, attest=true if that manifest
# has exactly the given images, and tags=..., the tags that point to it.
set -eu
# shellcheck source=scripts/release-newer.sh
. "$(dirname "$0")/release-newer.sh"
: "${IMAGE:?set IMAGE}" "${TAGS:?set TAGS}" "${REVISION:?set REVISION}"
[ "$#" -gt 0 ] || { echo "Give the digests of the images." >&2; exit 2; }
version=${TAGS%% *}

errors=$(mktemp)
trap 'rm -f "$errors"' EXIT

digest_of() {
	docker buildx imagetools inspect "$1" --format '{{.Manifest.Digest}}'
}

wanted=$(printf '%s\n' "$@" | sort)
attest=true
if raw=$(docker buildx imagetools inspect "$IMAGE:$version" --raw 2>"$errors"); then
	echo "$IMAGE:$version exists. It is not changed." >&2
	[ "$(printf '%s' "$raw" | jq -r '.manifests[].digest' | sort)" = "$wanted" ] || attest=false
else
	# Only "not found" means that the version is free.
	grep -q ': not found' "$errors" || { cat "$errors" >&2; exit 1; }
	images=
	for digest in "$@"; do
		images="$images $IMAGE@$digest"
	done
	# The annotations are for the list of images. Each image has its labels.
	# shellcheck disable=SC2086 # one word for each image
	docker buildx imagetools create --tag "$IMAGE:$version" \
		--annotation "index:org.opencontainers.image.title=cmsy" \
		--annotation "index:org.opencontainers.image.description=Self-hosted multi-tenant headless CMS" \
		--annotation "index:org.opencontainers.image.source=https://github.com/dusansimic/cmsy" \
		--annotation "index:org.opencontainers.image.licenses=BSD-2-Clause" \
		--annotation "index:org.opencontainers.image.version=$version" \
		--annotation "index:org.opencontainers.image.revision=$REVISION" \
		$images >&2
fi

digest=$(digest_of "$IMAGE:$version")
# The moving tags point to the same manifest as the version.
tags=$version
for tag in ${TAGS#"$version"}; do
	if current=$(docker buildx imagetools inspect "$IMAGE:$tag" --raw 2>"$errors"); then
		current=$(printf '%s' "$current" | jq -r '.annotations["org.opencontainers.image.version"] // ""')
		if newer "$current" "$version"; then
			echo "The tag $tag has the newer version $current. It is not changed." >&2
			continue
		fi
	else
		grep -q ': not found' "$errors" || { cat "$errors" >&2; exit 1; }
	fi
	docker buildx imagetools create --tag "$IMAGE:$tag" "$IMAGE@$digest" >&2
	if [ "$(digest_of "$IMAGE:$tag")" != "$digest" ]; then
		echo "The tag $tag does not point to the version $version." >&2
		exit 1
	fi
	tags="$tags $tag"
done

echo "digest=$digest"
echo "attest=$attest"
echo "tags=$tags"

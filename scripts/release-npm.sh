#!/bin/sh
# Publishes the package TARBALL to npm with the dist-tag NPM_TAG. A version that
# exists is not changed. If a newer version has the dist-tag "latest", a version
# gets release-X.Y in its place. In GitHub Actions, pnpm uses trusted publishing: there
# is no token.
#   DRY_RUN=true  publish nothing
set -eu
# shellcheck source=scripts/release-newer.sh
. "$(dirname "$0")/release-newer.sh"
: "${TARBALL:?set TARBALL}" "${NPM_TAG:?set NPM_TAG}"
[ -f "$TARBALL" ] || { echo "There is no file $TARBALL." >&2; exit 1; }
# pnpm needs a path, not only a name.
case $TARBALL in
/* | ./*) ;;
*) TARBALL=./$TARBALL ;;
esac

manifest=$(tar -xOzf "$TARBALL" package/package.json)
name=$(printf '%s' "$manifest" | jq -r .name)
version=$(printf '%s' "$manifest" | jq -r .version)
registry=${NPM_REGISTRY:-https://registry.npmjs.org}

encoded=$(printf '%s' "$name" | sed 's|/|%2f|')
body=$(mktemp)
trap 'rm -f "$body"' EXIT
# Writes the answer of the registry to $body, and prints the status.
get() {
	curl --silent --show-error --retry 3 --output "$body" --write-out '%{http_code}' "$registry/$1"
}

status=$(get "$encoded/$version")
case $status in
200)
	echo "$name@$version exists on npm. It is not changed."
	exit 0
	;;
404) ;;
*)
	echo "npm answered $status for $name@$version." >&2
	exit 1
	;;
esac

if [ "$NPM_TAG" = latest ]; then
	status=$(get "-/package/$encoded/dist-tags")
	case $status in
	200) latest=$(jq -r '.latest // ""' "$body") ;;
	404) latest= ;;
	*)
		echo "npm answered $status for the dist-tags of $name." >&2
		exit 1
		;;
	esac
	if newer "$latest" "$version"; then
		NPM_TAG=release-${version%.*}
		echo "The dist-tag latest has the newer version $latest."
	fi
fi

if [ "${DRY_RUN:-false}" = true ]; then
	echo "Dry run: would publish $name@$version with the dist-tag $NPM_TAG."
	exit 0
fi
pnpm publish "$TARBALL" --access public --tag "$NPM_TAG" --provenance --no-git-checks --ignore-scripts
echo "Published $name@$version with the dist-tag $NPM_TAG."

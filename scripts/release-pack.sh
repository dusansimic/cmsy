#!/bin/sh
# Packs @cmsy/astro with the version VERSION into OUT, and checks the content.
# The version in the repository stays 0.0.0.
set -eu
: "${VERSION:?set VERSION, for example 1.2.3}"
root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "${OUT:-$root/dist/release}"
out=$(cd "${OUT:-$root/dist/release}" && pwd)
package=$root/packages/astro

saved=$(mktemp)
cp "$package/package.json" "$saved"
trap 'cp "$saved" "$package/package.json"; rm -f "$saved"' EXIT
trap 'exit 130' INT TERM

# pnpm writes the version only if it is a valid one.
(cd "$package" && pnpm version "$VERSION" --no-git-checks --no-git-tag-version --allow-same-version >/dev/null)
# No files of an older build.
rm -rf "$package/dist"
(cd "$package" && pnpm pack --pack-destination "$out" >/dev/null)

tarball=$out/cmsy-astro-$VERSION.tgz
[ -f "$tarball" ] || { echo "pnpm pack did not make $tarball" >&2; exit 1; }
list=$(tar -tzf "$tarball")
unexpected=$(printf '%s\n' "$list" | grep -v -E '^package/(dist/[^ ]+\.(js|d\.ts)|package\.json|README\.md|LICENSE)$' || true)
if [ -n "$unexpected" ]; then
	printf 'The package has files that it must not have:\n%s\n' "$unexpected" >&2
	exit 1
fi
for file in package.json README.md LICENSE dist/index.js dist/index.d.ts; do
	printf '%s\n' "$list" | grep -q -x "package/$file" || { echo "The package has no $file." >&2; exit 1; }
done
tar -xOzf "$tarball" package/package.json | grep -q -F "\"version\": \"$VERSION\"" ||
	{ echo "The package does not have the version $VERSION." >&2; exit 1; }
echo "$tarball"

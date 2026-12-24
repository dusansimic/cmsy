#!/bin/sh
# Checks the tag of a release and prints what the release publishes, as lines
# of key=value. The moving tags of a stable version are only candidates: the
# publish scripts move one only if no newer version is published.
#   TAG      the tag, for example v1.2.3 or v1.2.3-rc.1. It does not have to
#            exist.
#   COMMIT   optional: the commit of the release. It must be on MAIN_REF.
#   PUBLISH  "true": a commit that is not on MAIN_REF is an error.
set -eu

tag=${TAG:?set TAG, for example v1.2.3}
main=${MAIN_REF:-origin/main}
number='(0|[1-9][0-9]*)'
pattern="^v$number\\.$number\\.$number(-rc\\.$number)?\$"

# -z makes the whole text one line, so no newline can get through.
if ! printf '%s' "$tag" | grep -qzE "$pattern"; then
	echo "The tag must be like v1.2.3 or v1.2.3-rc.1." >&2
	exit 1
fi

if [ -n "${COMMIT:-}" ] && ! git merge-base --is-ancestor "$COMMIT" "$main"; then
	if [ "${PUBLISH:-false}" = true ]; then
		echo "The commit of the tag is not on $main." >&2
		exit 1
	fi
	echo "Warning: the commit is not on $main. A release would stop here." >&2
fi

version=${tag#v}
# All release tags, and this one.
tags=$({ git tag --list 'v*' && echo "$tag"; } | grep -E "$pattern" | sort -u)

# Sorts tags by version. "~" puts v1.2.3-rc.1 before v1.2.3.
by_version() {
	sed 's/-/~/' | sort -V | sed 's/~/-/'
}
major=${version%%.*}
rest=${version#*.}
minor=${rest%%.*}
latest=false
case $version in
*-*)
	prerelease=true
	image_tags=$version
	npm_tag=next
	previous=$(printf '%s\n' "$tags" | by_version | grep -B 1 -x -F "$tag" | grep -v -x -F "$tag" || true)
	;;
*)
	prerelease=false
	image_tags="$version $major.$minor"
	# Each 0.x version can break, so there is no tag "0".
	if [ "$major" != 0 ]; then
		image_tags="$image_tags $major"
	fi
	image_tags="$image_tags latest"
	npm_tag=latest
	latest=true
	previous=$(printf '%s\n' "$tags" | grep -v -- - | by_version | grep -B 1 -x -F "$tag" | grep -v -x -F "$tag" || true)
	;;
esac

cat <<END
tag=$tag
version=$version
prerelease=$prerelease
latest=$latest
image_tags=$image_tags
npm_tag=$npm_tag
previous_tag=$previous
END

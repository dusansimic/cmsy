#!/bin/sh
# Runs the tests of the picture programs inside the image CMSY_IMAGE, with the
# limits of the example compose file. The image has other versions of vips and
# of its libraries than the development tools.
set -eu
image="${CMSY_IMAGE:-cmsy:dev}"
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
# The user of the image must read the test programs.
chmod 755 "$dir"
for package in isolate media; do
	go test -c -trimpath -o "$dir/$package.test" "./internal/$package"
	docker run --rm --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges \
		--network none --env CMSY_TEST_IMAGE=1 --volume "$dir:/t:ro,z" \
		--entrypoint "/t/$package.test" "$image" -test.v -test.timeout 5m
done

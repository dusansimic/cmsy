#!/bin/sh
# Starts the image CMSY_IMAGE with Postgres and S3, and checks that it is ready
# and has the version VERSION. It removes its containers and volumes.
set -eu
: "${CMSY_IMAGE:?set CMSY_IMAGE}" "${VERSION:?set VERSION}"
cd "$(dirname "$0")/.."
export E2E_PORT="${E2E_PORT:-$((20000 + $$ % 10000))}"

compose() {
	docker compose --project-name "cmsy-smoke-$$" --file deploy/compose.e2e.yml "$@"
}
cleanup() {
	status=$?
	[ "$status" = 0 ] || compose logs --no-color >&2 || true
	compose down --volumes >/dev/null 2>&1 || true
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

compose up --detach --wait --wait-timeout 180
curl --fail --silent --show-error --output /dev/null "http://127.0.0.1:$E2E_PORT/readyz"
got=$(compose exec --no-TTY cmsy cmsy version)
if [ "$got" != "$VERSION" ]; then
	echo "The image has the version $got, not $VERSION." >&2
	exit 1
fi
echo "$CMSY_IMAGE is ready and has the version $got."

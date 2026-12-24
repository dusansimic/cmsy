#!/bin/sh
# Runs the integration tests: all of them, or one of the parts that CI runs at
# the same time.
#
# The parts of internal/server are complete: "server-other" runs each test that
# "server-media" and "server-api" do not run, so also each new test. "packages"
# has all other packages.
#
# "models" runs only the tests with random steps. The nightly run does them more
# often, with MODEL_SEEDS.
set -eu

server=./internal/server
media='^Test(Media|Block)'
api='^Test(API|Webhook|Status)'

# The tests of internal/server take about 9 minutes on two cores, more than the
# default limit of go test leaves room for.
run() { exec sh scripts/go-test.sh -tags integration -count=1 -timeout 15m "$@"; }

case "${1:-all}" in
all) run ./... ;;
server-media) run -run "$media" "$server" ;;
server-api) run -run "$api" "$server" ;;
server-other) run -skip "$media|$api" "$server" ;;
packages)
  list=$(go list -tags integration ./... | grep -v '/internal/server$')
  # The names of packages have no spaces.
  # shellcheck disable=SC2086
  run $list
  ;;
models) run -run Model "$server" ;;
*)
  echo "unknown part: $1" >&2
  exit 1
  ;;
esac

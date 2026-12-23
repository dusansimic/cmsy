#!/bin/sh
# Runs each Go fuzz test for FUZZ_TIME (by default 5 minutes), one after the
# other. A local run leaves two CPU cores free. CI uses all cores.
#
# "go-fuzz.sh list" only prints the tests as a JSON list. CI makes one job for
# each of them. A job sets FUZZ_PACKAGE and FUZZ_NAME to run one test.
set -eu

time=${FUZZ_TIME:-5m}
if [ -z "${CI:-}" ]; then
  cores=$(nproc 2>/dev/null || sysctl -n hw.ncpu)
  GOMAXPROCS=$((cores > 3 ? cores - 2 : 1))
  export GOMAXPROCS
fi

run() {
  echo "fuzz $1 $2 for $time"
  go test -run '^$' -fuzz "^$2\$" -fuzztime "$time" "$1"
}

if [ -n "${FUZZ_NAME:-}" ]; then
  run "${FUZZ_PACKAGE:?}" "$FUZZ_NAME"
  exit
fi

separator=
[ "${1:-}" != list ] || printf '['
packages=$(go list ./...)
for package in $packages; do
  list=$(go test -list '^Fuzz' "$package")
  for name in $(printf '%s\n' "$list" | grep '^Fuzz' || true); do
    if [ "${1:-}" = list ]; then
      printf '%s{"package":"%s","name":"%s"}' "$separator" "$package" "$name"
      separator=,
    else
      run "$package" "$name"
    fi
  done
done
[ "${1:-}" != list ] || printf ']\n'

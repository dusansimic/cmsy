#!/bin/sh
# Runs each Go fuzz test for FUZZ_TIME (by default 5 minutes), one after the
# other. A local run leaves two CPU cores free. CI uses all cores.
set -eu

time=${FUZZ_TIME:-5m}
if [ -z "${CI:-}" ]; then
  cores=$(nproc 2>/dev/null || sysctl -n hw.ncpu)
  GOMAXPROCS=$((cores > 3 ? cores - 2 : 1))
  export GOMAXPROCS
fi

packages=$(go list ./...)
for package in $packages; do
  list=$(go test -list '^Fuzz' "$package")
  for name in $(printf '%s\n' "$list" | grep '^Fuzz' || true); do
    echo "fuzz $package $name for $time"
    go test -run '^$' -fuzz "^$name\$" -fuzztime "$time" "$package"
  done
done

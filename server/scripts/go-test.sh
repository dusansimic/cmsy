#!/bin/sh
# Runs "go test -race" with the arguments. A local run leaves two CPU cores
# free: half of the other cores run test packages, each with two threads.
# CI uses all cores.
set -eu

if [ -n "${CI:-}" ]; then
  exec go test -race "$@"
fi

cores=$(nproc 2>/dev/null || sysctl -n hw.ncpu)
jobs=$(((cores - 2) / 2))
if [ "$jobs" -lt 1 ]; then jobs=1; fi
GOMAXPROCS=2 exec go test -race -p "$jobs" "$@"

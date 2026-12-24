#!/bin/sh
# Runs the load test cmd/loadtest. It needs Linux, Docker and 6 or more CPUs.
#
# Two CPUs stay free, two CPUs run the load program and the containers get all
# others. The two threads of one core stay together.
#
# Without CMSY_IMAGE it builds the image cmsy:dev first. The arguments go to the
# program, see "go run ./cmd/loadtest -h".
set -eu

cpus=$(lscpu -p=CPU,CORE | grep -v '^#' | sort -t , -k 2n -k 1n | cut -d , -f 1)
count=$(echo "$cpus" | wc -l)
if [ "$count" -lt 6 ]; then
  echo "The load test needs 6 CPUs or more." >&2
  exit 1
fi
server=$(echo "$cpus" | head -n $((count - 4)) | paste -s -d ,)
load=$(echo "$cpus" | tail -n 4 | head -n 2 | paste -s -d ,)

if [ -z "${CMSY_IMAGE:-}" ]; then
  mise run image
fi
# The build also leaves the free CPUs alone.
taskset -c "$server" go build -o bin/loadtest ./cmd/loadtest
echo "CPUs: containers $server, load program $load"
exec taskset -c "$load" bin/loadtest -server-cpus "$server" "$@"

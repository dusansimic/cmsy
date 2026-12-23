#!/bin/sh
# Runs Vitest with the arguments, in a network that has only localhost.
#
# Chromium stops requests with ERR_NETWORK_CHANGED when a network interface of
# the computer changes, also requests to localhost. A Docker container that
# starts or stops makes such a change. Then some test files fail to load. No
# Chromium setting turns this off.
set -eu

# Linux only. Some systems do not let a user make a network namespace.
private() {
  unshare --map-current-user --keep-caps --net sh -c 'ip link set lo up && exec "$@"' sh "$@"
}

if private true 2>/dev/null; then
  private vitest run "$@"
else
  echo "No private network. A network change on this computer can make test files fail." >&2
  exec vitest run "$@"
fi

# For ". scripts/release-newer.sh". "newer A B" is true if the version A is newer
# than B. A public pointer to a release (an image tag, an npm dist-tag, the
# latest release) moves only forward. The scripts compare with what is published,
# so a release that failed does not count.
# shellcheck shell=sh

newer() {
	# "~" puts 1.2.3-rc.1 before 1.2.3.
	[ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sed 's/-/~/' | sort -V | tail -n 1)" = "$(printf '%s' "$1" | sed 's/-/~/')" ]
}

#!/bin/sh
# Backs up the installation of the compose file in this folder: the database
# first, then the files.
#
#   ./backup.sh [folder]     the default folder is ./backups
#
# Each run makes a new folder with the date in its name. A file that the last
# backup has is a hard link to it, so only new files are copied and use space.
# files.sha256 has a checksum of each file, for restore.sh.
set -eu
umask 077
# The same order in all sorted lists.
export LC_ALL=C

work=
fail() {
  # With a full disk, the command fails for no other reason. Say that one.
  if [ -d "$work" ] && ! dd if=/dev/zero of="$work/space.tmp" bs=1024 count=1024 2>/dev/null; then
    set -- "the disk of $target is full"
  fi
  echo "backup: $*" >&2
  exit 1
}

[ $# -le 1 ] || fail "usage: ./backup.sh [folder]"
here=$(cd "$(dirname "$0")" && pwd)
target=${1:-$here/backups}
mkdir -p "$target"
target=$(cd "$target" && pwd)
cd "$here"

name=$(date -u +%Y%m%dT%H%M%SZ)
# The work has another name, so a backup that stopped never looks complete.
work=$target/$name.partial
[ ! -e "$target/$name" ] || fail "the folder $target/$name exists already"
mkdir "$work" || fail "cannot make the folder $work"
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM

# The files of the bucket as "size ./path". VersityGW keeps unfinished uploads
# in .sgwtmp.
list_files() {
  # shellcheck disable=SC2016 # the variable is in the container
  docker compose exec -T s3 sh -c 'cd "/data/$CMSY_BUCKET" &&
    find . -name .sgwtmp -prune -o -type f -exec stat -c "%s %n" {} +' >"$work/list.tmp" ||
    fail "cannot list the files. Is the service s3 running, and did cmsy start at least one time?"
  sort "$work/list.tmp" >"$1"
  rm "$work/list.tmp"
}

# The database. Only a superuser reads all rows, because of row-level security.
# The connection is inside the container, so it needs no password.
docker compose exec -T postgres pg_dumpall -U postgres --roles-only --no-role-passwords >"$work/roles.sql" ||
  fail "cannot save the roles. Is the service postgres running?"
docker compose exec -T postgres pg_dump -U postgres --format=custom cmsy >"$work/database.dump" ||
  fail "cannot save the database"

# The files, after the database. A stored file never changes, and cmsy removes
# one that the database had only 7 days later.
mkdir "$work/files"
list_files "$work/before.list"

previous=
for folder in "$target"/????????T??????Z; do
  [ -f "$folder/files.sha256" ] && previous=$folder
done
: >"$work/linked.list"
: >"$work/files.sha256"
if [ -n "$previous" ]; then
  # Files that the last backup has with the same size.
  (cd "$previous/files" && find . -type f -exec stat -c '%s %n' {} +) >"$work/old.tmp"
  sort "$work/old.tmp" >"$work/old.list"
  comm -12 "$work/old.list" "$work/before.list" >"$work/linked.list"
  cut -d ' ' -f 2- "$work/linked.list" >"$work/linked.names"
  if [ -s "$work/linked.names" ]; then
    # One command for many files. A disk without hard links gets a copy.
    tr '\n' '\0' <"$work/linked.names" >"$work/linked.tmp"
    (cd "$previous/files" && xargs -0 cp --parents --link -t "$work/files" <"$work/linked.tmp" 2>/dev/null) || {
      rm -rf "$work/files"
      mkdir "$work/files"
      (cd "$previous/files" && xargs -0 cp --parents -t "$work/files" <"$work/linked.tmp") ||
        fail "cannot copy the files of the last backup"
    }
    # A linked file keeps its line from the last backup. So restore.sh also
    # finds a file that got damaged after that backup. A line of sha256sum is
    # the checksum, two spaces and the name.
    awk 'NR == FNR { linked[$0]; next } substr($0, 67) in linked' \
      "$work/linked.names" "$previous/files.sha256" >"$work/files.sha256"
  fi
fi

sort "$work/linked.list" | comm -23 "$work/before.list" - | cut -d ' ' -f 2- >"$work/new.list"
if [ -s "$work/new.list" ]; then
  # An error of tar is not the end here: the check below finds what is missing.
  # shellcheck disable=SC2016 # the variable is in the container
  docker compose exec -T s3 sh -c 'tar -C "/data/$CMSY_BUCKET" -cf - -T -' <"$work/new.list" |
    tar -C "$work/files" -xf - || true
fi

# Check the copy. A file can go away while the backup runs, for example of an
# upload that cmsy refused. It was never in the database.
list_files "$work/after.list"
(cd "$work/files" && find . -type f -exec stat -c '%s %n' {} +) >"$work/copied.tmp"
sort "$work/copied.tmp" >"$work/files.list"
missing=$(comm -12 "$work/before.list" "$work/after.list" | comm -23 - "$work/files.list" | wc -l)
[ "$missing" -eq 0 ] || fail "$((missing)) files are not copied completely"

# The checksums of the files that are not links.
cut -c 67- "$work/files.sha256" | sort >"$work/known.names"
cut -d ' ' -f 2- "$work/files.list" | sort | comm -23 - "$work/known.names" | tr '\n' '\0' >"$work/hash.tmp"
(cd "$work/files" && xargs -0 -r sha256sum <"$work/hash.tmp") >>"$work/files.sha256" ||
  fail "cannot make the checksums of the files"
[ "$(wc -l <"$work/files.sha256")" -eq "$(wc -l <"$work/files.list")" ] ||
  fail "not each file has a checksum"
rm -f "$work"/*.tmp "$work"/*.names "$work/before.list" "$work/after.list" \
  "$work/old.list" "$work/linked.list" "$work/new.list"

(cd "$work" && sha256sum roles.sql database.dump files.list files.sha256 >SHA256SUMS) ||
  fail "cannot make the checksums"
sync
mv "$work" "$target/$name"
trap - EXIT

echo "backup: done: $target/$name"
cat >&2 <<'END'

IMPORTANT: CMSY_SECRET_KEY is NOT in this backup.
Without it, the login provider secrets and the webhook secrets are lost.
Keep a copy of the file .env in another safe place, for example in a password
manager.
END

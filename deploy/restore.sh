#!/bin/sh
# Restores a backup of backup.sh into the installation of the compose file in
# this folder.
#
#   ./restore.sh [--overwrite] <folder of one backup>
#
# It needs the file .env with the same CMSY_SECRET_KEY as before. An
# installation that has data needs --overwrite: the backup replaces its
# database.
set -eu
umask 077
export LC_ALL=C

fail() {
  echo "restore: $*" >&2
  exit 1
}

overwrite=false
if [ "${1:-}" = --overwrite ]; then
  overwrite=true
  shift
fi
[ $# -eq 1 ] || fail "usage: ./restore.sh [--overwrite] <folder of one backup>"
[ -d "$1" ] || fail "$1 is not a folder"
backup=$(cd "$1" && pwd)
cd "$(dirname "$0")"

# Two restores at the same time would mix their databases. The lock ends with the
# script and its commands, also after a crash.
exec 9<.
flock -n 9 || fail "another restore runs in this folder"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM

# Another folder can have the same project name, for example a copy for a test.
# Its commands reach the containers and the data of the first folder.
docker compose ps --all --quiet >"$work/containers" || fail "cannot ask Docker Compose"
while read -r id; do
  folder=$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project.working_dir"}}' "$id")
  [ "$folder" -ef . ] && continue
  [ -d "$folder" ] || fail "the containers of this project started in a folder that does not exist:
  $folder
If you moved the installation, run 'docker compose down' and start the restore
again."
  fail "the containers of this project belong to another folder:
  $folder
This folder must not change them. To test a restore on this server, set
COMPOSE_PROJECT_NAME and CMSY_PORT in the .env of this folder. See
docs/backup.md."
done <"$work/containers"

# Check the backup before a change.
case $backup in
*.partial) fail "this backup is not complete" ;;
esac
for file in SHA256SUMS roles.sql database.dump files.list files.sha256; do
  [ -f "$backup/$file" ] || fail "$backup is not a backup: $file is missing"
done
[ -d "$backup/files" ] || fail "$backup is not a backup: the folder files is missing"
echo "restore: check the backup"
(cd "$backup" && sha256sum --quiet -c SHA256SUMS) || fail "the backup is damaged"
(cd "$backup/files" && find . -type f -exec stat -c '%s %n' {} +) >"$work/found.tmp"
sort "$work/found.tmp" >"$work/found.list"
[ -z "$(comm -23 "$backup/files.list" "$work/found.list")" ] ||
  fail "the backup is damaged: some files are missing or have the wrong size"
# sha256sum refuses an empty list.
if [ -s "$backup/files.list" ]; then
  (cd "$backup/files" && sha256sum --quiet -c ../files.sha256) ||
    fail "the backup is damaged: some files have other content"
fi

docker compose up --detach --wait postgres s3

psql_do() {
  docker compose exec -T postgres psql -X -q -U postgres -v ON_ERROR_STOP=1 "$@"
}
list_bucket() {
  # shellcheck disable=SC2016 # the variable is in the container
  docker compose exec -T s3 sh -c 'mkdir -p "/data/$CMSY_BUCKET" && cd "/data/$CMSY_BUCKET" &&
    find . -name .sgwtmp -prune -o -type f -exec stat -c "%s %n" {} +' >"$work/bucket.tmp" ||
    fail "cannot list the files of s3"
  sort "$work/bucket.tmp" >"$work/bucket.list"
}

docker compose exec -T postgres pg_restore --list <"$backup/database.dump" >/dev/null ||
  fail "Postgres cannot read the database of the backup"

# Is there data that the restore would replace?
exists=$(psql_do -d postgres -At -c "SELECT count(*) FROM pg_database WHERE datname = 'cmsy'")
data=f
if [ "$exists" = 1 ]; then
  migrated=$(psql_do -d cmsy -At -c "SELECT to_regclass('platform.users') IS NOT NULL")
  if [ "$migrated" = t ]; then
    data=$(psql_do -d cmsy -At -c \
      "SELECT EXISTS (SELECT FROM platform.users) OR EXISTS (SELECT FROM platform.tenants)")
  fi
fi
list_bucket
if [ "$overwrite" = false ] && { [ "$data" = t ] || [ -s "$work/bucket.list" ]; }; then
  fail "this installation has data. To replace it with the backup, run: ./restore.sh --overwrite $backup"
fi

docker compose stop cmsy

# The roles first: without them the database loses its grants and its row-level
# security policies. A role that exists already stays.
echo "restore: roles"
docker compose exec -T postgres psql -X -q -U postgres -d postgres \
  <"$backup/roles.sql" >/dev/null 2>"$work/roles.log" || fail "cannot restore the roles"
if grep 'ERROR:' "$work/roles.log" | grep -v 'already exists' >&2; then
  fail "cannot restore the roles"
fi

# Into a new database, so an error leaves the current one as it is.
echo "restore: database"
psql_do -d postgres -c "SET client_min_messages = warning" -c "DROP DATABASE IF EXISTS cmsy_restore WITH (FORCE)" -c "CREATE DATABASE cmsy_restore" \
  -c "GRANT CREATE ON DATABASE cmsy_restore TO cmsy"
docker compose exec -T postgres pg_restore -U postgres --exit-on-error -d cmsy_restore <"$backup/database.dump" ||
  fail "cannot restore the database. The current database did not change."
# The websites that use /sync must load all entries again. Else they can keep
# entries that the backup does not have. Sessions and one-time links that ended
# after the backup must not work again.
psql_do -d cmsy_restore <<'SQL'
DO $$
DECLARE s text;
BEGIN
  FOR s IN SELECT schemaname FROM pg_tables WHERE tablename = 'change_counter' LOOP
    EXECUTE format('UPDATE %I.change_counter SET feed_id = uuidv4()', s);
  END LOOP;
END
$$;
DELETE FROM platform.sessions;
DELETE FROM platform.login_attempts;
DELETE FROM platform.invites;
SQL

# Files that are not there yet. Nothing is deleted.
echo "restore: files"
comm -23 "$backup/files.list" "$work/bucket.list" | cut -d ' ' -f 2- >"$work/new.list"
if [ -s "$work/new.list" ]; then
  # shellcheck disable=SC2016 # the variable is in the container
  tar -C "$backup/files" -cf - -T "$work/new.list" |
    docker compose exec -T s3 sh -c 'tar -C "/data/$CMSY_BUCKET" -xof -' ||
    fail "cannot copy the files. The current database did not change."
fi
list_bucket
[ -z "$(comm -23 "$backup/files.list" "$work/bucket.list")" ] ||
  fail "not all files are copied. The current database did not change."

psql_do -d postgres -c "SET client_min_messages = warning" -c "DROP DATABASE IF EXISTS cmsy WITH (FORCE)" -c "ALTER DATABASE cmsy_restore RENAME TO cmsy"

cat <<'END'
restore: done. Now start cmsy:

  docker compose up --detach --wait

All users must log in again. Invite links and password links from before are
not valid. Users, API tokens and webhooks are as they were at the time of the
backup: remove again what you removed after it.

With another CMSY_SECRET_KEY than at the time of the backup, cmsy cannot read
the secrets of login providers and webhooks. See "The secret key" in
docs/self-hosting.md.
END

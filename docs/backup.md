# Backup and restore

An installation has its data in three places:

| What                        | Where                                 | In the backup of `backup.sh` |
| --------------------------- | ------------------------------------- | ---------------------------- |
| Content, users and settings | Postgres                              | yes                          |
| The roles of the database   | the Postgres server, not the database | yes                          |
| Files (media)               | S3                                    | yes                          |
| `CMSY_SECRET_KEY`           | `.env`                                | **no**                       |

**Keep a copy of `.env` in another safe place**, for example in a password
manager. Without `CMSY_SECRET_KEY`, the secrets of login providers and webhooks
are lost. See [The secret key](self-hosting.md#the-secret-key).

The backup is not encrypted. It contains all content and files, the password
hashes and the encrypted secrets. Protect it.

## With the example setup

Run the commands in the folder of the compose file.

### Back up

```sh
./backup.sh
```

This makes a folder `backups/<date and time>`. To use another place:

```sh
./backup.sh /mnt/backups/cmsy
```

- cmsy can run during the backup.
- A file that the last backup has is a hard link to it. The next backups use
  space only for new files. You can delete an old backup folder.
- A backup that failed ends with an error and leaves no complete folder.
- `files.sha256` has a checksum of each file. `restore.sh` checks all of them
  before it changes something.
- The script needs Linux with Docker Compose.

To check the files of a backup without a restore, run this. No output means
that all files are correct.

```sh
(cd backups/20260101T031500Z/files && sha256sum --quiet -c ../files.sha256)
```

Backups share their unchanged files. So one damaged file can be damaged in more
than one backup. Delete it in the newest backup folder. The next run of
`backup.sh` copies it again from S3.

A backup on the same disk does not help if the disk fails. Copy the folders to
another computer, for example with `rsync`. The option `-H` keeps the hard
links:

```sh
rsync -aH backups/ user@other-server:cmsy-backups/
```

To run a backup each night, add a line to the crontab of a user who can use
Docker. Change the path. `cron` sends an email with the output if your server can
send email. Else read the file `backup.log`.

```
15 3 * * * cd /home/you/cmsy && ./backup.sh >>backup.log 2>&1
```

### Restore

You need the folder of one backup, the files of cmsy and your `.env` with the
same `CMSY_SECRET_KEY`.

On a new server:

1. Install Docker and get the files of cmsy. See
   [Install](self-hosting.md#install), steps 1 and 2. Use the same version as
   before, or a newer one.
2. Copy your `.env` and the backup folder to the server.
3. Run:

   ```sh
   ./restore.sh backups/20260101T031500Z &&
     docker compose up --detach --wait
   ```

On a server that has data, the script stops unless you add `--overwrite`. Then
the backup replaces the database:

```sh
./restore.sh --overwrite backups/20260101T031500Z &&
  docker compose up --detach --wait
```

The script checks the backup before it changes something. If it fails, the
database stays as it was. It does not delete files from S3.

After a restore:

- All users must log in again. Invite links and password links from before are
  not valid.
- Users, API tokens and webhooks are as they were at the time of the backup.
  **Remove again what you removed after it**, for example a user or a token.
- Webhook deliveries that waited at the time of the backup are sent again.
- The websites that use `/sync` load all entries again.

If you restore into a newer version of cmsy, it changes the database when it
starts.

### Test your backup

A backup that you never restored is not safe. Test it some times each year. You
can do this on the same server: the test copy is a second installation in
another folder, with its own project name, its own volumes and its own port. It
needs as much disk space as the real installation.

Run this in the folder of cmsy, with the name of one backup folder:

```sh
here=$PWD &&
  mkdir ../cmsy-test &&
  cp -R .env compose.yml backup.sh restore.sh postgres ../cmsy-test/ &&
  cd ../cmsy-test &&
  sed -i '/^COMPOSE_FILE=/d; /^COMPOSE_PROJECT_NAME=/d; /^CMSY_DOMAIN=/d; /^CMSY_PORT=/d; /^CMSY_PUBLIC_URL=/d' .env &&
  printf 'COMPOSE_PROJECT_NAME=cmsy-test\nCMSY_PORT=8081\nCMSY_PUBLIC_URL=http://localhost:8081\n' >>.env &&
  ./restore.sh "$here/backups/20260101T031500Z" &&
  docker compose exec -T postgres psql -U postgres -d cmsy -c 'UPDATE platform.webhooks SET enabled = false' &&
  docker compose up --detach --wait
```

- **The project name is necessary.** Without it, the second folder uses the
  containers and the volumes of the real installation. `restore.sh` refuses
  this while the real containers exist.
- The `psql` command turns all webhooks off in the copy. Without it, the copy
  sends requests to your websites.

Open `http://localhost:8081`, log in with a password and look at the content and
the media. If the server has no browser, make a tunnel from your computer:
`ssh -L 8081:127.0.0.1:8081 you@your-server`.

Then delete the test copy. Run this in the folder `cmsy-test`, and delete the
folder after it:

```sh
docker compose --project-name cmsy-test down --volumes
```

### A new major version of Postgres

A new major version of Postgres (for example 19) cannot read the data of 18. The
container then does not start. To move, use a backup. cmsy is not available
during this step. First check in the notes of cmsy that it supports the new
version.

This makes a new backup, **deletes the old database** and restores the backup.
It stops at the first command that fails.

```sh
mkdir -p backups &&
  new=$(mktemp -d "$PWD/backups/upgrade-XXXXXX") &&
  ./backup.sh "$new" &&
  docker compose down &&
  docker volume rm cmsy_postgres &&
  sed -i "s|image: postgres:18$|image: postgres:19|" compose.yml &&
  ./restore.sh --overwrite "$new"/*Z &&
  docker compose up --detach --wait
```

- If you set `COMPOSE_PROJECT_NAME`, the volume is `<that name>_postgres`.
- If a command fails after `docker volume rm`, **do not run all of it again**.
  It would save the new, empty database. Correct the problem, then run
  `restore.sh --overwrite` with the folder in `backups/upgrade-...`.
- The new release files of cmsy replace `compose.yml`, so check the line of the
  image after each upgrade.

## Backup by hand

Use this with your own Postgres and S3. Make the database copy first and the
file copy second.

### Database

Only a superuser can read all rows, because cmsy uses row-level security. A user
with the attribute `BYPASSRLS` and the role `pg_read_all_data` also works:

```sql
CREATE ROLE cmsy_backup LOGIN BYPASSRLS PASSWORD 'a long password';
GRANT pg_read_all_data TO cmsy_backup;
```

Save the roles and the database. Use `pg_dump` of the same major version as the
server, or a newer one.

```sh
pg_dumpall -h db.example.com -U cmsy_backup -l cmsy --roles-only --no-role-passwords >roles.sql
pg_dump -h db.example.com -U cmsy_backup --format=custom --file=database.dump cmsy
```

**`pg_dump` does not save the roles.** Without them, a restore loses the
permissions and the security rules of the tenants. Keep `roles.sql` with each
dump.

### Files

Copy all objects of the bucket, after the database. A file never changes, so a
copy of the new files is enough. Use a tool that does not delete in the copy,
for example `rclone copy` with a remote that you set up:

```sh
rclone copy cmsy-s3:cmsy ./files
```

cmsy deletes a file 7 days after it is not needed. So a copy that you make some
hours after the database is still complete.

## Restore by hand

1. Use a new Postgres server, or one that has no other cmsy. Make the user and
   an empty database, as in [Postgres](self-hosting.md#postgres).
2. Restore the roles, then the database. As a superuser:

   ```sh
   psql -h db.example.com -U postgres -d postgres -f roles.sql
   pg_restore -h db.example.com -U postgres --exit-on-error -d cmsy database.dump
   ```

   `psql` says that some roles exist already. That is correct.

3. Remove the sessions and the one-time links of the backup:

   ```sh
   psql -h db.example.com -U postgres -d cmsy \
     -c 'DELETE FROM platform.sessions' \
     -c 'DELETE FROM platform.login_attempts' \
     -c 'DELETE FROM platform.invites'
   ```

4. Copy the files into the bucket, for example
   `rclone copy ./files cmsy-s3:cmsy`.
5. Start cmsy.

cmsy checks the roles, permissions and security rules when it starts. If one is
missing, it does not start, or it sets the tenant offline, and the log tells
what is missing. Then delete the database and do the restore again, the roles
first.

### Without a superuser

On a server where you are not a superuser, `roles.sql` does not work. Make the
roles as the user `cmsy` itself. This script reads the tenants from the dump:

```sh
{
  echo "CREATE ROLE cmsy_rt NOLOGIN;"
  echo "CREATE ROLE cmsy_deploy NOLOGIN;"
  echo "CREATE ROLE cmsy_jobs NOLOGIN;"
  echo "GRANT cmsy_rt, cmsy_deploy, cmsy_jobs TO CURRENT_USER WITH INHERIT FALSE, SET TRUE;"
  for key in $(pg_restore --list database.dump | sed -n 's/.* SCHEMA - t_\([a-z0-9]*\) .*/\1/p'); do
    echo "CREATE ROLE t_$key NOLOGIN;"
    echo "GRANT cmsy_rt TO t_$key WITH INHERIT TRUE, SET FALSE;"
    echo "GRANT t_$key TO CURRENT_USER WITH INHERIT FALSE, SET TRUE;"
  done
} >roles-cmsy.sql

psql -h db.example.com -U cmsy -d cmsy -v ON_ERROR_STOP=1 -f roles-cmsy.sql
pg_restore -h db.example.com -U cmsy --exit-on-error -d cmsy database.dump
```

Then continue with step 3, with `-U cmsy`.

## One tenant

You can save and restore the database part of one tenant: its content types,
languages, entries and media list. This has limits:

- Users, API tokens, webhooks, the login provider and the audit log are **not**
  in it.
- It works only with the same version of cmsy, and only if the tenant still
  exists.
- A deleted tenant cannot come back this way. To get it, restore a full backup
  into a second installation.

Find the key of the tenant (10 letters and digits):

```sh
docker compose exec postgres psql -U postgres -d cmsy -c 'SELECT key, slug FROM platform.tenants'
```

Save it. Replace `KEY` in all commands:

```sh
docker compose exec -T postgres pg_dump -U postgres --format=custom --schema=t_KEY cmsy >tenant.dump
```

Restore it. The data of the tenant is deleted and restored in one step: if
something fails, it stays as it was.

```sh
docker compose exec -T postgres pg_restore -f - <tenant.dump >tenant.sql &&
  docker compose stop cmsy &&
  docker compose exec -T postgres psql -X -q -U postgres -d cmsy -v ON_ERROR_STOP=1 --single-transaction \
    -c 'DROP SCHEMA t_KEY CASCADE' -f - \
    -c 'UPDATE t_KEY.change_counter SET feed_id = uuidv4()' <tenant.sql &&
  rm tenant.sql &&
  docker compose up --detach --wait
```

If it failed, start cmsy again with `docker compose up --detach --wait`.

The files of the tenant are in the folder `KEY/` of the bucket. cmsy deletes a
file 7 days after the tenant stops to use it. So an old `tenant.dump` can name
files that are not there.

## Snapshot of a volume or of the disk

You can also save the volumes of Postgres and S3, or the whole disk. Stop all
services first, or use a snapshot that takes all disks at the same moment. Copy
the database before the files.

After you restore such a copy, the websites that use `/sync` do not notice it.
They can keep entries that no longer exist. Run this before cmsy starts again:

```sh
docker compose up --detach --wait postgres &&
  docker compose exec -T postgres psql -U postgres -d cmsy -v ON_ERROR_STOP=1 <<'SQL' &&
DO $$
DECLARE s text;
BEGIN
  FOR s IN SELECT schemaname FROM pg_tables WHERE tablename = 'change_counter' LOOP
    EXECUTE format('UPDATE %I.change_counter SET feed_id = uuidv4()', s);
  END LOOP;
END
$$;
DELETE FROM platform.sessions;
SQL
docker compose up --detach --wait
```

A restore with `restore.sh` or `pg_restore` does not need this step.

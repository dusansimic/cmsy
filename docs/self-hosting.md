# Self-hosting

This page tells how to install and run cmsy on your own server. See also
[Backup and restore](backup.md) and [Login providers](login-providers.md).

## What you need

- A Linux server, amd64 or arm64.
- [Docker Engine](https://docs.docker.com/engine/install/) with the Compose
  plugin.
- A domain name that points to the server.
- At least 2 CPU cores and 2 GB of memory. cmsy resizes one picture at a time on
  2 cores. On a server with many cores it resizes up to 4 at the same time. Then
  give it 4 GB. With 12 cores and a limit of 1 GB, 4 large pictures at the same
  time stopped cmsy (out of memory).
- Disk space: see below.

### Measured values

These values come from the example setup on a computer with 12 cores. Your
values will be different.

| What                                               | Value           |
| -------------------------------------------------- | --------------- |
| Memory of cmsy, Postgres and S3 at rest            | 110 MB together |
| Memory of cmsy with 8 uploads of 100 MB each       | up to 1.6 GB    |
| Disk for the images (cmsy, Postgres, S3, Caddy)    | 1.2 GB          |
| Disk of a new database                             | 70 MB           |
| Temporary disk space with 8 uploads of 100 MB each | 1 GB            |

Add space for your files, for the smaller copies of pictures and for the
backups.

### Speed with many tenants

These values come from one installation with 300 tenants, 10 content types in
each, and 10,000 published entries in one type. The computer has a desktop
processor from 2018 (AMD Ryzen 5 2600, 6 cores) and one SSD. cmsy, Postgres and
S3 had 4 of the cores. Times are for 95 % of the requests.

| What                                                       | Value                  |
| ---------------------------------------------------------- | ---------------------- |
| List of 20 entries (the default), also sorted or filtered  | under 50 ms            |
| One entry                                                  | under 15 ms            |
| List of 100 entries with long texts (0.8 MB of JSON)       | 80 to 100 ms           |
| The same list with `fields=title,slug,date`                | under 20 ms            |
| Requests of all tenants together, with lists under 50 ms   | 300 to 400 each second |
| Full read of the 10,000 entries with `/sync`               | 8 seconds              |
| Start of cmsy, also with a database change for all tenants | under 3 seconds        |
| Memory of cmsy, Postgres and S3 under load                 | under 500 MB together  |
| Processor use of the three without requests                | under 3 % of one core  |
| Size of the database                                       | 1.1 GB                 |
| `backup.sh` (database and the few files of the test)       | 22 seconds, 74 MB      |
| `restore.sh` into an empty installation                    | 4 minutes              |

The goal of cmsy is under 50 ms for a list of 20 entries. A list of 100 entries
with long texts takes longer. For it the load test has a limit of 150 ms. If a
website needs long lists, ask only for the fields that it shows. See
[Content API](content-api.md).

## Install

### 1. Prepare the server

1. Install Docker Engine and the Compose plugin.
2. Point the domain name to the address of the server (DNS records `A` and
   `AAAA`).
3. Open the ports 80 and 443.

### 2. Get the files

Set `VERSION` to the newest version on the
[releases page](https://github.com/dusansimic/cmsy/releases).

```sh
VERSION=0.1.0
curl -fLO "https://github.com/dusansimic/cmsy/releases/download/v$VERSION/cmsy-deploy-$VERSION.tar.gz"
mkdir -p cmsy
tar -xzf "cmsy-deploy-$VERSION.tar.gz" --strip-components=1 -C cmsy
cd cmsy
```

To check that the file comes from the project, see
[Check a release](../SECURITY.md#check-a-release).

### 3. Set the values

This makes `.env` with new random secrets. Run it only one time: after the first
start, cmsy cannot use its data with other secrets.

```sh
cp .env.example .env
chmod 600 .env
sed -i "s|^CMSY_SECRET_KEY=.*|CMSY_SECRET_KEY=$(openssl rand -base64 32)|" .env
for name in POSTGRES_PASSWORD CMSY_DB_PASSWORD S3_ACCESS_KEY S3_SECRET_KEY; do
  sed -i "s|^$name=.*|$name=$(openssl rand -hex 24)|" .env
done
```

Then set your domain. Replace `cms.example.com` in both places:

```sh
sed -i "s|^CMSY_PUBLIC_URL=.*|CMSY_PUBLIC_URL=https://cms.example.com|" .env
printf 'COMPOSE_FILE=compose.yml:compose.caddy.yml\nCMSY_DOMAIN=cms.example.com\n' >>.env
```

`compose.caddy.yml` adds Caddy. Caddy gets a TLS certificate and renews it. If
you have your own reverse proxy, do not add the second line. See
[Reverse proxy](#reverse-proxy).

**Save a copy of `.env` in a safe place that is not on this server**, for
example in a password manager. The backup does not contain it. See
[The secret key](#the-secret-key).

To try cmsy on your own computer without a domain, set only
`CMSY_PUBLIC_URL=http://localhost:8080` and do not add Caddy.

### 4. Start cmsy

```sh
docker compose up --detach --wait
docker compose logs cmsy | grep /setup
```

The second command shows the setup link. cmsy writes a new link at each start
while there is no administrator.

### 5. Make the first account

Open the setup link. Enter your name, your email address and a password of at
least 12 characters. This account is the **deployment administrator**. It makes
and manages the tenants.

### 6. Make a tenant

A tenant is one website with its own users and content.

1. Open **Tenants** and select **New tenant**.
2. Enter the name, the slug (a part of the address, for example `bakery`) and
   the default language (for example `en`).
3. Select **Create tenant**.

### 7. Add the first user of the tenant

1. Open the tenant and select the tab **Users**.
2. Select **Invite user**. Enter the email address and select the role
   **Administrator**.
3. Select **Create invite** and copy the link. cmsy sends no email.
4. Open the link. Enter a name and a password.

### 8. Publish the first entry

As the administrator of the tenant:

1. Open **Content types** and select **New content type**. Enter the label
   `Product`. The API name becomes `product`.
2. Select **Add field**, then **Text**. Enter the label `Title` and select
   **Add field**.
3. In **Title field**, select `Title`. The lists name each entry by this field.
4. Select **Review changes**, then **Apply changes**.
5. Open **Content**, select the type and then **New entry**. Enter a title.
6. Select **Publish** and confirm.

### 9. Read the entry

1. Open **API tokens** and select **New token**. Enter a name, keep the kind
   **Published** and select **Create token**. Copy the token.
2. Run this with your domain, the slug of your tenant and the token:

```sh
curl -H 'Authorization: Bearer cmsy_pub_...' \
  https://cms.example.com/api/v1/bakery/content/product
```

See [Content API](content-api.md) for all paths, and [Users](users.md) for the
people who write the content.

## Settings

The example setup reads these values from the file `.env`. After a change, run
`docker compose up --detach --wait`.

| Name in `.env`               | Default                  | Meaning                                                                                       |
| ---------------------------- | ------------------------ | --------------------------------------------------------------------------------------------- |
| `CMSY_PUBLIC_URL`            | required                 | The address that users open, `http` or `https`, without a path.                               |
| `CMSY_SECRET_KEY`            | required                 | 32 bytes in base64 or hex. Encrypts the secrets of login providers and webhooks.              |
| `POSTGRES_PASSWORD`          | required                 | Password of the superuser of Postgres. Letters and digits only.                               |
| `CMSY_DB_PASSWORD`           | required                 | Password of the database user of cmsy. Letters and digits only.                               |
| `S3_ACCESS_KEY`              | required                 | Access key of the S3 storage.                                                                 |
| `S3_SECRET_KEY`              | required                 | Secret key of the S3 storage.                                                                 |
| `S3_BUCKET`                  | `cmsy`                   | Bucket for the files. cmsy makes it if it does not exist.                                     |
| `CMSY_MAX_UPLOAD_MB`         | `100`                    | Largest upload, in MB of 1,000,000 bytes. From 1 to 100000.                                   |
| `CMSY_TRUSTED_PROXIES`       | empty                    | Reverse proxies whose `X-Forwarded-For` cmsy trusts. A list of networks, separated by commas. |
| `CMSY_WEBHOOK_ALLOW_PRIVATE` | `false`                  | `true` lets webhooks reach private and local addresses. Then each tenant admin can use this.  |
| `CMSY_PORT`                  | `8080`                   | Port of cmsy on `127.0.0.1` of the server.                                                    |
| `CMSY_IMAGE`                 | the image of the release | The image of cmsy.                                                                            |
| `COMPOSE_FILE`               | `compose.yml`            | The compose files. `compose.yml:compose.caddy.yml` adds Caddy.                                |
| `CMSY_DOMAIN`                | required with Caddy      | The domain name of the certificate.                                                           |
| `CMSY_HTTP_PORT`             | `80`                     | HTTP port of Caddy.                                                                           |
| `CMSY_HTTPS_PORT`            | `443`                    | HTTPS port of Caddy.                                                                          |
| `CMSY_PROXY_NET`             | `172.31.213`             | The first three numbers of the network between Caddy and cmsy.                                |

The compose file sets these values for cmsy. You need them only if you run cmsy
without it:

| Variable       | Default  | Meaning                                                                            |
| -------------- | -------- | ---------------------------------------------------------------------------------- |
| `DATABASE_URL` | required | Postgres connection string. `pool_max_conns` in it sets the size of the main pool. |
| `S3_ENDPOINT`  | required | Address of the S3 service, `http` or `https`, without a path.                      |
| `S3_REGION`    | empty    | Region of the S3 service.                                                          |
| `CMSY_LISTEN`  | `:8080`  | Address and port where cmsy listens.                                               |

If you change `CMSY_PUBLIC_URL` later, change the callback address in each
[login provider](login-providers.md) too. The websites that use `/sync` load all
entries again.

## Reverse proxy

cmsy has no TLS of its own. Put a reverse proxy in front of it. The proxy must:

- keep the `Host` header,
- set `X-Forwarded-For` to the address of the client, and remove the value that
  a client sends,
- allow requests as large as `CMSY_MAX_UPLOAD_MB`.

If `CMSY_PUBLIC_URL` starts with `https`, cmsy sends the header
`Strict-Transport-Security` for one year, for its own host name only. Browsers
then open cmsy only with `https`.

`CMSY_TRUSTED_PROXIES` must contain the address of the proxy, and no other
address. Without it, cmsy sees all requests as requests from the proxy, and the
limit of sign-in attempts counts all users together.

### Caddy

`compose.caddy.yml` does all of this. You set only `COMPOSE_FILE`, `CMSY_DOMAIN`
and `CMSY_PUBLIC_URL`. If another network on your server uses the addresses
`172.31.213.x`, set `CMSY_PROXY_NET`.

**Caddy has no request limit** without an extra module (for example
[caddy-ratelimit](https://github.com/mholt/caddy-ratelimit), which you must
build into Caddy). cmsy limits only sign-in attempts. If you want a limit for
the public API and for media, use nginx.

### nginx

This example has TLS, the upload size and a request limit for the public API and
for media. We tested it with nginx 1.30. Change the name and the certificate
files. Set `client_max_body_size` to your `CMSY_MAX_UPLOAD_MB`.

```nginx
limit_req_zone $binary_remote_addr zone=cmsy_public:10m rate=20r/s;
limit_conn_zone $binary_remote_addr zone=cmsy_conn:10m;

server {
    listen 443 ssl;
    server_name cms.example.com;
    ssl_certificate     /etc/letsencrypt/live/cms.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/cms.example.com/privkey.pem;

    client_max_body_size 100m;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $remote_addr;

    location / {
        proxy_pass http://127.0.0.1:8080;
    }

    location ~ ^/(api|media)/ {
        limit_req zone=cmsy_public burst=100 nodelay;
        limit_req_status 429;
        limit_conn cmsy_conn 20;
        limit_conn_status 429;
        proxy_pass http://127.0.0.1:8080;
    }
}
```

A build of a website sends many requests. Raise the limits if the build gets the
answer `429`. `@cmsy/astro` tries such a request again.

This nginx runs on the server itself. cmsy sees its requests from the gateway of
the Docker network. Find that address after the first start:

```sh
docker network inspect cmsy_default --format '{{(index .IPAM.Config 0).Gateway}}'
```

Then set it in `.env`, with `/32` at the end, for example
`CMSY_TRUSTED_PROXIES=172.18.0.1/32`. Check the address again after
`docker compose down`, because Docker can give another network. Each program on
the server that can reach port 8080 comes from the same address. Do not do this
if you do not trust all users of the server.

## Your own Postgres and S3

You can use cmsy without the Postgres and the S3 of the compose file. Make your
own compose file, or give the variables to the container in another way.

### Postgres

- Version 18 or newer.
- The database must have the encoding `UTF8`. cmsy does not start with another
  one.
- **Each installation of cmsy needs its own Postgres server.** cmsy makes roles,
  and roles belong to the whole server.
- A database user with `CREATEROLE` (no superuser) and `CREATE` on its database:

  ```sql
  CREATE ROLE cmsy LOGIN CREATEROLE PASSWORD 'a long password';
  CREATE DATABASE cmsy ENCODING 'UTF8' TEMPLATE template0;
  GRANT CREATE ON DATABASE cmsy TO cmsy;
  ```

- A direct connection, or a pooler in session mode. A pooler in transaction mode
  does not work.
- Use TLS if the database is on another computer, for example
  `?sslmode=verify-full` in `DATABASE_URL`.
- One cmsy process uses about 20 connections. More cores can raise this number.
- Set `max_locks_per_transaction` to 256 if you have many tenants. `pg_dump`
  needs it.

We tested only the official `postgres:18` image. We did not test a hosted
Postgres service.

### S3

cmsy uses the common S3 operations. The automatic tests use
[VersityGW](https://github.com/versity/versitygw) 1.12 and
[Garage](https://garagehq.deuxfleurs.fr) 2.6. We did not test other services.

- `S3_ENDPOINT` is the address of the service. Set `S3_REGION` if the service
  needs a region.
- The key must read, write and delete objects in the bucket. It also must make
  the bucket, unless the bucket exists already.
- **Never use one bucket with two databases.** Also not for a copy of the
  installation for tests. Each database deletes files that it does not need, and
  these can be files of the other one.

## More than one server process

You can run several cmsy containers with the same database and bucket. Give all
of them the same `CMSY_PUBLIC_URL` and `CMSY_SECRET_KEY`, and put a load
balancer in front. The limit of sign-in attempts counts in each process
separately.

## Health

| Address    | Answer 200 means                |
| ---------- | ------------------------------- |
| `/healthz` | The process runs.               |
| `/readyz`  | cmsy can reach Postgres and S3. |

`cmsy healthcheck` asks `/healthz`. The image uses it for its health check.

## Logs

```sh
docker compose logs --follow cmsy
```

The log has no passwords and no tokens. One exception: the setup link is in the
log while there is no administrator. The compose files keep at most 50 MB of log
for each service.

## Upgrade

1. Read the notes of the new release.
2. Make a [backup](backup.md):

   ```sh
   ./backup.sh
   ```

   Go on only if it ends with `backup: done`.

3. Get the new files into the same folder. This keeps `.env` and `backups`, and
   replaces the other files. If you changed one of them, keep a copy first.

   ```sh
   VERSION=0.2.0
   curl -fLO "https://github.com/dusansimic/cmsy/releases/download/v$VERSION/cmsy-deploy-$VERSION.tar.gz" &&
     tar -xzf "cmsy-deploy-$VERSION.tar.gz" --strip-components=1 &&
     docker compose up --detach --wait
   ```

cmsy changes the database when it starts. **You cannot go back to an older
version without the backup.** To go back, get the files of the old version and
[restore](backup.md#restore) the backup from before the upgrade. Changes after
that backup are lost.

A new major version of Postgres is a different step. See
[A new major version of Postgres](backup.md#a-new-major-version-of-postgres).

## Problems

### The deployment administrator lost the password

```sh
docker compose exec cmsy cmsy admin reset-password
```

Open the link that the command shows. It works for 24 hours.

A user of a tenant asks the administrator of the tenant for a link: **Users**,
then **Password reset link**.

### The secret key

cmsy encrypts two things with `CMSY_SECRET_KEY`: the client secrets of login
providers, and the webhook secrets. Passwords, API tokens, sessions and content
do not depend on it.

cmsy also starts with a wrong key. Then it writes a warning to the log. The
warning tells how many login providers and webhooks have a secret that cmsy
cannot read. If you have the right key, set it in `.env` and start cmsy again.

If you lost the key, set a new one in `.env`
(`openssl rand -base64 32`) and start cmsy again. Then:

1. For each tenant with a login provider, the deployment administrator opens
   **Login provider**, enters the client secret again and selects
   **Save provider**.
2. For each webhook, the administrator of the tenant selects **New secret** and
   puts the new secret into the website. Until then the deliveries of this
   webhook fail. The other webhooks work. The administrator can then select
   **Send again** for a failed delivery.

### A tenant is offline

The list of tenants shows **Offline**. The other tenants work. The log tells the
reason. After you correct the cause, start cmsy again:

```sh
docker compose restart cmsy
```

### cmsy does not start after a restore

The log says which role, object, permission or security rule of the database is
missing or wrong. This occurs if you restored the database without its roles, or
if you changed an owner or a permission by hand. Objects that you added, for
example a view for reports, do not stop cmsy. See
[Backup and restore](backup.md#restore-by-hand).

## Privacy

Original photos keep their metadata. This can include the place where the photo
was taken. Everyone who has the address of a file can open it.

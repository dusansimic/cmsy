# cmsy

cmsy is a headless CMS that you host yourself. One installation serves many
tenants. Each tenant has its own users, login provider, content types,
languages, content and media. Websites read the content through a REST API.

It is for a person or a small team who runs the websites of more than one
customer or project on one server, and who does not want to write code for each
new content type.

**Status:** before the first release. There is no published image and no npm
package yet. To try cmsy now, [build the image from the source](#from-the-source).

![The list of the entries of a content type](docs/images/entries.png)

## What it does

- Each tenant makes its content types in the browser. Fields: text, numbers,
  yes or no, dates, lists of options, rich text, files, relations and
  page-builder blocks.
- Drafts, "ready for review" and publishing, with the roles writer, editor and
  admin.
- More than one language for each tenant.
- A media library that makes smaller pictures.
- Accounts with a password, and login with an OIDC provider for each tenant
  (authentik, Keycloak, Google or another one). A new person needs an approval.
- A read-only REST API with OpenAPI, API tokens and signed webhooks.
- [`@cmsy/astro`](packages/astro/README.md), a loader package for
  [Astro](https://astro.build) sites, with types of your content.
- One Docker image for amd64 and arm64. It needs Postgres 18 or newer and S3
  storage. The example setup has both.

![The form of a page with blocks](docs/images/page-builder.png)

## What it does not have

These things are not in the first version:

- A version history of entries, and scheduled publishing
- A review with more than one step, custom roles and custom permission rules
- GraphQL, JavaScript hooks and plugins
- Login with GitHub, passkeys, SAML and two-factor login
- A full-text search in the public API
- Editing on the page of the website
- Accounts for the visitors of a website
- An import from another CMS

cmsy sends no email. You give invite links and password links to the users
yourself.

## Quick start

You need a server with Docker and Docker Compose. These commands work after the
first release. Set `VERSION` to the newest version on the
[releases page](https://github.com/dusansimic/cmsy/releases).

```sh
VERSION=0.1.0
curl -fLO "https://github.com/dusansimic/cmsy/releases/download/v$VERSION/cmsy-deploy-$VERSION.tar.gz"
tar -xzf "cmsy-deploy-$VERSION.tar.gz"
cd "cmsy-deploy-$VERSION"
cp .env.example .env
```

Set the values in `.env`. To try cmsy on your computer, use
`CMSY_PUBLIC_URL=http://localhost:8080`. Then start it:

```sh
docker compose up --detach --wait
docker compose logs cmsy
```

The log has a link to `/setup`. Open it and make the first account.

Read [Self-hosting](docs/self-hosting.md) before you use cmsy for real content.
It tells about TLS, backups and upgrades.

### From the source

```sh
git clone https://github.com/dusansimic/cmsy
cd cmsy
docker build --file deploy/Dockerfile --tag cmsy:local .
cd deploy
cp .env.example .env
printf 'CMSY_IMAGE=cmsy:local\nCOMPOSE_FILE=compose.example.yml\n' >> .env
```

Set the values in `.env` and start it as shown above.

## Documents

- [All documents](docs/README.md)
- [Self-hosting](docs/self-hosting.md)
- [Backup and restore](docs/backup.md)
- [Login providers](docs/login-providers.md)
- [For the people who write content](docs/users.md)
- [Content API](docs/content-api.md)
- [Webhooks](docs/webhooks.md)
- [Astro package](packages/astro/README.md) and
  [example site](examples/astro-site/README.md)
- [Contributing](CONTRIBUTING.md)
- [Security](SECURITY.md)

## Development

You need [mise](https://mise.jdx.dev) and Docker. mise installs all other tools.

```sh
mise trust                   # let mise read mise.toml
mise install                 # install the tools
mise run dev                 # start Postgres, S3, the server and the web app
```

`mise run dev` shows the addresses of the web app and the server. Each git
worktree gets its own ports. To stop the services, run `mise daemons stop`.
[CONTRIBUTING.md](CONTRIBUTING.md) tells about tests and releases.

## Licence

[BSD 2-Clause](LICENSE)

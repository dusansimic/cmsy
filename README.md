# cmsy

cmsy is a headless CMS that you host yourself. One installation serves many
tenants. Each tenant has its own users, login provider, content types,
languages, content and media. Websites read the content through a REST API.

**Status:** early development. It is not ready for use.

## Planned for version 1

- Content types that each tenant defines in the browser
- Local accounts, and optional OAuth (OIDC) login for each tenant
- Writer, editor and admin roles, with drafts and review
- More than one language, rich text and page-builder blocks
- Media library with image resizing
- REST API with OpenAPI, webhooks, and a loader package for Astro
- One Docker image, with Postgres and S3 storage

## Development

You need [mise](https://mise.jdx.dev) and Docker. mise installs all other tools.

```sh
mise trust                   # let mise read mise.toml
mise install                 # install the tools
mise run dev                 # start Postgres, S3, the server and the web app
mise run test                # run the unit tests
mise run test:integration    # run the integration tests (needs Docker)
mise run image               # build the image cmsy:dev
mise run test:e2e            # run the end-to-end tests against cmsy:dev
mise run ci                  # run the same checks as CI
```

`mise run dev` shows the addresses of the web app and the server. Each git
worktree gets its own ports. To stop the services, run `mise daemons stop`.

## Licence

[BSD 2-Clause](LICENSE)

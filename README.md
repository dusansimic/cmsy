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

## Licence

[BSD 2-Clause](LICENSE)

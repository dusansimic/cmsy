# Example site

A small Astro site of a bakery with the content of
[cmsy](https://github.com/dusansimic/cmsy), in English and Serbian. Copy it and
change it. It uses [`@cmsy/astro`](../../packages/astro/README.md).

| Page                                     | When it is made          | File                           |
| ---------------------------------------- | ------------------------ | ------------------------------ |
| `/en/`, the list of articles             | At build time            | `src/pages/[lang]/index.astro` |
| `/en/articles/{slug}/`, an article       | At build time            | `src/pages/[lang]/articles/`   |
| `/en/live/{slug}`, the same article live | For a request, in cache  | `src/pages/[lang]/live/`       |
| `/preview/article/{id}`, a draft         | For each request         | `src/pages/preview/article/`   |
| `/api/webhook`                           | Gets the changes of cmsy | `src/pages/api/webhook.ts`     |

## Content model

Add the language `sr` to the tenant, next to the default language `en`. For
other languages, change `src/languages.ts`, `src/content.config.ts` and
`src/live.config.ts`.

Make these types. The API names must be the same. First the two block types,
then `author`, then `article`.

| Type       | Kind       | Field       | Field type              | Each language has its own |
| ---------- | ---------- | ----------- | ----------------------- | ------------------------- |
| `settings` | Single     | `site_name` | Text                    | No                        |
|            |            | `about`     | Rich text               | Yes                       |
| `author`   | Collection | `name`      | Text                    | No                        |
|            |            | `photo`     | Media: images           | No                        |
| `hero`     | Block      | `heading`   | Text                    | No                        |
|            |            | `image`     | Media: images           | No                        |
| `quote`    | Block      | `text`      | Long text               | No                        |
|            |            | `by`        | Text                    | No                        |
| `article`  | Collection | `title`     | Text                    | Yes                       |
|            |            | `slug`      | Slug, from `title`      | Yes                       |
|            |            | `summary`   | Long text               | Yes                       |
|            |            | `cover`     | Media: images           | No                        |
|            |            | `content`   | Rich text               | Yes                       |
|            |            | `author`    | Relation to `author`    | No                        |
|            |            | `sections`  | Blocks: `hero`, `quote` | Yes                       |

Publish one entry of `settings`, an author and an article.

## Tokens, preview and webhook

1. On the page "API tokens", make a token of the kind "Published" and one of the
   kind "Preview".
2. In the type `article`, set the preview address:

   ```
   https://your-site.example.com/preview/article/{id}?locale={locale}&secret=YOUR_SECRET
   ```

   Make the secret with `openssl rand -hex 24`. It is a part of the address:
   everybody who can open an article in cmsy can see it, and logs of servers can
   have it. Change it if a user leaves. With it, a person can only read drafts,
   not write.

3. On the page "Webhooks", add `https://your-site.example.com/api/webhook` with
   all events. cmsy shows the signing secret one time. cmsy sends requests only
   to public addresses, so this does not work with a site on your computer
   unless the server has `CMSY_WEBHOOK_ALLOW_PRIVATE=true`.

## Start

```
cp .env.example .env    # then set the values
npm install
npm run dev             # http://localhost:4321
```

To build the site and to run the server:

```
npm run build
npm start
```

`npm run check` checks the types, also the fields of the content. It reads the
types from the server, so it needs `.env`.

| Variable              | The build needs it | The server needs it |
| --------------------- | ------------------ | ------------------- |
| `CMSY_URL`            | Yes                | Yes                 |
| `CMSY_TENANT`         | Yes                | Yes                 |
| `CMSY_TOKEN`          | Yes                | Yes                 |
| `CMSY_PREVIEW_TOKEN`  | No                 | For the preview     |
| `CMSY_PREVIEW_SECRET` | No                 | For the preview     |
| `CMSY_WEBHOOK_SECRET` | No                 | For the webhook     |

`npm start` reads `.env`. `node dist/server/entry.mjs` alone does not: a server
in production gets the variables from its system. The site needs Node.js 22.23.4 or newer, as Astro 7 does.

`.env` has secrets. Git ignores it. Do not put a token or a secret into a
variable that starts with `PUBLIC_`: Astro sends those to the browser.

## What a build server must keep

Keep the folder `node_modules/.astro` between two builds. It has the content of
the last build and the point where it ended. With it, a build reads only the
changes:

```
[cmsy-loader] Collection "articles_en": 1 changed, 0 deleted (only changes).
```

Without it, each build reads all entries.

A webhook removes pages only from the cache of the live pages. The other pages
change with a new build. To build after each change, add a second webhook that
starts your build server.

The cache of the live pages is in the memory of one server process.

## A public site

- A live page stays in the cache until a webhook purges it, or for one hour
  (`maxAge`). A page that is made during a purge can stay old until then, so
  keep a `maxAge`.
- Keep `CMSY_TOKEN` set. Without a token, a CDN in front of cmsy can give old
  content after a purge.
- A request for an article that does not exist is not cached, so each one
  reaches cmsy. Put a request limit in your proxy or CDN.

## A copy outside this repository

In `package.json`, change `"@cmsy/astro": "workspace:*"` to a version of the
package, for example `"^0.1.0"`, or to the `.tgz` file of a
[release](https://github.com/dusansimic/cmsy/releases).

`astro check` needs TypeScript 5 or 6, so this site has TypeScript 6.

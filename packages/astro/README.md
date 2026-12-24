# @cmsy/astro

Use content from [cmsy](https://github.com/dusansimic/cmsy), a self-hosted headless CMS, in Astro sites. It works with Astro 6 and Astro 7.

```
npm install @cmsy/astro
```

- `cmsyLoader` reads the content at build time. Each build after the first one reads only the changes.
- `cmsyLiveLoader` reads the content for each request, with cache tags.
- Types of your content come from the server.
- Helpers for pictures, webhooks and previews.

In the examples, the tenant is `bakery` and it has the content types `article` and `author`.
A full site to copy is in
[examples/astro-site](https://github.com/dusansimic/cmsy/tree/main/examples/astro-site).

## Read content at build time

Set the address of your server and an API token (page "API tokens" of the tenant) in `.env`:

```
CMSY_URL=https://cms.example.com
CMSY_TOKEN=cmsy_pub_...

# Only for the preview page and the webhook route, see below.
CMSY_PREVIEW_TOKEN=cmsy_pre_...
CMSY_PREVIEW_SECRET=a-long-random-text
CMSY_WEBHOOK_SECRET=whsec_...
```

`astro dev` and `astro build` read `.env`. The built server does not:
`node dist/server/entry.mjs` gets only the variables of its system. To give it
the file, use `node --env-file=.env dist/server/entry.mjs`.

Without a token, the loader reads only public content types. A token is a secret: do not use it in code that runs in a browser.

```ts
// src/content.config.ts
import { cmsyLoader } from "@cmsy/astro";
import { defineCollection } from "astro:content";

const server = {
  url: import.meta.env.CMSY_URL,
  tenant: "bakery",
  token: import.meta.env.CMSY_TOKEN,
};

export const collections = {
  articles: defineCollection({
    loader: cmsyLoader({ ...server, type: "article", body: "content" }),
  }),
  authors: defineCollection({ loader: cmsyLoader({ ...server, type: "author" }) }),
};
```

```astro
---
// src/pages/index.astro
import { getCollection, render } from "astro:content";

const articles = await Promise.all(
  (await getCollection("articles")).map(async (article) => ({
    title: article.data.title,
    Content: (await render(article)).Content,
  })),
);
---

{
  articles.map(({ title, Content }) => (
    <article>
      <h2>{title}</h2>
      <Content />
    </article>
  ))
}
```

### Options

| Option     | Use                                                                       |
| ---------- | ------------------------------------------------------------------------- |
| `url`      | The address of the server. Required.                                      |
| `tenant`   | The name of the tenant in the address of the API. Required.               |
| `type`     | The API name of the content type. Required.                               |
| `token`    | An API token.                                                             |
| `locale`   | The language. Without it: the default language.                           |
| `fallback` | `"default"`: an entry without the language comes in the default language. |
| `fields`   | Read only these fields.                                                   |
| `body`     | The rich text field that `render()` and `<Content />` show.               |

### The data of an entry

- `id` is the ID of cmsy. A content type of the kind "single" has one entry, and its ID is the name of the type: `getEntry("settings", "settings")`.
- `data` has the fields of the entry, and `published_at`, `updated_at` and `locale`.
- `integer` and `decimal` values are strings, so that no digit is lost. Dates are strings too.
- Each field can be `null`, also a required one. A list without values is `[]`.
- A file is a `CmsyFile`. A relation is `{ id, type }`.

## Languages

Make one collection for each language:

```ts
// src/languages.ts
import { cmsyLoader } from "@cmsy/astro";
import { defineCollection } from "astro:content";

export const articlesSr = defineCollection({
  loader: cmsyLoader({
    url: import.meta.env.CMSY_URL,
    tenant: "bakery",
    token: import.meta.env.CMSY_TOKEN,
    type: "article",
    locale: "sr",
    // Without it, an article that is not in Serbian is not in the collection.
    fallback: "default",
  }),
});
```

## Relations

A relation has the ID and the type of its target. Read the target from its collection:

```astro
---
// src/pages/authors.astro
import { getCollection, getEntry } from "astro:content";

const articles = await Promise.all(
  (await getCollection("articles")).map(async ({ data }) => ({
    title: data.title,
    author: data.author && (await getEntry("authors", data.author.id)),
  })),
);
---

{
  articles.map(({ title, author }) => (
    <p>
      {title}: {author?.data.name}
    </p>
  ))
}
```

A target that is not published is `null`, or not in the list. A target of the kind "single" has the name of its type as the ID: `getEntry("settings", "settings")`.

## Images

The server makes smaller pictures. `imageAttributes` gives the attributes of an `<img>` element, with `srcset`, `width`, `height` and `alt`:

```astro
---
// src/pages/pictures.astro
import { imageAttributes, imageUrl } from "@cmsy/astro";
import { getCollection } from "astro:content";

const covers = (await getCollection("articles")).flatMap(({ data }) => data.cover ?? []);
const share = covers[0] && imageUrl(covers[0], { width: 1280, format: "jpeg" });
---

{share && <meta property="og:image" content={share} />}
{covers.map((cover) => <img {...imageAttributes(cover, { sizes: "(min-width: 50em) 50em, 100vw" })} />)}
```

- The widths are 320, 640, 960, 1280, 1920 and 2560. The formats are `webp` (the default), `avif` and `jpeg`.
- A file that cannot be resized (`resizable` is false) keeps its address.
- If the focus point of a picture is not the center, the attributes have `object-position`, so that `object-fit: cover` does not cut away the important part.

## Rich text and blocks

Rich text comes as HTML that the server writes from a fixed list of elements. Use `body` and `<Content />` for one field, and `set:html` for others.

A blocks field is a list. `type` tells which `data` a block has:

```astro
---
// src/pages/sections.astro
import { getCollection } from "astro:content";

const sections = (await getCollection("articles")).flatMap(({ data }) => data.sections);
// The type of the block narrows the type of its data.
const headings = sections.flatMap((block) => (block.type === "hero" ? [block.data.heading] : []));
---

<p>{headings.join(", ")}</p>
{
  sections.map((block) => {
    if (block.type === "hero") return <h2>{block.data.heading}</h2>;
    if (block.type === "quote") return <blockquote>{block.data.text}</blockquote>;
    return null;
  })
}
```

A member of `data` can be missing or `null`, for example after a change of the block type. If you remove a block type from a field, published entries can still have such blocks until you publish them again. The types do not list them, so handle the other case.

## Types

The loader reads `/schema` and makes the types and a Zod schema of each collection. Run `astro sync` or `astro dev` after a change of a content type.

```ts
// src/types.ts
import type { CollectionEntry } from "astro:content";

export type Article = CollectionEntry<"articles">["data"];
```

A live collection without `include` has the same data as a build collection of the type, so `cmsyLiveLoader<CollectionEntry<"articles">["data"]>` works there.

## Read content for each request

A live collection reads the server when a page is made. It needs an [adapter](https://docs.astro.build/en/guides/on-demand-rendering/). With [route caching](https://docs.astro.build/en/guides/caching/), a page stays in the cache until a webhook tells that its content changed.

```js
// astro.config.mjs
import node from "@astrojs/node";
import { defineConfig, memoryCache } from "astro/config";

export default defineConfig({
  adapter: node({ mode: "standalone" }),
  // Astro 6: put "cache" into "experimental".
  cache: { provider: memoryCache() },
});
```

Live collections have no types from the server, so give the form of the data. Its names are also the names that `where` and `sort` accept. `getSecret` reads the variables when the server runs, so the token is not in the build output.

```ts
// src/live.config.ts
import { cmsyLiveLoader, type CmsyEntry, type CmsyIncluded } from "@cmsy/astro";
import { defineLiveCollection } from "astro:content";
import { getSecret } from "astro:env/server";

type Article = CmsyEntry<{
  title: string | null;
  slug: string | null;
  content: string | null;
  // include puts the full entry in the place of the relation.
  author: CmsyIncluded<{ name: string | null }> | null;
}>;

const options = {
  url: getSecret("CMSY_URL") ?? "",
  tenant: "bakery",
  type: "article",
  body: "content",
  include: ["author"],
};

export const collections = {
  liveArticles: defineLiveCollection({
    loader: cmsyLiveLoader<Article>({ ...options, token: getSecret("CMSY_TOKEN") }),
  }),
  previewArticles: defineLiveCollection({
    loader: cmsyLiveLoader<Article>({
      ...options,
      token: getSecret("CMSY_PREVIEW_TOKEN"),
      status: "draft",
    }),
  }),
};
```

```astro
---
// src/pages/articles/[slug].astro
import { getLiveEntry } from "astro:content";
import { LiveEntryNotFoundError } from "astro/content/runtime";

export const prerender = false;

const { entry, error, cacheHint } = await getLiveEntry("liveArticles", {
  slug: Astro.params.slug ?? "",
});
if (error || !entry) {
  return new Response(null, { status: LiveEntryNotFoundError.is(error) ? 404 : 500 });
}
if (cacheHint) Astro.cache.set(cacheHint);
Astro.cache.set({ maxAge: 3600 });
---

<h1>{entry.data.title}</h1>
<p>{entry.data.author?.name}</p>
<Fragment set:html={entry.data.content} />
```

In Astro 7 you can also use `render(entry)` and `<Content />` for the `body` field. The types of Astro 6 do not accept a live entry there.

For a public site, obey these rules:

- Always set a `maxAge`. A page that is made during a purge can stay old until the `maxAge` ends.
- Use a token for live collections. Without one, a CDN in front of cmsy can give old content to the first request after a purge, and that page is then in your cache.
- A request for an entry that does not exist is not cached, so each one reaches cmsy. Put a request limit in your proxy or CDN.

A list takes filters, a sort and a limit (100 without one):

```astro
---
// src/pages/latest.astro
import { getLiveCollection } from "astro:content";

export const prerender = false;

const { entries, error, cacheHint } = await getLiveCollection("liveArticles", {
  where: { published_at: { gte: "2026-01-01T00:00:00Z" }, title: { null: false } },
  sort: "-published_at",
  limit: 10,
});
if (error) return new Response(null, { status: 500 });
if (cacheHint) Astro.cache.set(cacheHint);
Astro.cache.set({ maxAge: 3600 });
---

<ul>{entries?.map((entry) => <li>{entry.data.title}</li>)}</ul>
```

A value that cmsy cannot accept, for example the slug `wp-login.php`, gives no entry in `getLiveEntry`. `getLiveCollection` returns an error with the `status` 400, because a wrong value there can also be a mistake in your code. Check values of visitors before you use them in a list.

A plain value in `where` means `eq`. The other operators are `ne`, `in` (a list), `lt`, `lte`, `gt`, `gte`, `contains` and `null`. See the [content API](https://github.com/dusansimic/cmsy/blob/main/docs/content-api.md) for the operators of each kind of field. Values can come from visitors: the loader encodes them.

## Webhooks

cmsy signs each webhook in the [Standard Webhooks](https://www.standardwebhooks.com/) format. Add the address of this route in the tenant settings, and verify each request before you use it:

```ts
// src/pages/api/webhook.ts
import { verifyWebhook, webhookTags, WebhookVerificationError } from "@cmsy/astro";
import type { APIRoute } from "astro";
import { getSecret } from "astro:env/server";

export const prerender = false;

export const POST: APIRoute = async ({ request, cache }) => {
  // Read the body as text. A parsed and converted body has an invalid signature.
  const body = await request.text();
  try {
    await verifyWebhook({
      body,
      headers: request.headers,
      secret: getSecret("CMSY_WEBHOOK_SECRET") ?? "",
    });
  } catch (error) {
    if (error instanceof WebhookVerificationError) return new Response(null, { status: 401 });
    throw error;
  }
  // The tags of all pages that the change makes old.
  const tags = webhookTags(JSON.parse(body));
  // Vercel accepts 16 tags in one call.
  for (let i = 0; cache.enabled && i < tags.length; i += 16) {
    await cache.invalidate({ tags: tags.slice(i, i + 16) });
  }
  return new Response(null, { status: 204 });
};
```

`verifyWebhook` accepts a request that is not more than 5 minutes old. It uses only Web Crypto, so it runs on Node.js and on edge runtimes. For a static site, start a build in place of the call of the cache.

The tags are `cmsy:{tenant}` on each page, `cmsy:{tenant}:{type}:{id}` for an entry, `cmsy:{tenant}:{type}` for a list, and `cmsy:{tenant}:_asset:{id}` for a file.

## Preview

The page "Content types" of cmsy has a preview address for each type, for example:

```
https://www.example.com/preview/article/{id}?secret=a-long-random-text
```

The secret is a part of the address. Everybody who can open the entry in cmsy
can see it, and logs of servers and proxies can have it. Change it if a user
leaves. With it, a person can only read drafts, not write.

`checkPreview` compares the `secret`. Use only letters and digits in it, for example the output of `openssl rand -hex 24`. If it is correct, the answer is not cached and not indexed. Do not call `Astro.cache.set` on this page after it. `previewArticles` needs a preview token.

```astro
---
// src/pages/preview/article/[id].astro
import { checkPreview } from "@cmsy/astro";
import { getLiveEntry } from "astro:content";
import { getSecret } from "astro:env/server";

export const prerender = false;

if (!checkPreview(Astro, { secret: getSecret("CMSY_PREVIEW_SECRET") })) {
  return new Response(null, { status: 404 });
}
const { entry, error } = await getLiveEntry("previewArticles", Astro.params.id ?? "");
if (error || !entry) return new Response(null, { status: 404 });
---

<h1>{entry.data.title}</h1>
<Fragment set:html={entry.data.content} />
```

## How "only changes" works

The first build reads all entries with `/sync` and keeps the token of the server next to them. The next build sends the token and gets only the changed and deleted entries. The log shows the result:

```
Collection "articles": 1 changed, 0 deleted (only changes).
```

Astro keeps this data in its cache folder, `node_modules/.astro` by default ([`cacheDir`](https://docs.astro.build/en/reference/configuration-reference/#cachedir)). Keep this folder between the builds of your build server. Without it, each build reads all entries. `astro dev` keeps its copy in the folder `.astro`.

The loader reads all entries again if you change its options, if the schema has other fields than in the last build, or if the server asks for it, for example after a change of a content type.

## Limits

- `cmsyLoader` reads only published entries. Drafts come from `cmsyLiveLoader`.
- A page is purged when something that it shows changes. The server does not tell which entries are not published, so an answer with an empty relation, or with a list of relations, also has the tag of the target type. Each publishing of that type then purges it.
- An answer with more than 50 entries and files has the tags of their types in place of their own tags, because a CDN limits the number of tags of a page. Astro adds the tags of all queries of a page. Vercel accepts 128.
- `memoryCache` is in one server process. With more processes, a webhook purges only the one that gets it.
- The cache hints have tags, and no `lastModified`: the date of an entry does not change when its author or a file changes.
- Without a token, a CDN in front of cmsy can give an old `/schema` for some minutes. A build then stores entries without their new fields, logs a warning, and reads all again in the next build. A token avoids this.
- Astro, Vite and Rolldown replace some marks in the files of a build, for example `__ASTRO_IMAGE_` or `__VITE_ASSET__`. If a text of the CMS has such a mark, `cmsyLoader` puts an invisible character into it (in `rendered.html`, it writes one character as a character reference). The text looks the same, but in `data` it is not equal to the original, and a link with a mark does not work there.

## Errors

All errors are `CmsyError`, with `status`, `code`, `parameter` and `detail` of the server. The token is never in an error. `cmsyLiveLoader` returns errors, as Astro expects: check `error`.

If the server is busy, a build waits and repeats the request. A request of a live page takes at most about 15 seconds, with its repeats.

## Licence

BSD-2-Clause

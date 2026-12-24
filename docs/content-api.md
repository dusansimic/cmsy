# Content API

A website reads the content of a tenant with this API. The API only reads. It
accepts `GET` and `HEAD`.

The base address is `https://<server>/api/v1/<tenant>`. The page "API tokens"
of the tenant shows it. The examples below use the content type `article`.

## Access

| Request                          | It can read                               |
| -------------------------------- | ----------------------------------------- |
| No token                         | Published entries of public types         |
| Published token (`cmsy_pub_...`) | Published entries of all types            |
| Preview token (`cmsy_pre_...`)   | Published entries and drafts of all types |

Send a token only in the header. Cookies have no effect.

```
curl -H 'Authorization: Bearer cmsy_pub_...' https://cms.example.com/api/v1/bakery/content/article
```

A tenant admin makes and deletes tokens. A tenant can have 50. The server shows
a token one time.

## Paths

| Path                   | Answer                                                                                                |
| ---------------------- | ----------------------------------------------------------------------------------------------------- |
| `/content/{type}`      | A list: `{"data":[...],"next_cursor":"..."}`. For a type of the kind "single" it is the entry itself. |
| `/content/{type}/{id}` | One entry. A type of the kind "single" does not have this path.                                       |
| `/sync/{type}`         | The changes of a type                                                                                 |
| `/schema`              | The languages, content types and block types                                                          |
| `/openapi.json`        | An OpenAPI 3.1 document of this tenant, with the exact filters of each field                          |

Without a token, `/schema` and `/openapi.json` have only the public types. If
no type is public, they answer `401`.

## Entry

```json
{
  "id": "0b8f7c1e-9a57-4f0e-9a3e-1f6f1a2b3c4d",
  "type": "article",
  "locale": "en",
  "published_at": "2026-12-01T10:00:00Z",
  "updated_at": "2026-12-20T08:30:00Z",
  "fields": {
    "title": "Bread",
    "views": "12",
    "author": { "id": "5d0c1b7a-2f43-4a1e-8c2a-7a9b0c1d2e3f", "type": "author" },
    "tags": []
  }
}
```

- `published_at` is the first publishing. `updated_at` is the last publishing.
  In a draft answer, `updated_at` is the last change of the draft,
  `published_at` can be `null`, and `status` is `draft`, `changed` or
  `published`.
- `locale` is `null` for a type without languages.
- A field without a value is `null`. A list without values is `[]`.
- **A required field can also be `null`.** "Required" is a rule of the editor.
  A required relation is `null` if the request cannot see its target, for
  example after it was unpublished. After a change of a type, the `data` of a
  block can miss a value, or a whole member, of a new required field. In
  `/schema`, read `nullable`, not `required`.
- `integer` and `decimal` values are strings, so that no digit is lost.
- A relation is `{"id","type"}`. A target that the request cannot see is not
  there (`null`, or not in the list).
- A file is `{"id","url","kind","file_name","mime_type","size","width",
"height","resizable","placeholder","focus":{"x","y"},"alt"}`. If `resizable`
  is true, add `?w=640` (320, 640, 960, 1280, 1920 or 2560) and, if you want,
  `&format=avif` (`webp`, `avif` or `jpeg`) to `url`.
- A blocks field is a list of `{"id","type","data":{...}}`.

## Parameters

An unknown or a repeated parameter gives `400`.

| Parameter  | Example                                       | Use                                                                                                                                      |
| ---------- | --------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------- |
| `locale`   | `?locale=sr`                                  | The language. Without it: the default language. An entry that is not in the language is not in the answer.                               |
| `fallback` | `?locale=sr&fallback=default`                 | An entry without the language comes in the default language. `locale` of the entry says which one it is. Single fields have no fallback. |
| `status`   | `?status=draft`                               | Reads drafts. It needs a preview token.                                                                                                  |
| `fields`   | `?fields=title,slug`                          | Only these fields.                                                                                                                       |
| `include`  | `?include=author,author.photo,content.author` | Puts the full entry in place of `{"id","type"}`.                                                                                         |
| `richtext` | `?richtext=html`                              | Rich text as `json` (default), `html` or `both` (`{"json","html"}`).                                                                     |
| `limit`    | `?limit=50`                                   | Lists: 1 to 100, default 20. `/sync`: 1 to 500, default 100.                                                                             |
| `cursor`   | `?cursor=eyJoIjoi...`                         | The next page of a list: the `next_cursor` of the page before.                                                                           |
| `sort`     | `?sort=-published_at,title`                   | Up to 3 names. `-` is descending. Default: `-published_at`. Empty values are last.                                                       |
| `filter`   | `?filter[views][gte]=10`                      | See below.                                                                                                                               |
| `since`    | `?since=eyJmIjoi...`                          | Only `/sync`.                                                                                                                            |

`include`: a path goes through relation and blocks fields, and ends at a
relation or media field. In a blocks field, the next name is a field of its
blocks. A path has at most 2 relations. A request has at most 10 paths. One
answer has at most 1,000 included entries. Without a token, each included type
must be public.

### Sort and filter

You can sort by `id`, `published_at`, `updated_at` and fields of the kinds
text, slug, integer, decimal, boolean, date, date and time, and select with one
value.

A filter is `filter[name][op]=value`. All filters must be true. A request has
at most 20. `name` is a field, `id`, `published_at` or `updated_at`.

| Field                                                               | Operators                                   |
| ------------------------------------------------------------------- | ------------------------------------------- |
| `id`                                                                | `eq` `ne` `in`                              |
| text, slug                                                          | `eq` `ne` `in` `contains` `null`            |
| long text                                                           | `eq` `ne` `contains` `null`                 |
| integer, decimal, date, date and time, `published_at`, `updated_at` | `eq` `ne` `in` `lt` `lte` `gt` `gte` `null` |
| boolean                                                             | `eq` `ne` `null`                            |
| select, relation, media with one value                              | `eq` `ne` `in` `null`                       |
| select, relation, media with many values                            | `contains` `null`                           |
| rich text, blocks                                                   | `null`                                      |

```
?filter[slug][eq]=bread
?filter[color][in]=red,green
?filter[title][contains]=rye
?filter[published_at][gte]=2026-01-01T00:00:00Z
?filter[author][eq]=5d0c1b7a-2f43-4a1e-8c2a-7a9b0c1d2e3f
?filter[summary][null]=false
```

- **`ne` also finds the entries without a value.**
- `in` takes up to 100 values with commas between them. Write `\,` for a comma
  inside a value, and `\\` for a backslash: `filter[title][in]=Salt\, flour,Rye`.
- `contains` of a text ignores upper and lower case.
- A date is `2026-12-24`. A date and time is RFC 3339.
- Encode the values for the address. With `curl`, also use `-g`.

## Size of answers

An answer has at most 20 MB. A larger list, or an entry with `include`, gives
`400` with the code `answer_too_large`. Use a smaller `limit`, fewer `include`
paths, or `fields`.

One entry without `include` can always be read: `/content/{type}/{id}` and a
single type have a higher limit (96 MB).

The server has a limit for the memory of all answers together, and one tenant
gets at most half of it. A request that finds no room gives `503 busy` with
`Retry-After`. Read the answer without long stops: the server closes a
connection that takes more than 10 seconds plus 4 seconds for each MB.

## Changes: `/sync/{type}`

Use it to keep a copy of the entries of a type.

```
GET /sync/article?locale=sr&fallback=default
{"data":[...],"deleted":["0b8f..."],"next":"eyJmIjoi...","more":true}
GET /sync/article?locale=sr&fallback=default&since=eyJmIjoi...
```

It accepts `locale`, `fallback`, `richtext`, `fields`, `limit` and `since`. It
does not accept `include`: read each type and join them in your program.

A page can have fewer entries than `limit`, because of the size of the answer.
It has at least one entry if there is one, and `more` says if you must call
again.

## Errors

The body is `application/problem+json` (RFC 9457):

```json
{
  "type": "about:blank",
  "code": "invalid_parameter",
  "title": "Bad Request",
  "status": 400,
  "detail": "there is no such language",
  "parameter": "locale"
}
```

| Status | `code`                            | Meaning                                                  |
| ------ | --------------------------------- | -------------------------------------------------------- |
| 400    | `invalid_parameter`               | `parameter` names the wrong one                          |
| 400    | `too_many_included`               | More than 1,000 included entries. Use a smaller `limit`. |
| 400    | `answer_too_large`                | See "Size of answers"                                    |
| 401    | `token_required`, `invalid_token` |                                                          |
| 403    | `preview_token_required`          | Drafts need a preview token                              |
| 404    | `not_found`                       |                                                          |
| 405    | `method_not_allowed`              |                                                          |
| 410    | `sync_expired`                    | Read all entries again                                   |
| 503    | `busy`                            | Try again after `Retry-After`                            |
| 503    | `tenant_offline`                  |                                                          |
| 500    | `internal`                        |                                                          |

A query can run for 5 seconds.

## Cache and browsers

Each answer has an `ETag`. Send it in `If-None-Match`, and the server answers
`304` without a body.

| Request           | `Cache-Control`                                   |
| ----------------- | ------------------------------------------------- |
| No token          | `public, s-maxage=60, stale-while-revalidate=300` |
| No token, `/sync` | `public, no-cache`                                |
| With a token      | `private, no-cache`                               |
| Drafts and errors | `no-store`                                        |

A shared cache, for example a CDN, can give an answer without a token that is up
to 6 minutes old. It must obey the header `Vary: Authorization`, so that a
request with a token never gets the answer of a request without one.

All websites can call the API from a browser (CORS). A token in the code of a
website is public: use a token only in your server or your build. Read from the
browser without a token.

## Rules for clients

1. Ignore members that you do not know. The API can get new ones.
2. Do not read a `cursor` or a `since` token. Send it as you got it.
3. Send the same parameters with a `cursor` or a `since` token as with the
   request that gave it. Use the same kind of access.
4. `/sync`: start without `since`. Save `next` after you saved the data. While
   `more` is true, call again immediately.
5. `/sync`: `deleted` has the entries that the website does not have now. It can
   name entries that your copy does not have. Ignore these.
6. `/sync`: after `410`, remove your copy and start again without `since`. This
   happens after a change of the types or languages, after a restore of the
   server, after a change of the public address of the server, after an update
   of cmsy that changes the form of the answers, and it can happen after 90 days
   without a call.
7. A list with a `cursor` can change while you read its pages. Use `/sync` if
   you need an exact copy.
8. After `503`, wait the time of `Retry-After`.
9. Do not use a preview token on a public website.
10. A build of a website must not read old answers. Send a token, or use
    `/sync`. A list without a token can come from a cache.

## For the operator: a restore of the server

`/sync` notices a restore of a database dump (`pg_restore`), and answers `410`.
It cannot notice the restore of a full volume or a snapshot of the disk. After
such a restore, run this for each tenant, before the websites read again:

```sql
UPDATE <schema of the tenant>.change_counter SET feed_id = uuidv4();
```

The names of the schemas start with `t_`.

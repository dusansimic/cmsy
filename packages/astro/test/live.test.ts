import type { LiveDataEntry } from "astro";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import {
  cmsyLiveLoader,
  CmsyError,
  webhookTags,
  type CmsyCollectionFilter,
  type CmsyLiveOptions,
  type CmsyWhere,
  type Webhook,
} from "../src/index.js";
import { readEntry } from "../src/api.js";
import {
  article,
  entry,
  field,
  id,
  media,
  PREVIEW_TOKEN,
  startServer,
  TOKEN,
  type FakeServer,
} from "./server.js";

let server: FakeServer;
beforeEach(async () => {
  server = await startServer();
});
afterEach(async () => {
  await server.close();
});

const options = (more: Partial<CmsyLiveOptions> = {}): CmsyLiveOptions => ({
  url: server.url,
  tenant: "bakery",
  token: TOKEN,
  type: "article",
  ...more,
});

/** The filters of the tests can be wrong, so their types are not checked. */
const entryFilter = (filter: object) => Object.assign<CmsyWhere, object>({}, filter);

async function one(filter: object, more: Partial<CmsyLiveOptions> = {}) {
  const result = await cmsyLiveLoader(options(more)).loadEntry({
    filter: entryFilter(filter),
    collection: "articles",
  });
  if (result && "error" in result) throw result.error;
  return result;
}

async function list(filter?: object, more: Partial<CmsyLiveOptions> = {}) {
  const result = await cmsyLiveLoader(options(more)).loadCollection({
    filter: filter && Object.assign<CmsyCollectionFilter, object>({}, filter),
    collection: "articles",
  });
  if ("error" in result) throw result.error;
  return result;
}

/** The tags of a collection like Astro makes them: with the tags of its entries. */
function merged(result: Awaited<ReturnType<typeof list>>): string[] {
  const tags = [result.cacheHint, ...result.entries.map((e) => e.cacheHint)].flatMap(
    (hint) => hint?.tags ?? [],
  );
  return [...new Set(tags)];
}

/** Relations add tags of types. Tests of the precise tags take them out. */
function withoutRelations() {
  const type = server.state.schema.content_types[0]!;
  type.fields = type.fields.filter((f) => f.kind !== "relation");
}
const plain = (n: number, fields: Record<string, unknown> = {}) => {
  const { author: _author, related: _related, ...rest } = article(n, fields).fields;
  return { ...article(n), fields: rest };
};

const author = (n: number, name = "Ana") => entry(n, "author", { name, photo: null });
const ref = (n: number, type: string) => ({ id: id(n), type });

describe("loadEntry", () => {
  test("reads by ID", async () => {
    withoutRelations();
    server.publish(plain(1, { content: "<p>Bread</p>" }));
    const result = await one({ id: id(1) }, { body: "content" });
    expect(result).toMatchObject({
      id: id(1),
      data: { title: "Article 1", published_at: "2026-12-01T10:00:00Z", locale: null },
      rendered: { html: "<p>Bread</p>" },
    });
    // No lastModified: see cacheHint.
    expect(result?.cacheHint).toEqual({
      tags: ["cmsy:bakery", `cmsy:bakery:article:${id(1)}`],
    });
  });

  test.each([
    ["not a UUID", { id: "../schema" }],
    ["unknown", { id: id(9) }],
    ["a query", { id: `${id(1)}?status=draft` }],
  ])("finds nothing for an ID that is %s", async (_name, filter) => {
    server.publish(article(1));
    await expect(one(filter)).resolves.toBeUndefined();
  });

  test("reads by a field, and a visitor cannot add a parameter", async () => {
    server.publish(article(1, { title: "a&status=draft" }));
    await expect(one({ title: "a&status=draft" })).resolves.toMatchObject({ id: id(1) });
    const request = server.state.requests.at(-1)!;
    expect(request.path).toBe("/api/v1/bakery/content/article");
    expect([...request.query]).toEqual([
      ["richtext", "html"],
      ["filter[title][eq]", "a&status=draft"],
      ["limit", "1"],
    ]);
  });

  test.each<[string, object]>([
    ["capital letters", { slug: "Article-1" }],
    ["a file name", { slug: "wp-login.php" }],
    ["a NUL", { slug: "a\0" }],
    ["600 characters", { slug: "a".repeat(600) }],
    ["no UUID for a relation", { author: "ana" }],
    ["no UUID for the ID, with another filter", { id: "ana", title: "x" }],
  ])("finds nothing for a value of a filter with %s", async (_name, filter) => {
    server.publish(article(1));
    await expect(one(filter)).resolves.toBeUndefined();
  });

  test.each<[string, object]>([
    ["a field that the type does not have", { nothing: "a" }],
    ["a field that cannot be compared", { content: "a" }],
    ["a list of targets", { related: id(1) }],
    ["a wrong operator", { slug: { gt: "a" } }],
    ["a wrong value of another operator", { slug: { ne: "A" } }],
  ])("returns the error of the server for %s", async (_name, filter) => {
    await expect(one(filter)).rejects.toMatchObject({ status: 400, code: "invalid_parameter" });
  });

  test("returns the error of the server for a wrong value in a list", async () => {
    await expect(list({ where: { slug: "A" } })).rejects.toMatchObject({
      status: 400,
      parameter: "filter[slug][eq]",
    });
  });

  test("adds the tag of the type only if another entry can match later", async () => {
    withoutRelations();
    server.publish(plain(1));
    const unique = await one({ slug: "article-1" });
    expect(unique?.cacheHint?.tags).not.toContain("cmsy:bakery:article");
    const open = await one({ title: "Article 1" });
    expect(open?.cacheHint?.tags).toContain("cmsy:bakery:article");
    const fallback = await one({ slug: "article-1" }, { locale: "sr", fallback: "default" });
    expect(fallback?.cacheHint?.tags).toContain("cmsy:bakery:article");
  });

  test("reads a single type by its name", async () => {
    server.publish(entry(10, "settings", { site_name: "Bakery" }));
    const more = { type: "settings" };
    await expect(one({ id: "settings" }, more)).resolves.toMatchObject({
      id: "settings",
      data: { site_name: "Bakery" },
    });
    await expect(one({ id: id(10) }, more)).resolves.toMatchObject({ id: "settings" });
    await expect(one({ id: id(11) }, more)).resolves.toBeUndefined();
    await expect(one({ id: "other" }, more)).resolves.toBeUndefined();
    await expect(one({ site_name: "x" }, more)).rejects.toThrow("has one entry");
  });

  test("gives included entries in the same flat form", async () => {
    server.publish(entry(2, "author", { name: "Ana", photo: media(7) }));
    server.publish(article(1, { author: ref(2, "author") }));
    const result = await one({ id: id(1) }, { include: ["author"] });
    expect(result?.data).toMatchObject({
      author: { id: id(2), type: "author", name: "Ana", updated_at: "2026-12-20T08:30:00Z" },
    });
    expect(result?.cacheHint?.tags).toEqual([
      "cmsy:bakery",
      `cmsy:bakery:article:${id(1)}`,
      `cmsy:bakery:author:${id(2)}`,
      `cmsy:bakery:_asset:${id(7)}`,
      // The list of related entries does not show hidden targets.
      "cmsy:bakery:article",
    ]);
  });

  test("tags the pictures of rich text and blocks", async () => {
    const html = `<p><img src="${media(5).url}" alt="a"></p>`;
    server.publish(
      article(1, {
        content: html,
        sections: [{ id: id(3), type: "hero", data: { image: media(6), link: null } }],
      }),
    );
    const result = await one({ id: id(1) });
    expect(result?.cacheHint?.tags).toEqual(
      expect.arrayContaining([
        `cmsy:bakery:_asset:${id(5)}`,
        `cmsy:bakery:_asset:${id(6)}`,
        "cmsy:bakery:author",
      ]),
    );
  });

  test("uses tags of types if there are too many precise ones", async () => {
    withoutRelations();
    server.publish(plain(1, { gallery: Array.from({ length: 49 }, (_, i) => media(100 + i)) }));
    const exact = await one({ id: id(1) });
    expect(exact?.cacheHint?.tags).toContain(`cmsy:bakery:_asset:${id(100)}`);
    server.publish(plain(1, { gallery: Array.from({ length: 50 }, (_, i) => media(100 + i)) }));
    const coarse = await one({ id: id(1) });
    expect(coarse?.cacheHint?.tags).toEqual([
      "cmsy:bakery",
      "cmsy:bakery:article",
      "cmsy:bakery:_asset",
    ]);
  });

  test("gives drafts no cache hint, and needs a preview token", async () => {
    server.publish(article(1));
    const draft = await one({ id: id(1) }, { token: PREVIEW_TOKEN, status: "draft" });
    expect(draft?.data).toMatchObject({ status: "draft", published_at: null });
    expect(draft).not.toHaveProperty("cacheHint");
    await expect(one({ id: id(1) }, { status: "draft" })).rejects.toMatchObject({ status: 403 });
  });

  test("returns errors and does not throw", async () => {
    const loader = cmsyLiveLoader(options({ token: "cmsy_pub_wrong" }));
    const result = await loader.loadEntry({ filter: { id: id(1) }, collection: "a" });
    expect(result).toEqual({ error: expect.any(CmsyError) });
    await expect(one({ id: id(1) }, { type: "nothing" })).rejects.toThrow("no content type");
    await expect(one({ id: id(1) }, { tenant: "other" })).rejects.toMatchObject({ status: 404 });
    await expect(one({ slug: undefined })).rejects.toThrow("{ null: true }");
    await expect(one({})).rejects.toThrow("needs an ID or a filter");
  });

  test("reads the schema again when it is old", async () => {
    server.publish(article(1));
    const loader = cmsyLiveLoader(options());
    const load = () => loader.loadEntry({ filter: { id: id(1) }, collection: "a" });
    await load();
    await load();
    expect(server.count("/schema")).toBe(1);
    server.state.schema.content_types[0]!.fields.push(
      field("editor", "relation", { target: "settings" }),
    );
    server.publish(article(1, { editor: null }));
    const result = await load();
    expect(result).toMatchObject({
      cacheHint: { tags: expect.arrayContaining(["cmsy:bakery:settings"]) },
    });
    expect(server.count("/schema")).toBe(2);
  });
});

describe("loadCollection", () => {
  test("makes the parameters", async () => {
    await list({
      where: { color: { in: ["red", "a,b\\c"] }, views: { gte: 2, lt: 9 }, title: "x" },
      sort: ["-title", "views"],
    });
    expect(Object.fromEntries(server.state.requests.at(-1)!.query)).toEqual({
      richtext: "html",
      "filter[color][in]": "red,a\\,b\\\\c",
      "filter[views][gte]": "2",
      "filter[views][lt]": "9",
      "filter[title][eq]": "x",
      sort: "-title,views",
      limit: "100",
    });
  });

  test.each([
    [{ where: { "a]&status": "draft" } }, "wrong field name"],
    [{ where: { title: { "eq]&x[": 1 } } }, "wrong operator"],
    [{ where: { title: {} } }, "is empty"],
    [{ where: { title: ["a"] } }, "wrong value"],
    [{ limit: 0 }, "whole number"],
  ])("refuses %o", async (filter, message) => {
    await expect(list(filter)).rejects.toThrow(message);
    expect(server.count("/content/article")).toBe(0);
  });

  test("answers an empty list for an empty in", async () => {
    server.publish(article(1));
    await expect(list({ where: { id: { in: [] } } })).resolves.toMatchObject({
      entries: [],
      cacheHint: { tags: ["cmsy:bakery", "cmsy:bakery:article"] },
    });
  });

  test("reads more pages for a large limit, and limits the tags of all entries", async () => {
    withoutRelations();
    for (let i = 1; i <= 230; i++) server.publish(plain(i));
    const result = await list({ limit: 205 });
    expect(result.entries).toHaveLength(205);
    const limits = server.state.requests
      .filter((r) => r.path.endsWith("/content/article"))
      .map((r) => r.query.get("limit"));
    expect(limits).toEqual(["100", "100", "5"]);
    expect(merged(result)).toEqual(["cmsy:bakery", "cmsy:bakery:article"]);
    await expect(list()).resolves.toHaveProperty("entries.length", 100);
  });

  test("has precise tags up to the limit", async () => {
    withoutRelations();
    for (let i = 1; i <= 50; i++) server.publish(plain(i));
    expect(merged(await list())).toHaveLength(52);
    server.publish(plain(51));
    expect(merged(await list())).toHaveLength(2);
  });

  test("gives a single type as a list", async () => {
    await expect(list(undefined, { type: "settings" })).resolves.toMatchObject({ entries: [] });
    server.publish(entry(10, "settings", { site_name: "Bakery" }));
    await expect(list(undefined, { type: "settings" })).resolves.toMatchObject({
      entries: [{ id: "settings" }],
    });
  });
});

/** A body like webhookTags gets it: from JSON.parse. */
const webhook = (events: unknown[], more: object = {}): Webhook =>
  JSON.parse(
    JSON.stringify({
      type: "content.changed",
      timestamp: "2026-12-24T10:00:00.000Z",
      data: { tenant: "bakery", events, truncated: false, ...more },
    }),
  );
const entryEvent = (type: "published" | "unpublished" | "deleted", n: number, of = "article") => ({
  type: `entry.${type}`,
  at: "",
  entry: ref(n, of),
  locales: [],
});
const assetEvent = (n: number) => ({ type: "asset.changed", at: "", asset: { id: id(n) } });

const hero = (link: number) => ({
  id: id(30),
  type: "hero",
  data: { heading: "h", image: media(8), link: ref(link, "author") },
});
const picture = (n: number, alt: string) => `<p><img src="${media(n).url}" alt="${alt}"></p>`;

// Entry 1 links to published and to not published targets in all ways.
function website() {
  server.publish(author(2));
  server.publish(
    article(1, {
      author: ref(3, "author"),
      related: [ref(4, "article")],
      cover: media(5),
      content: picture(6, "a"),
      sections: [hero(3)],
    }),
  );
  server.publish(article(10, { author: ref(2, "author") }));
  server.publish(entry(20, "settings", { site_name: "Bakery" }));
}

const found = async (filter: object, more?: Partial<CmsyLiveOptions>) => {
  const result: LiveDataEntry | undefined = await one(filter, more);
  return result && { data: result.data, tags: result.cacheHint!.tags! };
};
const all = async (filter?: object, more?: Partial<CmsyLiveOptions>) => {
  const result = await list(filter, more);
  return { data: result.entries.map((e) => [e.id, e.data]), tags: merged(result) };
};
const answers = async () => {
  const include = { include: ["author", "related", "sections.link"] };
  return [
    await found({ id: id(1) }),
    await found({ id: id(1) }, include),
    await found({ id: id(10) }, include),
    await found({ slug: "article-1" }),
    await found({ title: "Article 1" }),
    await all(),
    await all({ where: { title: "Another" } }),
    await found({ id: "settings" }, { type: "settings" }),
    await all(undefined, include),
    // Filters by a relation. The target can be hidden.
    await all({ where: { author: id(3) } }),
    await all({ where: { author: { null: false } } }, { fields: ["title"] }),
    await all({ where: { author: { ne: id(2) } } }, { fields: ["title"] }),
    await all({ where: { related: { contains: id(4) } } }, { fields: ["title"] }),
    await all({ where: { author: id(2) } }, { fields: ["title"] }),
    await found({ author: id(2) }, { fields: ["title"] }),
  ];
};

const republishAsset = (n: number) => {
  // A new version of the file, in all entries that use it.
  const change = (value: unknown): unknown =>
    JSON.parse(JSON.stringify(value).replaceAll(media(n).url, `${media(n).url}x`));
  server.publish(readEntry(change(article(1, currentFields()))));
};
const currentFields = () => ({
  author: ref(3, "author"),
  related: [ref(4, "article")],
  cover: media(5),
  content: picture(6, "a"),
  sections: [hero(3)],
});

describe("webhookTags", () => {
  test.each([
    [
      webhook([entryEvent("published", 1), entryEvent("deleted", 1)]),
      ["cmsy:bakery:article", `cmsy:bakery:article:${id(1)}`],
    ],
    [webhook([assetEvent(2)]), ["cmsy:bakery:_asset", `cmsy:bakery:_asset:${id(2)}`]],
    [webhook([{ type: "schema.changed", at: "" }]), ["cmsy:bakery"]],
    [webhook([assetEvent(2), { type: "entry.new_kind", at: "" }]), ["cmsy:bakery"]],
    [webhook([entryEvent("published", 1)], { truncated: true }), ["cmsy:bakery"]],
    [{ ...webhook([]), type: "webhook.test" as const }, []],
  ])("gives the tags of %o", (body, tags) => {
    expect(webhookTags(body)).toEqual(tags);
  });

  test("refuses another body", () => {
    expect(() => webhookTags(JSON.parse('{"type":"content.changed"}'))).toThrow("not a webhook");
    expect(() => webhookTags(webhook([], { tenant: "a,b" }))).toThrow("not a webhook");
  });

  test("adds the tag of the target to a filter by a relation", async () => {
    await expect(list({ where: { author: id(3) } })).resolves.toMatchObject({
      entries: [],
      cacheHint: { tags: ["cmsy:bakery", "cmsy:bakery:article", "cmsy:bakery:author"] },
    });
  });

  test("reads the schema again for a new relation field in a filter", async () => {
    const loader = cmsyLiveLoader(options());
    const load = (filter: object) =>
      loader.loadCollection({ filter: entryFilter(filter), collection: "a" });
    await load({});
    server.state.schema.content_types[0]!.fields.push(
      field("editor", "relation", { target: "settings" }),
    );
    await expect(load({ where: { editor: id(1) } })).resolves.toMatchObject({
      cacheHint: { tags: ["cmsy:bakery", "cmsy:bakery:article", "cmsy:bakery:settings"] },
    });
  });

  test.each<[string, () => void, unknown]>([
    [
      "a hidden author is published",
      () => server.publish(author(3)),
      entryEvent("published", 3, "author"),
    ],
    [
      "a hidden related article is published",
      () => server.publish(article(4)),
      entryEvent("published", 4),
    ],
    [
      "an author changes",
      () => server.publish(author(2, "Bo")),
      entryEvent("published", 2, "author"),
    ],
    [
      "an author is unpublished",
      () => server.remove("author", id(2)),
      entryEvent("unpublished", 2, "author"),
    ],
    [
      "an author is deleted",
      () => server.remove("author", id(2)),
      entryEvent("deleted", 2, "author"),
    ],
    [
      "an article changes",
      () => server.publish(article(1, { title: "New" })),
      entryEvent("published", 1),
    ],
    [
      "an article is new",
      () => server.publish(article(11, { title: "Another" })),
      entryEvent("published", 11),
    ],
    ["an article is deleted", () => server.remove("article", id(1)), entryEvent("deleted", 1)],
    [
      "the settings change",
      () => server.publish(entry(20, "settings", { site_name: "New" })),
      entryEvent("published", 20, "settings"),
    ],
    ["a cover changes", () => republishAsset(5), assetEvent(5)],
    ["a picture of rich text changes", () => republishAsset(6), assetEvent(6)],
    ["a picture of a block changes", () => republishAsset(8), assetEvent(8)],
  ])("finds each answer that changes when %s", async (_name, change, event) => {
    website();
    const before = await answers();
    change();
    const after = await answers();
    const tags = webhookTags(webhook([event]));
    let changed = 0;
    before.forEach((answer, i) => {
      // An answer without an entry is not cached.
      if (!answer || JSON.stringify(answer.data) === JSON.stringify(after[i]?.data)) return;
      changed++;
      expect(
        answer.tags.filter((tag) => tags.includes(tag)),
        `answer ${i}`,
      ).not.toEqual([]);
    });
    expect(changed).toBeGreaterThan(0);
  });
});

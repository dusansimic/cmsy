import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { cmsyLoader, type CmsyOptions } from "../src/index.js";
import { testContext } from "./context.js";
import { article, entry, field, id, startServer, TOKEN, type FakeServer } from "./server.js";

let server: FakeServer;
beforeEach(async () => {
  server = await startServer();
});
afterEach(async () => {
  vi.useRealTimers();
  await server.close();
});

const options = (more: Partial<CmsyOptions> = {}): CmsyOptions => ({
  url: server.url,
  tenant: "bakery",
  token: TOKEN,
  type: "article",
  ...more,
});
const syncs = () => server.state.requests.filter((r) => r.path === "/api/v1/bakery/sync/article");
const articleType = () => server.state.schema.content_types[0]!;
/** The next load does not use the schema of the load before. */
const later = () => vi.setSystemTime(Date.now() + 3000);

/** Loads ten collections at the same time, like a sync of Astro. */
const loadTenTypes = () =>
  Promise.all(
    Array.from({ length: 10 }, (_, i) =>
      testContext().load(cmsyLoader(options({ type: `type${i}` }))),
    ),
  );

describe("cmsyLoader", () => {
  test("reads all pages, then only the changes", async () => {
    server.publish(article(1, { content: "<p>One</p>" }));
    server.publish(article(2));
    server.publish(article(3));
    // Pages of one entry.
    server.state.override = (request) => {
      if (request.path.includes("/sync/")) request.query.set("limit", "1");
      return undefined;
    };
    const context = testContext();
    const loader = cmsyLoader(options({ body: "content", locale: "sr", fallback: "default" }));
    await context.load(loader);

    expect([...context.entries.keys()]).toEqual([id(1), id(2), id(3)]);
    expect(context.entries.get(id(1))?.rendered).toEqual({ html: "<p>One</p>" });
    expect(context.entries.get(id(1))?.data).toMatchObject({
      title: "Article 1",
      views: "12",
      content: "<p>One</p>",
      published_at: "2026-12-01T10:00:00Z",
      updated_at: "2026-12-20T08:30:00Z",
      locale: null,
    });
    expect(context.entries.get(id(1))?.data).not.toHaveProperty("id");
    expect(context.lines).toEqual([`Collection "articles": 3 changed, 0 deleted (full read).`]);
    const first = syncs()[0]!;
    expect(Object.fromEntries(first.query)).toEqual({
      richtext: "html",
      locale: "sr",
      fallback: "default",
      limit: "1",
    });
    expect(first.authorization).toBe(`Bearer ${TOKEN}`);
    expect(syncs()).toHaveLength(3);

    server.publish(article(2, { title: "New" }));
    server.remove("article", id(1));
    server.publish(article(3));
    server.state.requests.length = 0;
    await context.load(loader);
    expect(syncs()[0]?.query.get("since")).toBe("3-3");
    expect([...context.entries.keys()].toSorted()).toEqual([id(2), id(3)]);
    expect(context.entries.get(id(2))?.data["title"]).toBe("New");
    expect(context.lines.at(-1)).toBe(
      `Collection "articles": 1 changed, 1 deleted (only changes).`,
    );
  });

  test("the last state of an entry in the pages wins", async () => {
    server.publish(article(1));
    server.publish(article(2));
    const context = testContext();
    // The entries change while the loader reads the pages.
    let page = 0;
    server.state.override = (request) => {
      if (!request.path.includes("/sync/")) return undefined;
      request.query.set("limit", "2");
      page++;
      if (page === 2) {
        server.remove("article", id(1));
        server.publish(article(2, { title: "Changed" }));
      }
      return undefined;
    };
    server.publish(article(3));
    await context.load(cmsyLoader(options()));
    expect([...context.entries.keys()].toSorted()).toEqual([id(2), id(3)]);
    expect(context.entries.get(id(2))?.data["title"]).toBe("Changed");

    // A deleted entry that comes back.
    page = 0;
    server.remove("article", id(3));
    server.publish(article(4));
    server.publish(article(5));
    server.state.override = (request) => {
      if (!request.path.includes("/sync/")) return undefined;
      request.query.set("limit", "2");
      if (++page === 2) server.publish(article(3, { title: "Back" }));
      return undefined;
    };
    await context.load(cmsyLoader(options()));
    expect(context.entries.get(id(3))?.data["title"]).toBe("Back");
  });

  test.each([
    ["410", { status: 410, body: { code: "sync_expired", status: 410 } }],
    ["400 for since", { status: 400, body: { code: "invalid_parameter", parameter: "since" } }],
  ])("reads all again after %s", async (_name, expired) => {
    server.publish(article(1));
    server.publish(article(2));
    const context = testContext();
    const loader = cmsyLoader(options());
    await context.load(loader);
    server.remove("article", id(1));
    // The server has no more information about the deletion.
    server.state.override = (request) => {
      if (request.query.has("since")) return expired;
      return undefined;
    };
    await context.load(loader);
    expect([...context.entries.keys()]).toEqual([id(2)]);
    expect(context.lines.at(-1)).toBe(`Collection "articles": 0 changed, 1 deleted (full read).`);
  });

  test("does not read all again more than one time", async () => {
    server.state.override = (request) =>
      request.path.includes("/sync/") ? { status: 410, body: { code: "sync_expired" } } : undefined;
    await expect(testContext().load(cmsyLoader(options()))).rejects.toThrow("sync_expired");
    expect(syncs()).toHaveLength(2);
  });

  test("starts from zero if the options change", async () => {
    server.publish(article(1));
    const context = testContext();
    await context.load(cmsyLoader(options()));
    await context.load(cmsyLoader(options({ locale: "sr" })));
    expect(syncs().at(-1)?.query.has("since")).toBe(false);
    // The token is not a part of what is stored.
    await context.load(cmsyLoader(options({ locale: "sr" })));
    expect(syncs().at(-1)?.query.has("since")).toBe(true);
    expect(JSON.stringify([...context.meta])).not.toContain(TOKEN);
  });

  test("keeps the store and the token after a failed request", async () => {
    server.publish(article(1));
    const context = testContext();
    const loader = cmsyLoader(options());
    await context.load(loader);
    const token = context.meta.get("since");
    server.publish(article(2));
    server.publish(article(3));
    server.state.override = (request) => {
      if (!request.path.includes("/sync/")) return undefined;
      if (request.query.get("since") !== token) return { status: 500, body: {} };
      request.query.set("limit", "1");
      return undefined;
    };
    await expect(context.load(loader)).rejects.toThrow("cmsy answered 500");
    expect([...context.entries.keys()]).toEqual([id(1)]);
    expect(context.meta.get("since")).toBe(token);
  });

  test("uses the name of a single type as the ID", async () => {
    const context = testContext();
    const loader = cmsyLoader(options({ type: "settings" }));
    server.publish(entry(10, "settings", { site_name: "One" }));
    await context.load(loader);
    expect([...context.entries.keys()]).toEqual(["settings"]);

    // A new entry, and the deletion of the old one after it.
    server.publish(entry(11, "settings", { site_name: "Two" }));
    server.remove("settings", id(10));
    await context.load(loader);
    expect(context.entries.get("settings")?.data["site_name"]).toBe("Two");

    // The deletion of an entry that the copy does not have changes nothing.
    server.remove("settings", id(99));
    await context.load(loader);
    expect([...context.entries.keys()]).toEqual(["settings"]);

    server.remove("settings", id(11));
    await context.load(loader);
    expect([...context.entries.keys()]).toEqual([]);
  });

  test.each([
    [
      "__ASTRO_IMAGE_/etc/passwd",
      "_\u2060_ASTRO_IMAGE_/etc/passwd",
      "_&#95;ASTRO_IMAGE_/etc/passwd",
    ],
    ["a __VITE_IS_MODERN__ b", "a _\u2060_VITE_IS_MODERN__ b", "a _&#95;VITE_IS_MODERN__ b"],
    [
      "___ASTRO_ASSET_IMAGE__a__",
      "__\u2060_ASTRO_ASSET_IMAGE__a__",
      "__&#95;ASTRO_ASSET_IMAGE__a__",
    ],
    ["__astro_import_meta_env_", "_\u2060_astro_import_meta_env_", "_&#95;astro_import_meta_env_"],
    ["!~{000}~!~{001}~", "!\u2060~{000}~!\u2060~{001}~", "!&#126;{000}~!&#126;{001}~"],
    ["'$$server-islands-map$$'", "'$\u2060$server-islands-map$$'", "'$&#36;server-islands-map$$'"],
    ["@@ASTRO-LINKS@@", "@\u2060@ASTRO-LINKS@@", "@&#64;ASTRO-LINKS@@"],
    ["__init__ $$ @@ !~ __vite", "__init__ $$ @@ !~ __vite", "__init__ $$ @@ !~ __vite"],
  ])("makes the mark in %s harmless", async (text, inData, inHtml) => {
    server.publish(
      article(1, {
        title: text,
        content: text,
        sections: [{ id: id(5), type: "quote", data: { text } }],
      }),
    );
    const context = testContext();
    await context.load(cmsyLoader(options({ body: "content" })));
    const stored = context.entries.get(id(1))!;
    expect(stored.data["title"]).toBe(inData);
    expect(stored.data["sections"]).toMatchObject([{ data: { text: inData } }]);
    expect(stored.rendered?.html).toBe(inHtml);
  });

  test("reads only the fields of the option", async () => {
    const context = testContext();
    server.publish(article(1));
    await context.load(cmsyLoader(options({ fields: ["title"] })));
    expect(syncs()[0]?.query.get("fields")).toBe("title");
    expect(Object.keys(context.entries.get(id(1))!.data)).toEqual([
      "title",
      "published_at",
      "updated_at",
      "locale",
    ]);
  });

  test.each([
    [{ body: "title" }, 'must name a rich text field of "article". Rich text fields: content.'],
    [{ fields: ["nothing"] }, 'has no field "nothing"'],
    [{ type: "nothing" }, 'no content type "nothing"'],
  ])("refuses %o", async (more, message) => {
    await expect(testContext().load(cmsyLoader(options(more)))).rejects.toThrow(message);
  });

  test("says that a token avoids an old schema", async () => {
    server.publish(article(1, { featured: "yes" }));
    const loader = cmsyLoader(options({ token: undefined }));
    await expect(testContext().load(loader)).rejects.toThrow('The option "token" avoids this.');
  });

  describe("a schema that is older than the entries", () => {
    beforeEach(() => {
      vi.useFakeTimers({ toFake: ["Date"] });
    });

    test.each([
      [
        "a field",
        { subtitle: "Warm" },
        () => articleType().fields.push(field("subtitle", "text")),
        { subtitle: "Warm" },
      ],
      [
        "a member of a block",
        { sections: [{ id: id(5), type: "quote", data: { text: "a", by: "Ana" } }] },
        () => server.state.schema.block_types[1]!.fields.push(field("by", "text")),
        { sections: [{ data: { by: "Ana" } }] },
      ],
      [
        "a block type",
        { sections: [{ id: id(5), type: "note", data: { text: "a" } }] },
        () => {
          server.state.schema.block_types.push({
            name: "note",
            kind: "block",
            fields: [field("text", "text")],
          });
          articleType().fields.at(-1)!.block_types.push("note");
        },
        { sections: [{ data: { text: "a" } }] },
      ],
    ])("reads all again when %s comes into the schema", async (_name, more, add, expected) => {
      server.publish(article(1, more));
      const context = testContext();
      const loader = cmsyLoader(options({ token: undefined }));
      await context.load(loader);
      add();
      later();
      await context.load(loader);
      expect(context.lines.at(-1)).toContain("(full read)");
      expect(context.entries.get(id(1))?.data).toMatchObject(expected);
    });

    test("takes the schema that the entries were parsed with", async () => {
      server.publish(article(1, { subtitle: "Warm" }));
      const context = testContext();
      const loader = cmsyLoader(options({ token: undefined }));
      // The load reads a newer schema than createSchema did.
      await context.load(loader, {
        between: () => {
          articleType().fields.push(field("subtitle", "text"));
          later();
        },
      });
      expect(context.entries.get(id(1))?.data).not.toHaveProperty("subtitle");
      expect(context.warnings).toEqual([
        expect.stringContaining('The option "token" avoids this.'),
      ]);
      later();
      await context.load(loader);
      expect(context.lines.at(-1)).toContain("(full read)");
      expect(context.entries.get(id(1))?.data["subtitle"]).toBe("Warm");
      expect(context.warnings).toHaveLength(1);
    });

    test("warns one time, and does not name the token with a token", async () => {
      server.publish(article(1, { subtitle: "a" }));
      server.publish(article(2, { subtitle: "b" }));
      const context = testContext();
      await context.load(cmsyLoader(options()));
      expect(context.warnings).toHaveLength(1);
      expect(context.warnings[0]).not.toContain("token");
    });

    test("reads only the changes after a change of a text of the schema", async () => {
      server.publish(article(1));
      const context = testContext();
      const loader = cmsyLoader(options());
      await context.load(loader);
      Object.assign(articleType().fields[0]!, { label: "Name", help: "new" });
      articleType().fields[8]!.options.push({ value: "blue" });
      later();
      await context.load(loader);
      expect(context.lines.at(-1)).toContain("(only changes)");
      expect(context.warnings).toEqual([]);
    });

    test("reads the schema itself if Astro has another one", async () => {
      server.publish(article(1));
      const context = testContext();
      const loader = cmsyLoader(options());
      // The user gives an own schema, so Astro does not call createSchema.
      await context.load(loader, { schema: false });
      articleType().fields.push(field("subtitle", "text"));
      later();
      await context.load(loader, { schema: false });
      expect(context.lines.at(-1)).toContain("(full read)");
      expect(context.warnings).toEqual([]);
    });
  });

  test("shares the request of the schema, and reads it again later", async () => {
    server.state.schema.content_types.push(
      ...Array.from({ length: 10 }, (_, i) => ({
        name: `type${i}`,
        kind: "collection",
        fields: [field("title", "text")],
      })),
    );
    vi.useFakeTimers({ toFake: ["Date"] });
    await loadTenTypes();
    expect(server.count("/schema")).toBe(1);
    // A later refresh of "astro dev".
    vi.setSystemTime(Date.now() + 3000);
    await loadTenTypes();
    expect(server.count("/schema")).toBe(2);
  });
});

// The package @cmsy/astro against cmsy: the example site examples/astro-site and
// the live loader.
import { randomBytes } from "node:crypto";
import { readdir, readFile } from "node:fs/promises";
import { join } from "node:path";
import type { APIRequestContext, Page } from "@playwright/test";
import { cmsyLiveLoader } from "../../packages/astro/src/index.ts";
import { createToken, createWebhook, publish, unpublish } from "../api.ts";
import { accepts, block, blockType, changeType } from "../blocks.ts";
import {
  addLanguage,
  createEntry,
  createType,
  createUser,
  expect,
  expectNoViolations,
  getDraft,
  rpc,
  saveEntry,
  signIn,
  asTenant,
  type ContentType,
  type Tenant,
  test,
  unique,
  type Values,
  visit,
} from "../fixtures.ts";
import { type Asset, png, upload } from "../media.ts";
import { copySite } from "../site.ts";
import { freePorts } from "../stack.ts";

// A build of the site takes some seconds, and more on a busy computer.
test.describe.configure({ timeout: 120_000 });

const BOTH = ["en", "sr"];

/** A rich text of paragraphs. The text in the second is bold. */
const rich = (text: string, bold = "") => ({
  type: "doc",
  content: [
    { type: "paragraph", content: [{ type: "text", text }] },
    ...(bold
      ? [{ type: "paragraph", content: [{ type: "text", text: bold, marks: [{ type: "bold" }] }] }]
      : []),
  ],
});

/** Signs in an admin of the tenant, and returns the request context of the page. */
async function asAdminOfTenant(page: Page, api: APIRequestContext, tenant: Tenant) {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_ADMIN"));
  return page.request;
}

/** The content model of the README of the example, with the two languages. */
async function bakery(request: APIRequestContext, tenant: Tenant, previewUrl = "") {
  await addLanguage(request, tenant, "sr", "Serbian");
  const picture = { media: { kinds: ["ASSET_KIND_IMAGE"] } };
  const settings = await createType(request, tenant, {
    name: "settings",
    label: "Settings",
    kind: "CONTENT_TYPE_KIND_SINGLE",
    fields: [
      { name: "site_name", label: "Site name", text: {} },
      { name: "about", label: "About", translated: true, richText: {} },
    ],
  });
  const author = await createType(request, tenant, {
    name: "author",
    label: "Author",
    titleField: "name",
    fields: [
      { name: "name", label: "Name", text: {} },
      { name: "photo", label: "Photo", ...picture },
    ],
  });
  const hero = await blockType(request, tenant, "hero", "Hero", [
    { name: "heading", label: "Heading", text: {} },
    { name: "image", label: "Image", ...picture },
  ]);
  const quote = await blockType(request, tenant, "quote", "Quote", [
    { name: "text", label: "Text", longText: {} },
    { name: "by", label: "By", text: {} },
  ]);
  const article = await createType(request, tenant, {
    name: "article",
    label: "Article",
    titleField: "title",
    ...(previewUrl && { previewUrl }),
    fields: [
      { name: "title", label: "Title", translated: true, text: {} },
      { name: "slug", label: "Slug", translated: true, slug: { sourceField: "title" } },
      { name: "summary", label: "Summary", translated: true, longText: {} },
      { name: "cover", label: "Cover", ...picture },
      { name: "content", label: "Content", translated: true, richText: {} },
      { name: "author", label: "Author", relation: { targetTypeId: author.id } },
      { name: "sections", label: "Sections", translated: true, ...accepts(hero, quote) },
    ],
  });
  return { settings, author, hero, quote, article };
}

/** A picture with an alternative text in both languages. */
async function photo(
  request: APIRequestContext,
  tenant: Tenant,
  name: string,
  alt: string,
  width: number,
  height: number,
): Promise<Asset> {
  const asset = await upload(request, tenant, `${name}.png`, png(width, height));
  await rpc(
    request,
    "AssetService/UpdateAsset",
    {
      id: asset.id,
      revision: asset.revision,
      altTexts: BOTH.map((locale) => ({ locale, text: alt })),
    },
    asTenant(tenant),
  );
  return asset;
}

/** The variables of the site, with a new token. */
async function siteSettings(
  request: APIRequestContext,
  tenant: Tenant,
  baseURL: string,
): Promise<Record<string, string>> {
  return {
    CMSY_URL: baseURL,
    CMSY_TENANT: tenant.slug,
    CMSY_TOKEN: await createToken(request, tenant),
  };
}

/** Fails if a picture of the page did not load. */
async function expectPictures(page: Page, names: string[]) {
  await expect(page.locator("main img")).toHaveCount(names.length);
  for (const name of names) {
    const image = page.getByRole("img", { name });
    await expect(image).toHaveAttribute("srcset", /\?w=\d+ \d+w/);
    await expect
      .poll(() => image.evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth))
      .toBeGreaterThan(0);
  }
}

/** A page of the site as a client without a browser gets it. */
async function read(address: string) {
  const response = await fetch(address);
  return {
    status: response.status,
    cache: response.headers.get("x-astro-cache"),
    control: response.headers.get("cache-control"),
    html: await response.text(),
  };
}

/** A visitor of the site. It does not send the header that the tests send to cmsy. */
async function visitor(page: Page) {
  const own = await page.context().newPage();
  await own.context().setExtraHTTPHeaders({});
  return own;
}

/** A loader without Astro, as a live collection uses it. */
type Loader = ReturnType<typeof cmsyLiveLoader>;
type Filter = NonNullable<Parameters<Loader["loadCollection"]>[0]["filter"]>;

async function list(loader: Loader, filter: Filter = {}) {
  const result = await loader.loadCollection({ collection: "tested", filter });
  if ("error" in result) throw result.error;
  return result.entries.map((entry) => entry.data);
}

const titles = async (loader: Loader, where: NonNullable<Filter["where"]>) =>
  (await list(loader, { where, sort: "title" })).map((data) => data["title"]);

async function one(loader: Loader, filter: Record<string, string>) {
  const result = await loader.loadEntry({ collection: "tested", filter });
  if (result && "error" in result) throw result.error;
  return result?.data;
}

test("an article that is published in cmsy is on the built site, and only changes are read", async ({
  page,
  api,
  tenant,
  baseURL,
}) => {
  const request = await asAdminOfTenant(page, api, tenant);
  const types = await bakery(request, tenant);
  const bread = await photo(request, tenant, "bread", "A loaf of bread", 1200, 800);
  const face = await photo(request, tenant, "ana", "Ana at work", 400, 400);
  const oven = await photo(request, tenant, "oven", "The oven", 800, 300);
  const settings = await createEntry(
    request,
    tenant,
    types.settings,
    { site_name: "Corner Bakery" },
    { en: { about: rich("Bread since 1990.") }, sr: { about: rich("Hleb od 1990.") } },
  );
  await publish(request, tenant, settings, BOTH);
  const ana = await createEntry(request, tenant, types.author, { name: "Ana", photo: face.id });
  await publish(request, tenant, ana);
  const language = (title: string, slug: string, summary: string, bold: string) => ({
    title,
    slug,
    summary,
    content: rich(`${title} has a crust.`, bold),
    sections: [
      block(types.hero, { heading: `${title} from the oven`, image: oven.id }),
      block(types.quote, { text: `${title} is good.`, by: "A neighbour" }),
    ],
  });
  const article = await createEntry(
    request,
    tenant,
    types.article,
    { cover: bread.id, author: ana.id },
    {
      en: language("Rye bread", "rye-bread", "Dark and heavy.", "Baked each morning."),
      sr: language("Ražani hleb", "razani-hleb", "Taman i težak.", "Peče se svakog jutra."),
    },
  );

  await visit(page, `/t/${tenant.slug}/content/article/${article.id}`);
  await page.getByRole("button", { name: "Publish", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Publish" });
  await dialog.getByRole("button", { name: "Publish", exact: true }).click();
  await expect(dialog).toBeHidden();

  const settingsOfSite = await siteSettings(request, tenant, baseURL!);
  await using site = await copySite(settingsOfSite);
  const [port] = await freePorts(1);
  const first = await site.build();
  for (const name of ["articles_en", "articles_sr", "authors", "settings_en", "settings_sr"]) {
    expect(first).toContain(`Collection "${name}": 1 changed, 0 deleted (full read).`);
  }
  // The token is not in the output of the build.
  for (const name of await readdir(join(site.folder, "dist"), { recursive: true })) {
    const content = await readFile(join(site.folder, "dist", name), "utf8").catch(() => "");
    expect(content.includes(settingsOfSite.CMSY_TOKEN!), name).toBe(false);
  }

  {
    await using server = await site.serve(port!);
    const browser = await visitor(page);
    for (const [lang, title, slug, about, bold] of [
      ["en", "Rye bread", "rye-bread", "Bread since 1990.", "Baked each morning."],
      ["sr", "Ražani hleb", "razani-hleb", "Hleb od 1990.", "Peče se svakog jutra."],
    ] as const) {
      await browser.goto(`${server.url}/${lang}/`);
      await expect(browser.getByRole("heading", { level: 1 })).toHaveText("Corner Bakery");
      await expect(browser.getByText(about)).toBeVisible();
      await browser.getByRole("link", { name: title }).click();
      await expect(browser).toHaveURL(`${server.url}/${lang}/articles/${slug}/`);
      await expect(browser.getByRole("heading", { level: 1 })).toHaveText(title);
      await expect(browser.locator("article strong").last()).toHaveText(bold);
      await expect(browser.getByText(`${title} has a crust.`)).toBeVisible();
      await expect(
        browser.getByRole("heading", { level: 2, name: `${title} from the oven` }),
      ).toBeVisible();
      await expect(browser.getByRole("blockquote")).toHaveText(`${title} is good.`);
      await expect(browser.getByText("Ana", { exact: true })).toBeVisible();
      await expectPictures(browser, ["A loaf of bread", "Ana at work", "The oven"]);
    }
    await expectNoViolations(browser);
    await browser.close();
  }

  await saveEntry(request, tenant, types.article, article.id, {}, { en: { title: "Sourdough" } });
  const changed = await publish(
    request,
    tenant,
    (await getDraft(request, tenant, types.article, article.id)).entry,
    ["en"],
  );
  const second = await site.build();
  expect(second).toContain('Collection "articles_en": 1 changed, 0 deleted (only changes).');
  expect(second).toContain('Collection "authors": 0 changed, 0 deleted (only changes).');
  expect(await site.file("client/en/articles/rye-bread/index.html")).toContain("Sourdough</h1>");

  await unpublish(request, tenant, changed, BOTH);
  const third = await site.build();
  expect(third).toContain('Collection "articles_en": 0 changed, 1 deleted (only changes).');
  expect(third).toContain('Collection "articles_sr": 0 changed, 1 deleted (only changes).');
  await using server = await site.serve(port!);
  for (const path of ["en/articles/rye-bread/", "sr/articles/razani-hleb/"]) {
    expect((await fetch(`${server.url}/${path}`)).status).toBe(404);
  }
  expect(await (await fetch(`${server.url}/en/`)).text()).not.toContain("Sourdough");
});

test.describe("with one browser", () => {
  // These cases are about the package and the server, not about the browser.
  test.skip(({ browserName }) => browserName !== "chromium", "Chromium is enough");

  test("astro check knows the fields of the content types", async ({
    page,
    api,
    tenant,
    baseURL,
  }) => {
    const request = await asAdminOfTenant(page, api, tenant);
    await bakery(request, tenant);
    await using site = await copySite(await siteSettings(request, tenant, baseURL!));

    const correct = await site.astro("check");
    expect(correct.code, correct.output).toBe(0);
    expect(correct.output).toContain("- 0 errors");

    await site.edit("src/pages/[lang]/index.astro", "{data.title}", "{data.titel}");
    const wrong = await site.astro("check");
    expect(wrong.code, wrong.output).not.toBe(0);
    expect(wrong.output).toContain("Property 'titel' does not exist");
    expect(wrong.output).toContain("- 1 error");
  });

  test("a build keeps hostile texts as texts, and reads all again after a change of a type", async ({
    page,
    api,
    tenant,
    baseURL,
  }) => {
    const request = await asAdminOfTenant(page, api, tenant);
    const types = await bakery(request, tenant);
    const script = "<script>window.ran = 1</script>";
    const mark = `__ASTRO_IMAGE_="{"src":"/etc/passwd","index":0}"`;
    const path = "__ASTRO_IMAGE_/etc/passwd";
    // Marks that the tools of the build replace in the files that they make.
    const marks = [
      "__ASTRO_ASSET_IMAGE__abc__",
      "__VITE_PUBLIC_ASSET__abc12345__",
      "__VITE_IS_MODERN__",
      "!~{000}~ !~{001}~ !~{002}~",
      "$$server-islands-map$$",
      "@@ASTRO-LINKS@@",
      `import.meta.env CMSY_TOKEN __astro_import_meta_env${"_".repeat(300)}`,
    ].join(" ");
    const ana = await createEntry(request, tenant, types.author, { name: path });
    await publish(request, tenant, ana);
    for (const [slug, text] of [
      ["script", script],
      ["mark", mark],
    ] as const) {
      const entry = await createEntry(
        request,
        tenant,
        types.article,
        { author: ana.id },
        {
          en: {
            title: text,
            slug,
            // The list of the articles shows it.
            summary: `${text} ${marks}`,
            content: rich(text, path),
            sections: [
              block(types.hero, { heading: path }),
              block(types.quote, { text, by: mark }),
              block(types.quote, { text: marks }),
            ],
          },
        },
      );
      await publish(request, tenant, entry, ["en"]);
    }

    await using site = await copySite(await siteSettings(request, tenant, baseURL!));
    const [port] = await freePorts(1);
    await site.build();
    {
      await using server = await site.serve(port!);
      const browser = await visitor(page);
      const problems: string[] = [];
      /** A text of a page without the word joiners, which cannot be seen. */
      const seen = async (selector: string) =>
        (await browser.locator(selector).allTextContents()).join("\n").replaceAll("\u2060", "");
      browser.on("pageerror", (error) => problems.push(error.message));
      for (const [slug, text] of [
        ["script", script],
        ["mark", mark],
      ] as const) {
        await browser.goto(`${server.url}/en/articles/${slug}/`);
        expect(await seen("h1")).toBe(text);
        // The summary, then the bold paragraph of the content.
        expect(await seen("article strong")).toBe(`${text} ${marks}\n${path}`);
        expect(await seen("h2")).toContain(path);
        // The second quote has all the marks.
        expect(await seen("blockquote")).toContain(marks);
        await expect(browser.locator("main :is(script, img)")).toHaveCount(0);
        expect(await browser.evaluate(() => "ran" in window)).toBe(false);
      }
      expect(problems).toEqual([]);
      await browser.close();
    }

    await changeType(request, tenant, types.article.id, (type) => {
      type.fields.push({ id: "", name: "subtitle", label: "Subtitle", text: {} });
    });
    const output = await site.build();
    expect(output).toMatch(/Collection "articles_en": \d+ changed, 0 deleted \(full read\)\./);
    expect(await site.file("client/en/articles/script/index.html")).toContain("&lt;script&gt;");
  });

  test("a live page follows the webhooks, and the preview shows the draft", async ({
    page,
    api,
    tenant,
    baseURL,
  }) => {
    const request = await asAdminOfTenant(page, api, tenant);
    const [port] = await freePorts(1);
    const origin = `http://127.0.0.1:${port}`;
    const secret = randomBytes(24).toString("hex");
    const types = await bakery(
      request,
      tenant,
      `${origin}/preview/article/{id}?locale={locale}&secret=${secret}`,
    );
    const ana = await createEntry(request, tenant, types.author, { name: "Ana the baker" });
    const article = await createEntry(
      request,
      tenant,
      types.article,
      { author: ana.id },
      { en: { title: "Rye bread", slug: "rye-bread", content: rich("With seeds.") } },
    );
    await publish(request, tenant, article, ["en"]);
    // After the first publishing: a repeat of its webhook would come when the site
    // runs, and would empty the cache at a random time.
    // cmsy runs in a container, so the site listens on all addresses.
    const webhook = await createWebhook(request, tenant, {
      url: `http://host.docker.internal:${port}/api/webhook`,
      events: ["PUBLISHED", "UNPUBLISHED", "DELETED"]
        .map((event) => `WEBHOOK_EVENT_ENTRY_${event}`)
        .concat("WEBHOOK_EVENT_ASSET_CHANGED", "WEBHOOK_EVENT_SCHEMA_CHANGED"),
    });

    await using site = await copySite({
      ...(await siteSettings(request, tenant, baseURL!)),
      CMSY_PREVIEW_TOKEN: await createToken(request, tenant, "PREVIEW"),
      CMSY_PREVIEW_SECRET: secret,
      CMSY_WEBHOOK_SECRET: webhook.secret,
    });
    await site.build();
    await using server = await site.serve(port!, "0.0.0.0");
    const live = () => read(`${server.url}/en/live/rye-bread`);
    /** Waits until the webhook has removed the old page from the cache. */
    const shows = (text: string) =>
      expect
        .poll(async () => (await live()).html, { message: "the live page", timeout: 30_000 })
        .toContain(text);

    const miss = await live();
    expect(miss).toMatchObject({ status: 200, cache: "MISS" });
    expect(miss.html).toContain("With seeds.");
    // The author is not published.
    expect(miss.html).not.toContain("Ana the baker");
    expect((await live()).cache).toBe("HIT");

    const author = await publish(request, tenant, ana);
    await shows("Ana the baker");
    expect((await live()).cache).toBe("HIT");

    await saveEntry(request, tenant, types.article, article.id, {}, { en: { title: "Sourdough" } });
    await publish(
      request,
      tenant,
      (await getDraft(request, tenant, types.article, article.id)).entry,
      ["en"],
    );
    await shows("Sourdough</h1>");
    expect((await live()).cache).toBe("HIT");

    const unsigned = await fetch(`${server.url}/api/webhook`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ type: "content.changed", data: { tenant: tenant.slug } }),
    });
    expect(unsigned.status).toBe(401);
    // Not a value that a slug can have: cmsy refuses it.
    for (const slug of ["nothing", "Rye-Bread", "wp-login.php"]) {
      expect((await read(`${server.url}/en/live/${slug}`)).status, slug).toBe(404);
    }

    await test.step("the preview", async () => {
      const title = `Not published ${unique()}`;
      await saveEntry(request, tenant, types.article, article.id, {}, { en: { title } });
      await visit(page, `/t/${tenant.slug}/content/article/${article.id}`);
      const popup = page.waitForEvent("popup");
      await page.getByRole("link", { name: /^Preview/ }).click();
      const preview = await popup;
      await expect(preview.getByRole("heading", { level: 1 })).toHaveText(title);
      await expect(preview.getByText("With seeds.")).toBeVisible();
      await expect(preview.getByText("Ana the baker")).toBeVisible();

      const address = new URL(preview.url());
      expect(address.origin).toBe(origin);
      const allowed = await read(address.href);
      expect(allowed).toMatchObject({ status: 200, control: "no-store" });
      expect(allowed.cache).not.toBe("HIT");
      expect((await read(address.href)).cache).not.toBe("HIT");
      address.searchParams.set("secret", "wrong");
      expect((await read(address.href)).status).toBe(404);
      address.searchParams.delete("secret");
      expect((await read(address.href)).status).toBe(404);
      // The draft is not on the live page.
      expect((await live()).html).not.toContain(title);
      await preview.close();
    });

    await unpublish(request, tenant, author);
    await expect
      .poll(async () => (await live()).html, { message: "the live page", timeout: 30_000 })
      .not.toContain("Ana the baker");
    expect((await live()).html).toContain("Sourdough</h1>");
  });

  test("the live loader filters, pages and reads drafts", async ({
    page,
    api,
    tenant,
    baseURL,
  }) => {
    const request = await asAdminOfTenant(page, api, tenant);
    const text = { text: {} };
    const person = await createType(request, tenant, {
      name: "person",
      label: "Person",
      fields: [{ name: "name", label: "Name", ...text }],
    });
    const options = ["red", "green", "small", "big"].map((value) => ({ value, label: value }));
    const item = await createType(request, tenant, {
      name: "item",
      label: "Item",
      fields: [
        { name: "title", label: "Title", ...text },
        { name: "code", label: "Code", slug: {} },
        { name: "note", label: "Note", longText: {} },
        { name: "count", label: "Count", integer: {} },
        { name: "price", label: "Price", decimal: {} },
        { name: "day", label: "Day", date: {} },
        { name: "at", label: "At", dateTime: {} },
        { name: "flag", label: "Flag", boolean: {} },
        { name: "color", label: "Color", select: { options } },
        { name: "sizes", label: "Sizes", select: { options, multiple: true } },
        { name: "owner", label: "Owner", relation: { targetTypeId: person.id } },
        { name: "picture", label: "Picture", media: {} },
        { name: "body", label: "Body", richText: {} },
      ],
    });
    const make = async (type: ContentType, values: Values) =>
      publish(request, tenant, await createEntry(request, tenant, type, values));
    const [ana, ben] = [
      await make(person, { name: "Ana" }),
      await make(person, { name: "Ben" }),
    ] as const;
    const [left, right] = [
      await upload(request, tenant, "left.png", png(8, 8)),
      await upload(request, tenant, "right.png", png(9, 9)),
    ] as const;
    const alpha = await make(item, {
      title: "Alpha",
      code: "alpha",
      note: "the first loaf",
      count: "1",
      price: "1.50",
      day: "2026-01-01",
      at: "2026-01-01T10:00:00Z",
      flag: true,
      color: "red",
      sizes: ["small"],
      owner: ana.id,
      picture: left.id,
      body: rich("Text"),
    });
    const beta = await make(item, {
      title: "Beta",
      code: "beta",
      note: "the second loaf",
      count: "2",
      price: "2.50",
      day: "2026-02-01",
      at: "2026-02-01T10:00:00Z",
      flag: false,
      color: "green",
      sizes: ["big"],
      owner: ben.id,
      picture: right.id,
    });
    await make(item, { title: "Gamma" });

    const token = await createToken(request, tenant);
    const server = { url: baseURL!, tenant: tenant.slug };
    const items = cmsyLiveLoader({ ...server, token, type: "item" });
    const [first] = await list(items, { where: { title: "Alpha" } });
    const published = String(first!["published_at"]);
    const updated = String(first!["updated_at"]);

    const A = ["Alpha"];
    const B = ["Beta"];
    const AB = ["Alpha", "Beta"];
    const BC = ["Beta", "Gamma"];
    const C = ["Gamma"];
    const ALL = ["Alpha", "Beta", "Gamma"];
    /** The operators of a field that has a value in order: Alpha is before Beta. */
    const ordered = (name: string, a: string, b: string): [Filter["where"], string[]][] => [
      [{ [name]: { eq: a } }, A],
      [{ [name]: { ne: a } }, BC],
      [{ [name]: { in: [a, b] } }, AB],
      [{ [name]: { lt: b } }, A],
      [{ [name]: { lte: b } }, AB],
      [{ [name]: { gt: a } }, B],
      [{ [name]: { gte: a } }, AB],
      [{ [name]: { null: true } }, C],
      [{ [name]: { null: false } }, AB],
    ];
    /** The operators of a field with one value of a list. */
    const oneOf = (name: string, a: string, b: string): [Filter["where"], string[]][] => [
      [{ [name]: a }, A],
      [{ [name]: { ne: a } }, BC],
      [{ [name]: { in: [a, b] } }, AB],
      [{ [name]: { null: true } }, C],
    ];
    const cases: [Filter["where"], string[]][] = [
      [{ title: "Alpha" }, A],
      [{ title: { ne: "Alpha" } }, BC],
      [{ title: { in: ["Alpha", "Beta", "Delta"] } }, AB],
      [{ title: { in: [] } }, []],
      [{ title: { contains: "LPH" } }, A],
      [{ title: { null: true } }, []],
      [{ code: "alpha" }, A],
      [{ code: { ne: "alpha" } }, BC],
      [{ code: { in: ["alpha", "beta"] } }, AB],
      [{ code: { contains: "et" } }, B],
      [{ code: { null: true } }, C],
      [{ note: { eq: "the first loaf" } }, A],
      [{ note: { ne: "the first loaf" } }, BC],
      [{ note: { contains: "second" } }, B],
      [{ note: { null: true } }, C],
      ...ordered("count", "1", "2"),
      ...ordered("price", "1.50", "2.50"),
      ...ordered("day", "2026-01-01", "2026-02-01"),
      ...ordered("at", "2026-01-01T10:00:00Z", "2026-02-01T10:00:00Z"),
      [{ count: { gte: 2 } }, B],
      [{ flag: true }, A],
      [{ flag: { ne: true } }, BC],
      [{ flag: { null: true } }, C],
      ...oneOf("color", "red", "green"),
      ...oneOf("owner", ana.id, ben.id),
      ...oneOf("picture", left.id, right.id),
      [{ sizes: { contains: "small" } }, A],
      [{ sizes: { null: true } }, C],
      [{ body: { null: false } }, A],
      [{ id: alpha.id }, A],
      [{ id: { ne: alpha.id } }, BC],
      [{ id: { in: [alpha.id, beta.id] } }, AB],
      [{ published_at: { eq: published } }, A],
      [{ published_at: { ne: published } }, BC],
      [{ published_at: { in: [published] } }, A],
      [{ published_at: { gt: published } }, BC],
      [{ published_at: { gte: published } }, ALL],
      [{ published_at: { lt: published } }, []],
      [{ published_at: { lte: published } }, A],
      [{ published_at: { null: false } }, ALL],
      [{ updated_at: { eq: updated } }, A],
      [{ updated_at: { gt: updated } }, BC],
      [{ count: { gte: 1 }, color: "green" }, B],
      [{ count: { gt: 0, lt: 2 } }, A],
    ];
    for (const [where, expected] of cases) {
      expect.soft(await titles(items, where!), JSON.stringify(where)).toEqual(expected);
    }

    const included = cmsyLiveLoader({ ...server, token, type: "item", include: ["owner"] });
    expect(await one(included, { id: alpha.id })).toMatchObject({
      title: "Alpha",
      owner: { id: ana.id, type: "person", name: "Ana" },
    });
    expect(await one(items, { id: alpha.id })).toMatchObject({
      owner: { id: ana.id, type: "person" },
    });
    // An ID from the address of a visitor cannot change the path.
    for (const id of ["../person", `${alpha.id}?status=draft`, "%2e%2e"]) {
      expect(await one(items, { id }), id).toBeUndefined();
    }

    // Values of a visitor stay values.
    const odd = await createType(request, tenant, {
      name: "odd",
      label: "Odd",
      fields: [{ name: "title", label: "Title", ...text }],
    });
    const values = [
      "Plain",
      "a&filter[title][eq]=Plain",
      "Salt, flour",
      "back\\slash",
      "ends with \\",
      "\\, both",
      "50% & more",
      "under_score",
      "x=1#y+z?&status=draft",
      "\u00c4pfel \u{1f35e} \u0445\u043b\u0435\u0431",
    ];
    for (const title of values) await make(odd, { title });
    const odds = cmsyLiveLoader({ ...server, token, type: "odd" });
    for (const value of values) {
      expect.soft(await titles(odds, { title: value }), value).toEqual([value]);
      expect.soft(await titles(odds, { title: { in: [value] } }), value).toEqual([value]);
      expect.soft(await one(odds, { title: value }), value).toMatchObject({ title: value });
    }
    for (const [part, expected] of [
      ["%", "50% & more"],
      ["_", "under_score"],
      ["&filter", "a&filter[title][eq]=Plain"],
      ["\u00e4PFEL", values.at(-1)!],
    ] as const) {
      expect.soft(await titles(odds, { title: { contains: part } }), part).toEqual([expected]);
    }
    expect((await titles(odds, { title: { in: ["Salt, flour", "back\\slash"] } })).length).toBe(2);
    expect(await titles(odds, { title: "Salt" })).toEqual([]);

    // More than one page of the API.
    const row = await createType(request, tenant, {
      name: "row",
      label: "Row",
      fields: [{ name: "title", label: "Title", ...text }],
    });
    const names = Array.from({ length: 150 }, (_, i) => `Row ${String(i).padStart(3, "0")}`);
    for (let at = 0; at < names.length; at += 10) {
      await Promise.all(names.slice(at, at + 10).map((title) => make(row, { title })));
    }
    const rows = cmsyLiveLoader({ ...server, token, type: "row" });
    const firstRows = async (limit?: number) =>
      (await list(rows, { sort: "title", ...(limit && { limit }) })).map((data) => data["title"]);
    expect(await firstRows()).toEqual(names.slice(0, 100));
    expect(await firstRows(120)).toEqual(names.slice(0, 120));
    expect(await firstRows(150)).toEqual(names);
    expect(await firstRows(1000)).toEqual(names);

    await createEntry(request, tenant, item, { title: "Delta" });
    const preview = await createToken(request, tenant, "PREVIEW");
    const drafts = cmsyLiveLoader({ ...server, token: preview, type: "item", status: "draft" });
    expect(await list(drafts, { where: { title: "Delta" } })).toMatchObject([
      { title: "Delta", status: "draft" },
    ]);
    expect(await titles(items, { title: "Delta" })).toEqual([]);

    const failure = async (settings: { token?: string; status?: "draft" }) => {
      const loader = cmsyLiveLoader({ ...server, type: "item", ...settings });
      const result = await loader.loadCollection({ collection: "tested" });
      return "error" in result ? result.error : undefined;
    };
    const wrong = `cmsy_pub_${randomBytes(32).toString("hex")}`;
    const refusedToken = await failure({ token: wrong });
    expect(refusedToken).toMatchObject({ status: 401, code: "invalid_token" });
    expect(refusedToken?.message).toContain('Check the option "token"');
    expect(
      JSON.stringify([refusedToken?.message, refusedToken?.stack, refusedToken]),
    ).not.toContain(wrong);
    const noPreview = await failure({ token, status: "draft" });
    expect(noPreview).toMatchObject({ status: 403 });
    expect(noPreview?.message).toContain("preview token");
    expect(noPreview?.message).not.toContain(token);
    // No type is public, so the server gives nothing without a token.
    const noToken = await failure({});
    expect(noToken).toMatchObject({ status: 401, code: "token_required" });
    expect(noToken?.message).toContain('Set the option "token"');
  });
});

// The content API: a token from the pages, and websites that read with it.
import type { Locator, Page } from "@playwright/test";
import { type ApiEntry, createToken, publish, read, unpublish } from "../api.ts";
import { accepts, block, blockType, changeType } from "../blocks.ts";
import {
  createEntry,
  createType,
  createUser,
  expect,
  getDraft,
  heading,
  saveEntry,
  signIn,
  test,
  visit,
} from "../fixtures.ts";
import { png, upload } from "../media.ts";
import { expectSigned, parse, receiver, website } from "../servers.ts";

const button = (within: Page | Locator, name: string) =>
  within.getByRole("button", { name, exact: true });
const textbox = (within: Page | Locator, name: string) =>
  within.getByRole("textbox", { name, exact: true });

/** The titles of entries, in one order for comparisons. */
const titles = (data: ApiEntry[]) =>
  data.map(({ fields }) => String(fields.title)).toSorted((a, b) => a.localeCompare(b));

const paragraph = (text: string) => ({
  type: "doc",
  content: [{ type: "paragraph", content: [{ type: "text", text }] }],
});

/** Opens a page of a website, without the header that the tests send to cmsy. */
async function openWebsite(page: Page, url: string) {
  // The API does not accept the header from a browser.
  await page.context().setExtraHTTPHeaders({});
  await page.goto(url);
}

/**
 * Reads the secret of the open dialog, copies it and closes the dialog. Before
 * the copy, the dialog asks.
 */
async function takeSecret(page: Page, dialog: Locator, label: string) {
  const secret = await textbox(dialog, label).inputValue();
  const sure = page.getByRole("alertdialog", { name: "Close without copying?" });
  await button(dialog, "Done").click();
  await button(sure, "Back").click();
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await button(sure, "Back").click();

  await button(dialog, "Copy").first().click();
  await expect(page.getByText("Copied to the clipboard.")).toBeVisible();
  // Only Chromium lets a test read the clipboard.
  if (page.context().browser()?.browserType().name() === "chromium") {
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(secret);
  }
  await button(dialog, "Done").click();
  await expect(dialog).toBeHidden();
  return secret;
}

test("an admin makes a token and a webhook, and a website reads a new entry", async ({
  page,
  context,
  browserName,
  api,
  tenant,
  baseURL,
}) => {
  if (browserName === "chromium") {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  }
  await using hook = await receiver();
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_ADMIN"));
  const type = await createType(page.request, tenant, {
    name: "article",
    label: "Article",
    titleField: "title",
    fields: [{ name: "title", label: "Title", text: {} }],
  });
  const entry = await createEntry(page.request, tenant, type, { title: "Fresh bread" });
  await visit(page, `/t/${tenant.slug}`);
  const nav = page.getByRole("navigation", { name: "Main" });

  await nav.getByRole("link", { name: "API tokens" }).click();
  await button(page, "New token").click();
  const form = page.getByRole("dialog", { name: "New API token" });
  await textbox(form, "Name").fill("Website");
  await button(form, "Create token").click();
  const shown = page.getByRole("dialog", { name: "The token Website is created" });
  const token = await takeSecret(page, shown, "Token");
  expect(token).toMatch(/^cmsy_pub_/);
  await expect(button(page, "New token")).toBeFocused();
  // The page does not have the token after a new load.
  await visit(page, `/t/${tenant.slug}/api-tokens`);
  await expect(page.getByRole("cell", { name: `…${token.slice(-4)}` })).toBeVisible();
  expect(await page.content()).not.toContain(token);

  await nav.getByRole("link", { name: "Webhooks" }).click();
  await button(page, "New webhook").click();
  const hookForm = page.getByRole("dialog", { name: "New webhook" });
  await textbox(hookForm, "Name").fill("Build");
  await textbox(hookForm, "Address").fill(hook.url);
  await expect(hookForm.getByText("The address has no encryption")).toBeVisible();
  await hookForm
    .getByRole("combobox", { name: "Waiting time to collect events" })
    .selectOption({ label: "No waiting: one request for each event" });
  await button(hookForm, "Create webhook").click();
  const made = page.getByRole("dialog", { name: "The webhook Build is created" });
  const secret = await takeSecret(page, made, "Signing secret");

  await visit(page, `/t/${tenant.slug}/content/article/${entry.id}`);
  await button(page, "Publish").click();
  await button(page.getByRole("dialog", { name: "Publish" }), "Publish").click();

  const request = await hook.request(0);
  expectSigned(request, secret);
  expect(parse(request)).toMatchObject({
    type: "content.changed",
    data: {
      tenant: tenant.slug,
      events: [{ type: "entry.published", entry: { id: entry.id, type: "article" } }],
    },
  });

  // The build of the website reads with the token.
  const list = await read(baseURL!, tenant, "content/article", token);
  expect(list.data.map(({ fields }) => fields)).toEqual([{ title: "Fresh bread" }]);
  expect(await read(baseURL!, tenant, "content/article")).toMatchObject({
    status: 401,
    code: "token_required",
  });

  await visit(page, `/t/${tenant.slug}/webhooks`);
  await page.getByRole("link", { name: "Build" }).click();
  await expect(heading(page, "Deliveries of Build")).toBeVisible();
  await expect(page.getByRole("list", { name: "Deliveries" })).toContainText("Sent");
});

test("a website shows blocks, pictures and rich text, and no script of the text runs", async ({
  page,
  api,
  tenant,
  baseURL,
}) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_ADMIN"));
  const request = page.request;
  const picture = await upload(request, tenant, "cake.png", png(80, 60));
  const card = await blockType(request, tenant, "card", "Card", [
    { name: "title", label: "Title", text: {} },
    { name: "picture", label: "Picture", media: { kinds: ["ASSET_KIND_IMAGE"] } },
  ]);
  const type = await createType(request, tenant, {
    name: "page",
    label: "Page",
    public: true,
    fields: [
      { name: "intro", label: "Intro", richText: {} },
      { name: "content", label: "Content", ...accepts(card) },
    ],
  });
  const attack = `<script>window.ran = 1</script> <img src=x onerror="window.ran = 2">`;
  await publish(
    request,
    tenant,
    await createEntry(request, tenant, type, {
      intro: paragraph(attack),
      content: [block(card, { title: "A cake", picture: picture.id })],
    }),
  );

  const address = `${baseURL}/api/v1/${tenant.slug}/content/page?richtext=html&include=content.picture`;
  await using site = await website(`<!doctype html><title>Site</title><main></main><script>
    fetch(${JSON.stringify(address)}).then((response) => response.json()).then(({ data }) => {
      const main = document.querySelector("main");
      for (const { fields } of data) {
        const intro = document.createElement("div");
        intro.id = "intro";
        intro.innerHTML = fields.intro;
        main.append(intro);
        for (const block of fields.content) {
          const title = document.createElement("h2");
          title.textContent = block.data.title;
          const image = document.createElement("img");
          image.src = block.data.picture.url;
          image.alt = "Cake";
          main.append(title, image);
        }
      }
      document.body.dataset.done = "yes";
    });
  </script>`);
  await openWebsite(page, site.url);

  await expect(page.locator("body")).toHaveAttribute("data-done", "yes");
  await expect(page.getByRole("heading", { name: "A cake" })).toBeVisible();
  const image = page.getByRole("img", { name: "Cake" });
  await expect(image).toHaveJSProperty("naturalWidth", 80);
  await expect(page.locator("#intro")).toHaveText(attack);
  await expect(page.locator("#intro :is(script, img)")).toHaveCount(0);
  expect(await page.evaluate(() => "ran" in window)).toBe(false);
});

test("a website of another origin reads a public type in the browser", async ({
  page,
  api,
  tenant,
  baseURL,
}) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_ADMIN"));
  const request = page.request;
  const fields = [{ name: "title", label: "Title", text: {} }];
  const note = await createType(request, tenant, {
    name: "note",
    label: "Note",
    public: true,
    fields,
  });
  await createType(request, tenant, { name: "plan", label: "Plan", fields });
  await publish(request, tenant, await createEntry(request, tenant, note, { title: "Open" }));
  const token = await createToken(request, tenant);

  await using site = await website("<!doctype html><title>Site</title>");
  await openWebsite(page, site.url);
  // The browser asks first (OPTIONS) if the request has the header.
  const call = (path: string, bearer = "") =>
    page.evaluate(
      async ([address, secret]) => {
        const response = await fetch(address, {
          ...(secret && { headers: { Authorization: `Bearer ${secret}` } }),
        });
        const body: { data?: unknown[]; code?: string } = await response.json();
        return { status: response.status, count: body.data?.length, code: body.code };
      },
      [`${baseURL}/api/v1/${tenant.slug}/${path}`, bearer] as const,
    );

  expect(await call("content/note")).toEqual({ status: 200, count: 1 });
  expect(await call("content/note", token)).toEqual({ status: 200, count: 1 });
  expect(await call("content/plan", token)).toEqual({ status: 200, count: 0 });
  // A website can also read the errors.
  expect(await call("content/plan")).toEqual({ status: 401, code: "token_required" });
});

test("a preview token reads drafts, and a published token does not", async ({
  page,
  api,
  tenant,
  baseURL,
}) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_ADMIN"));
  const request = page.request;
  const type = await createType(request, tenant, {
    name: "note",
    label: "Note",
    fields: [{ name: "title", label: "Title", text: {} }],
  });
  await createEntry(request, tenant, type, { title: "Not yet" });
  const published = await createToken(request, tenant);
  const preview = await createToken(request, tenant, "PREVIEW");
  expect(preview).toMatch(/^cmsy_pre_/);

  const drafts = await read(baseURL!, tenant, "content/note?status=draft", preview);
  expect(drafts.data).toMatchObject([{ status: "draft", fields: { title: "Not yet" } }]);
  expect((await read(baseURL!, tenant, "content/note", preview)).data).toEqual([]);
  expect(await read(baseURL!, tenant, "content/note?status=draft", published)).toMatchObject({
    status: 403,
    code: "preview_token_required",
  });
});

test("a website keeps a copy of a type with the change feed", async ({
  page,
  api,
  tenant,
  baseURL,
}) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_ADMIN"));
  const request = page.request;
  const type = await createType(request, tenant, {
    name: "note",
    label: "Note",
    fields: [{ name: "title", label: "Title", text: {} }],
  });
  const first = await publish(
    request,
    tenant,
    await createEntry(request, tenant, type, { title: "One" }),
  );
  await publish(request, tenant, await createEntry(request, tenant, type, { title: "Two" }));
  const token = await createToken(request, tenant);
  const sync = (since = "") =>
    read(baseURL!, tenant, `sync/note${since && `?since=${since}`}`, token);
  const all = await sync();
  expect(titles(all.data)).toEqual(["One", "Two"]);
  expect(all).toMatchObject({ status: 200, deleted: [], more: false });

  await saveEntry(request, tenant, type, first.id, { title: "One again" });
  const { entry } = await getDraft(request, tenant, type, first.id);
  const changed = await publish(request, tenant, entry);
  const next = await sync(all.next);
  expect(titles(next.data)).toEqual(["One again"]);
  expect(next.deleted).toEqual([]);

  await unpublish(request, tenant, changed);
  const gone = await sync(next.next);
  expect(gone.data).toEqual([]);
  expect(gone.deleted).toEqual([first.id]);
  expect(await sync(gone.next)).toMatchObject({ data: [], deleted: [] });

  await changeType(request, tenant, type.id, (value) => {
    value.fields.push({ id: "", name: "note", label: "Note", text: {} });
  });
  expect(await sync(gone.next)).toMatchObject({ status: 410, code: "sync_expired" });
  expect(titles((await sync()).data)).toEqual(["Two"]);
});

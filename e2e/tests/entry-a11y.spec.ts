// Accessibility checks of the pages and dialogs of entries.
import { randomUUID } from "node:crypto";
import type { APIRequestContext, Page } from "@playwright/test";
import {
  addLanguage,
  asTenant,
  createEntry,
  createType,
  createUser,
  expect,
  expectDialog,
  expectPage,
  rpc,
  saveEntry,
  signIn,
  type Tenant,
  test,
} from "../fixtures.ts";

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true });
const dialog = (page: Page, name: string) => page.getByRole("dialog", { name });
const alertDialog = (page: Page, name: string) => page.getByRole("alertdialog", { name });

type Call = "SetReady" | "SendBack" | "PublishEntry";

const act = (
  request: APIRequestContext,
  tenant: Tenant,
  method: Call,
  entry: { id: string; revision: string },
  data: object,
) =>
  rpc<{ entry: { id: string; revision: string } }>(
    request,
    `EntryService/${method}`,
    { id: entry.id, revision: entry.revision, ...data },
    asTenant(tenant),
  );

/** An editor, two types and two languages. */
async function setup(page: Page, api: APIRequestContext, tenant: Tenant) {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const request = page.request;
  const author = await createType(request, tenant, {
    name: "author",
    label: "Author",
    titleField: "name",
    fields: [{ name: "name", label: "Name", text: {} }],
  });
  const options = [
    { value: "red", label: "Red" },
    { value: "blue", label: "Blue" },
  ];
  const post = await createType(request, tenant, {
    name: "post",
    label: "Post",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", required: true, translated: true, text: {} },
      { name: "address", label: "Address", translated: true, slug: { sourceField: "title" } },
      { name: "body", label: "Body", translated: true, richText: {} },
      { name: "intro", label: "Intro", help: "Shown in lists.", longText: {} },
      { name: "stock", label: "Stock", integer: {} },
      { name: "price", label: "Price", required: true, decimal: {} },
      { name: "live", label: "Live", boolean: {} },
      { name: "released", label: "Released", date: {} },
      { name: "checked", label: "Checked", dateTime: {} },
      { name: "color", label: "Color", select: { options } },
      { name: "colors", label: "Colors", select: { options, multiple: true } },
      { name: "author", label: "Author", relation: { targetTypeId: author.id } },
      { name: "others", label: "Others", relation: { targetTypeId: author.id, multiple: true } },
    ],
  });
  await addLanguage(request, tenant, "sr", "Serbian");
  const ann = await createEntry(request, tenant, author, { name: "Ann" });
  const full = await createEntry(
    request,
    tenant,
    post,
    { price: "2.5", live: true, colors: ["red"], author: ann.id, others: [ann.id] },
    {
      en: {
        title: "A full entry with a long title that has to wrap on a small screen",
        address: "full",
        body: {
          type: "doc",
          content: [
            { type: "heading", attrs: { level: 2 }, content: [{ type: "text", text: "Head" }] },
            {
              type: "paragraph",
              content: [
                {
                  type: "text",
                  text: "https://example.com/a-very-long-address-without-a-space-in-it",
                  marks: [{ type: "link", attrs: { href: "https://example.com" } }],
                },
              ],
            },
            { type: "codeBlock", content: [{ type: "text", text: "x".repeat(80) }] },
          ],
        },
      },
      sr: { title: "Ceo unos" },
    },
  );
  return { author, post, ann, full, home: `/t/${tenant.slug}` };
}

test("the pages of entries have no accessibility violations", async ({ page, api, tenant }) => {
  // Many pages, each in two themes.
  test.slow();
  const { post, full, home } = await setup(page, api, tenant);
  const request = page.request;

  await expectPage(page, `${home}/review`, page.getByText("Nothing to review"));
  await expectPage(page, `${home}/sent-back`, page.getByText("Nothing was sent back"));

  const ready = await createEntry(request, tenant, post, {}, { en: { title: "Ready one" } });
  await act(request, tenant, "SetReady", ready, { ready: true });
  const back = await createEntry(request, tenant, post, {}, { en: { title: "Back one" } });
  const marked = await act(request, tenant, "SetReady", back, { ready: true });
  await act(request, tenant, "SendBack", marked.entry, { note: "Add the price." });
  await act(request, tenant, "PublishEntry", full, { locales: ["en"] });

  const link = (name: string) => page.getByRole("link", { name, exact: true });
  await expectPage(page, home, page.getByRole("link", { name: /^Review \(1\)/ }).first());
  await expectPage(page, `${home}/review`, link("Ready one"));
  await expectPage(page, `${home}/sent-back`, link("Back one"));
  await expectPage(page, `${home}/content/post`, link("Ready one"));
  await expectPage(page, `${home}/content/post?q=nothing`, page.getByRole("searchbox"));
  const title = page.getByRole("textbox", { name: /^Title/ });
  await expectPage(page, `${home}/content/post/new`, title);
  await expectPage(page, `${home}/content/post/${full.id}`, title);
  await expectPage(page, `${home}/content/post/${back.id}`, page.getByText("Add the price."));
  await expectPage(page, `${home}/content/post/${full.id}?lang=sr`, title);
  await expectPage(
    page,
    `${home}/content/post/${randomUUID()}`,
    page.getByRole("link", { name: "All content" }),
  );
});

test("the dialogs of entries have no accessibility violations", async ({ page, api, tenant }) => {
  test.slow();
  const { post, ann, full, home } = await setup(page, api, tenant);
  const request = page.request;
  // A page with edits asks before it closes.
  page.on("dialog", (question) => void question.accept());
  const address = `${home}/content/post/${full.id}`;
  const title = page.getByRole("textbox", { name: /^Title/ });
  const loaded = () => expect(title).toBeVisible();

  await expectDialog(page, address, dialog(page, "Choose entry: Author"), async () => {
    await button(page, "Change entry: Author").click();
    await expect(page.getByRole("dialog").getByRole("button", { name: /^Ann/ })).toBeVisible();
  });
  await expectDialog(page, address, dialog(page, "Link"), async () => {
    await button(page, "Link").click();
    const box = dialog(page, "Link").getByRole("textbox", { name: "Address" });
    await box.fill("javascript:no");
    await box.press("Enter");
    await expect(dialog(page, "Link").getByText(/^Use an address/)).toBeVisible();
  });

  const missing = await createEntry(request, tenant, post, {}, { en: {}, sr: {} });
  await expectDialog(
    page,
    `${home}/content/post/${missing.id}`,
    dialog(page, "Publish"),
    async () => {
      await button(page, "Publish").click();
      await expect(button(page, "Price: Enter a value.")).toBeVisible();
    },
  );

  await act(request, tenant, "PublishEntry", full, { locales: ["en"] });
  await expectDialog(page, address, page.getByRole("dialog", { name: /^Unpublish/ }), () =>
    button(page, "Unpublish").click(),
  );

  const ready = await createEntry(request, tenant, post, {}, { en: { title: "Ready one" } });
  await act(request, tenant, "SetReady", ready, { ready: true });
  await expectDialog(
    page,
    `${home}/content/post/${ready.id}`,
    page.getByRole("dialog", { name: /^Send back/ }),
    () => button(page, "Send back").click(),
  );

  await expectDialog(
    page,
    `${home}/content/author/${ann.id}`,
    dialog(page, "Delete this entry?"),
    async () => {
      await button(page, "Delete").click();
      await button(page, "Delete entry").click();
      await expect(page.getByText("2 links go to this entry")).toBeVisible();
    },
  );

  // Each theme needs its own entry, because edits stay in the tab.
  const fresh = async () => {
    const entry = await createEntry(request, tenant, post, {}, { en: { title: "Fresh" } });
    return `${home}/content/post/${entry.id}`;
  };
  await expectDialog(page, fresh, dialog(page, "Somebody else saved this entry"), async () => {
    await loaded();
    const id = page.url().split("/").at(-1)!;
    // Somebody else saves the same value first.
    await page.route(
      "**/rpc/cmsy.v1.EntryService/SaveEntry",
      async (route) => {
        await saveEntry(request, tenant, post, id, {}, { en: { title: "Theirs" } });
        await route.continue();
      },
      { times: 1 },
    );
    await title.fill("Mine");
  });

  await page.route("**/rpc/cmsy.v1.EntryService/SaveEntry", (route) =>
    route.fulfill({
      status: 403,
      contentType: "application/json",
      body: JSON.stringify({ code: "permission_denied" }),
    }),
  );
  await expectDialog(page, fresh, alertDialog(page, "Leave without saving?"), async () => {
    await title.fill("Mine");
    await page.getByRole("link", { name: "All entries: Post" }).click();
  });
  await expectDialog(page, fresh, alertDialog(page, "Sign out without saving?"), async () => {
    await title.fill("Mine");
    await button(page, "Sign out").click();
  });
});

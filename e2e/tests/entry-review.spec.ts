// The way of an entry from the writer to the website.
import type { Page } from "@playwright/test";
import {
  addLanguage,
  createEntry,
  createType,
  createUser,
  entryId,
  expect,
  expectSaved,
  getDraft,
  heading,
  refused,
  rpc,
  saveState,
  session,
  signIn,
  test,
  visit,
} from "../fixtures.ts";

const navigation = (page: Page) => page.getByRole("navigation", { name: "Main" });
const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true });
const title = (page: Page) => page.getByRole("textbox", { name: /^Title/ });

const article = {
  name: "article",
  label: "Article",
  titleField: "title",
  fields: [{ name: "title", label: "Title", required: true, translated: true, text: {} }],
};

test("a writer writes, an editor sends back and publishes one language", async ({
  page,
  api,
  tenant,
  browser,
}) => {
  const writer = await createUser(api, tenant);
  const { page: editor, user: boss } = await session(browser, api, tenant, "ROLE_EDITOR");
  await createType(editor.request, tenant, article);
  await addLanguage(editor.request, tenant, "sr", "Serbian");
  await signIn(page, tenant, writer);
  const home = `/t/${tenant.slug}`;

  await visit(page, home);
  await page.getByRole("link", { name: "Article" }).click();
  await page.getByRole("link", { name: "New entry" }).click();
  await title(page).fill("Rye bread");
  await expectSaved(page);
  await page.getByRole("tab", { name: /Serbian/ }).click();
  await button(page, "Add empty translation").click();
  await title(page).fill("Raženi hleb");
  await expectSaved(page);
  await button(page, "Mark as ready").click();
  await expect(page.getByText("The draft is marked as ready for review.")).toBeVisible();
  await expect(page.getByText("This draft is ready for review")).toBeVisible();

  await visit(editor, home);
  await expect(navigation(editor).getByRole("link", { name: "Review (1)" })).toBeVisible();
  await editor.getByRole("link", { name: "1 draft is ready for review" }).click();
  const ready = editor.getByRole("list", { name: "Ready for review" }).getByRole("listitem");
  await expect(ready).toHaveCount(1);
  await expect(ready).toContainText(`Marked by ${writer.name}`);
  await ready.getByRole("link", { name: "Rye bread" }).click();
  await button(editor, "Send back").click();
  const back = editor.getByRole("dialog", { name: "Send back" });
  await back.getByLabel("Note").fill("Write “Rye loaf”.");
  await back.getByRole("button", { name: "Send back" }).click();
  await expect(editor.getByText("The draft is sent back.")).toBeVisible();
  await expect(navigation(editor).getByRole("link", { name: "Review", exact: true })).toBeVisible();

  await visit(page, home);
  await expect(navigation(page).getByRole("link", { name: "Sent back (1)" })).toBeVisible();
  await page.getByRole("link", { name: "1 draft was sent back to you" }).click();
  const sent = page.getByRole("list", { name: "Sent back" }).getByRole("listitem");
  await expect(sent).toContainText(`Sent back by ${boss.name}`);
  await expect(sent).toContainText("Write “Rye loaf”.");
  await sent.getByRole("link", { name: "Rye bread" }).click();
  const note = page.getByRole("alert").filter({ hasText: `Sent back by ${boss.name}` });
  await expect(note).toContainText("Write “Rye loaf”.");
  await page.getByRole("tab", { name: /^en \(default\)/ }).click();
  await title(page).fill("Rye loaf");
  await expectSaved(page);
  await button(page, "Mark as ready").click();
  await expect(page.getByText("This draft is ready for review")).toBeVisible();
  await expect(note).toBeHidden();

  await navigation(editor)
    .getByRole("link", { name: /^Review/ })
    .click();
  await editor.getByRole("link", { name: "Rye loaf" }).click();
  await button(editor, "Publish").click();
  const publish = editor.getByRole("dialog", { name: "Publish" });
  await expect(publish.getByRole("checkbox", { name: "en" })).toBeChecked();
  await publish.getByRole("checkbox", { name: "Serbian" }).uncheck();
  await publish.getByRole("button", { name: "Publish" }).click();
  await expect(editor.getByText("The entry is published.")).toBeVisible();

  await editor.getByRole("link", { name: "All entries: Article" }).click();
  const row = editor.getByRole("row").filter({ hasText: "Rye loaf" });
  // Serbian is in the draft only, so the entry has changes.
  // innerText: a narrow screen shows the name of the column in the cell too.
  const visible = { useInnerText: true };
  await expect(row.getByRole("cell").nth(1)).toHaveText("Changed", visible);
  await expect(row.getByRole("cell").nth(2)).toHaveText(
    /^en\s*(\(published\))?\s*✓\s*sr$/,
    visible,
  );
  await expect(row.getByRole("cell").nth(2).getByText("(published)")).toHaveCount(1);
  await expect(navigation(editor).getByRole("link", { name: "Review", exact: true })).toBeVisible();
  await editor.context().close();
});

const intro = (on: Page) => on.getByLabel("Intro");
const footer = (on: Page) => on.getByLabel("Footer");

test("two users edit the same entry and no edit is lost", async ({
  page,
  api,
  tenant,
  browser,
}) => {
  const { page: other } = await session(browser, api, tenant, "ROLE_EDITOR");
  const type = await createType(other.request, tenant, {
    name: "page",
    label: "Page",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", text: {} },
      { name: "intro", label: "Intro", longText: {} },
      { name: "footer", label: "Footer", text: {} },
    ],
  });
  const entry = await createEntry(other.request, tenant, type, { title: "Start" });
  await signIn(page, tenant, await createUser(api, tenant));
  const path = `/t/${tenant.slug}/content/page/${entry.id}`;
  await visit(page, path);
  await visit(other, path);
  await expect(title(page)).toHaveValue("Start");
  await expect(title(other)).toHaveValue("Start");

  // Other fields: the changes come together.
  await intro(other).fill("From the editor");
  await expectSaved(other);
  await footer(page).fill("From the writer");
  await expect(
    page.getByText("Somebody else saved this entry. Their changes are now in the form."),
  ).toBeVisible();
  await expectSaved(page);
  await expect(intro(page)).toHaveValue("From the editor");
  await expect(footer(page)).toHaveValue("From the writer");

  // The same field: the user selects.
  await title(page).fill("Title of the writer");
  await expectSaved(page);
  await title(other).fill("Title of the editor");
  const conflict = other.getByRole("dialog", { name: "Somebody else saved this entry" });
  await expect(conflict).toBeVisible();
  // Only the field that both changed.
  await expect(conflict.getByRole("group")).toHaveCount(1);
  await expect(conflict.getByRole("group", { name: "Title" })).toContainText("Title of the writer");
  await expect(footer(other)).toHaveValue("From the writer");
  await conflict.getByRole("radio", { name: /Your version/ }).check();
  await conflict.getByRole("button", { name: "Save selection" }).click();
  await expect(conflict).toBeHidden();
  await expectSaved(other);
  expect((await getDraft(other.request, tenant, type, entry.id)).shared).toEqual({
    title: "Title of the editor",
    intro: "From the editor",
    footer: "From the writer",
  });

  // The other choice, and a change of another field stays.
  await title(page).fill("Second title of the writer");
  await footer(page).fill("Second footer");
  const second = page.getByRole("dialog", { name: "Somebody else saved this entry" });
  await expect(second).toBeVisible();
  await expect(saveState(page)).toHaveText("Changes not saved yet");
  await second.getByRole("button", { name: "Use all saved" }).click();
  await expectSaved(page);
  await expect(title(page)).toHaveValue("Title of the editor");
  expect((await getDraft(other.request, tenant, type, entry.id)).shared).toEqual({
    title: "Title of the editor",
    intro: "From the editor",
    footer: "Second footer",
  });
  await other.context().close();
});

test("a writer cannot publish, and cannot delete what was published", async ({
  page,
  api,
  tenant,
  browser,
}) => {
  const { page: editor } = await session(browser, api, tenant, "ROLE_EDITOR");
  const type = await createType(editor.request, tenant, article);
  const writer = await createUser(api, tenant);
  await signIn(page, tenant, writer);
  const entry = await createEntry(page.request, tenant, type, {}, { en: { title: "Bread" } });
  const published = await rpc<{ entry: { revision: string } }>(
    editor.request,
    "EntryService/PublishEntry",
    { id: entry.id, revision: entry.revision, locales: ["en"] },
    { "Cmsy-Tenant": tenant.slug },
  );
  const path = `/t/${tenant.slug}/content/article/${entry.id}`;

  // The entry was published at some time, also if it is not published now.
  for (const isPublished of [true, false]) {
    await visit(page, path);
    await expect(title(page)).toHaveValue("Bread");
    for (const name of ["Publish", "Unpublish", "Send back", "Delete"]) {
      await expect(button(page, name)).toHaveCount(0);
    }
    if (isPublished) {
      await rpc(
        editor.request,
        "EntryService/UnpublishEntry",
        { id: entry.id, revision: published.entry.revision, locales: ["en"] },
        { "Cmsy-Tenant": tenant.slug },
      );
    }
  }

  await title(page).fill("Rye bread");
  await expectSaved(page);
  await button(page, "Mark as ready").click();
  await expect(page.getByText("This draft is ready for review")).toBeVisible();
  // Also a marked draft has no control to send it back.
  await expect(button(page, "Send back")).toHaveCount(0);

  const { entry: now } = await getDraft(page.request, tenant, type, entry.id);
  const data = { id: entry.id, revision: now.revision };
  const denied = { code: "permission_denied" };
  expect(
    await refused(page.request, tenant, "EntryService/PublishEntry", { ...data, locales: ["en"] }),
  ).toMatchObject(denied);
  expect(await refused(page.request, tenant, "EntryService/UnpublishEntry", data)).toMatchObject(
    denied,
  );
  expect(
    await refused(page.request, tenant, "EntryService/SendBack", { ...data, note: "No" }),
  ).toMatchObject(denied);
  expect(await refused(page.request, tenant, "EntryService/DeleteEntry", data)).toEqual({
    code: "permission_denied",
    reason: "ERROR_REASON_ENTRY_WAS_PUBLISHED",
  });
  await visit(page, `/t/${tenant.slug}/review`);
  await expect(heading(page, "Editors only")).toBeVisible();
  await editor.context().close();
});

test("a writer deletes an entry that was never published", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  await createType(page.request, tenant, article);
  await signIn(page, tenant, await createUser(api, tenant));
  await visit(page, `/t/${tenant.slug}/content/article/new`);
  await title(page).fill("Short life");
  const id = await entryId(page);
  await expectSaved(page);

  await button(page, "Delete").click();
  const dialog = page.getByRole("dialog", { name: "Delete this entry?" });
  await dialog.getByRole("button", { name: "Delete entry" }).click();
  await expect(page.getByText("The entry is deleted.")).toBeVisible();
  await expect(page).toHaveURL(`/t/${tenant.slug}/content/article`);
  await expect(page.getByText("Add the first entry.")).toBeVisible();
  await visit(page, `/t/${tenant.slug}/content/article/${id}`);
  await expect(heading(page, "Unknown entry")).toBeVisible();
});

// The content type changes while the form of an entry is open.
import type { Page } from "@playwright/test";
import {
  addLanguage,
  createEntry,
  createType,
  createUser,
  expect,
  expectSaved,
  getDraft,
  session,
  signIn,
  test,
  visit,
  reload,
} from "../fixtures.ts";

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true });

/** Applies the changes of the content type editor. */
async function apply(page: Page) {
  await button(page, "Review changes").click();
  const dialog = page.getByRole("dialog", { name: "Review changes" });
  await button(page, "Apply changes").click();
  await expect(dialog).toBeHidden();
}

/** Holds the next save until the test lets it go. */
async function holdSave(page: Page) {
  let arrive!: () => void;
  let release!: () => void;
  const arrived = new Promise<void>((resolve) => (arrive = resolve));
  const released = new Promise<void>((resolve) => (release = resolve));
  await page.route(
    "**/rpc/cmsy.v1.EntryService/SaveEntry",
    async (route) => {
      arrive();
      await released;
      await route.continue();
    },
    { times: 1 },
  );
  return { arrived, release };
}

test("an editor changes the type and the writer keeps the edits", async ({
  page,
  browser,
  api,
  tenant,
}) => {
  const { page: editor } = await session(browser, api, tenant, "ROLE_EDITOR");
  const type = await createType(editor.request, tenant, {
    name: "recipe",
    label: "Recipe",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", text: {} },
      { name: "note", label: "Note", text: {} },
      { name: "steps", label: "Steps", longText: {} },
    ],
  });
  await addLanguage(editor.request, tenant, "sr", "Serbian");
  const entry = await createEntry(editor.request, tenant, type, { title: "Bread", note: "Old" });
  await visit(editor, `/t/${tenant.slug}/types/recipe`);
  await signIn(page, tenant, await createUser(api, tenant));
  await visit(page, `/t/${tenant.slug}/content/recipe/${entry.id}`);
  const input = (label: string) => page.getByRole("textbox", { name: label, exact: true });
  await expect(input("Title")).toHaveValue("Bread");

  // A new label. The writer goes on, and the save works.
  await button(editor, "Edit Steps").click();
  const field = editor.getByRole("dialog", { name: "Edit field Steps" });
  await field.getByLabel("Label", { exact: true }).fill("Method");
  await button(editor, "Update field").click();
  await apply(editor);
  await input("Steps").fill("Mix and bake.");
  await expectSaved(page);

  // A hidden field. The writer has edits in it and in another field.
  let save = await holdSave(page);
  await input("Note").fill("Too late");
  await input("Title").fill("Rye bread");
  await save.arrived;
  await button(editor, "Hide Note").click();
  await apply(editor);
  save.release();
  await expect(page.getByText(/^The content type changed\./)).toBeVisible();
  await expect(input("Note")).toBeHidden();
  await expect(input("Title")).toHaveValue("Rye bread");
  await expect(input("Method")).toHaveValue("Mix and bake.");
  await expectSaved(page);

  // It is visible again, with the value from before.
  await button(editor, "Show Note").click();
  await apply(editor);
  await reload(page);
  await expect(input("Note")).toHaveValue("Old");

  // Translation is turned on for a field with a value.
  save = await holdSave(page);
  await input("Title").fill("Dark rye bread");
  await save.arrived;
  await button(editor, "Edit Title").click();
  const title = editor.getByRole("dialog", { name: "Edit field Title" });
  await title.getByLabel("Translated", { exact: true }).check();
  await button(editor, "Update field").click();
  await apply(editor);
  save.release();
  await expect(page.getByRole("tab", { name: /^en \(default\)/ })).toBeVisible();
  await expect(input("Title")).toHaveValue("Dark rye bread");
  await expectSaved(page);
  const draft = await getDraft(page.request, tenant, type, entry.id);
  expect(draft.locales.en).toEqual({ title: "Dark rye bread" });
  expect(draft.shared).toEqual({ note: "Old", steps: "Mix and bake." });

  // And the writer can translate it.
  await page.getByRole("tab", { name: /^Serbian/ }).click();
  await button(page, "Add empty translation").click();
  await input("Title").fill("Ražani hleb");
  await expectSaved(page);
  await expect
    .poll(async () => (await getDraft(page.request, tenant, type, entry.id)).locales.sr)
    .toEqual({ title: "Ražani hleb" });
});

// The way of a picture: upload, use, replace, publish and delete.
import type { Locator, Page } from "@playwright/test";
import {
  createType,
  createUser,
  entryId,
  expect,
  expectSaved,
  getDraft,
  refused,
  reload,
  session,
  signIn,
  test,
  visit,
} from "../fixtures.ts";
import { fileInput, listAssets, png, tiles, uploadRow } from "../media.ts";

const button = (within: Page | Locator, name: string) =>
  within.getByRole("button", { name, exact: true });
const photo = (page: Page) => page.getByRole("group", { name: /^Photo/ });
const address = (page: Page) => page.getByRole("textbox", { name: "Address" });

async function publish(page: Page) {
  await button(page, "Publish").click();
  const dialog = page.getByRole("dialog", { name: "Publish" });
  await dialog.getByRole("button", { name: "Publish" }).click();
  await expect(dialog).toBeHidden();
}

test("a writer uses a picture, and an editor replaces, publishes and deletes it", async ({
  page,
  api,
  tenant,
  browser,
}) => {
  const { page: editor } = await session(browser, api, tenant, "ROLE_EDITOR");
  const type = await createType(editor.request, tenant, {
    name: "article",
    label: "Article",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", text: {} },
      { name: "photo", label: "Photo", media: { kinds: ["ASSET_KIND_IMAGE"] } },
    ],
  });
  await signIn(page, tenant, await createUser(api, tenant));
  const home = `/t/${tenant.slug}`;

  // In the library.
  await visit(page, home);
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Media" }).click();
  await expect(page.getByText("Upload the first file.")).toBeVisible();
  await fileInput(page).setInputFiles({
    name: "bread.png",
    mimeType: "image/png",
    buffer: png(800, 600),
  });
  await expect(uploadRow(page, "bread.png")).toContainText("Uploaded.");
  await expect(tiles(page).getByRole("link", { name: /bread\.png.*800 × 600/ })).toBeVisible();

  // From the entry form: an upload in the dialog is selected at once.
  await visit(page, `${home}/content/article/new`);
  await page.getByRole("textbox", { name: /^Title/ }).fill("Rye bread");
  await button(photo(page), "Choose file: Photo").click();
  const picker = page.getByRole("dialog", { name: "Choose file: Photo" });
  await fileInput(picker).setInputFiles({
    name: "loaf.png",
    mimeType: "image/png",
    buffer: png(400, 300, [30, 90, 200]),
  });
  await expect(picker).toBeHidden();
  await expect(photo(page).getByRole("listitem")).toContainText("loaf.png");
  // And another one from the library.
  await button(photo(page), "Change file: Photo").click();
  await picker.getByRole("button", { name: /bread\.png/ }).click();
  await expect(picker).toBeHidden();
  await expect(photo(page).getByRole("listitem")).toContainText("bread.png");
  await expectSaved(page);
  const id = await entryId(page);
  const [bread] = await listAssets(page.request, tenant, { search: "bread" });
  expect((await getDraft(page.request, tenant, type, id)).shared).toEqual({
    title: "Rye bread",
    photo: bread!.id,
  });
  await reload(page);
  await expect(photo(page).getByRole("listitem")).toContainText("bread.png");
  await expect(photo(page).locator("img")).toHaveJSProperty("complete", true);

  // The editor replaces the file. The address changes, the old one still works.
  const first = await page.request.get(bread!.url);
  await visit(editor, `${home}/media/${bread!.id}`);
  await expect(address(editor)).toHaveValue(new RegExp(`${bread!.url}$`));
  await fileInput(editor).setInputFiles({
    name: "new-bread.png",
    mimeType: "image/png",
    buffer: png(640, 480, [30, 160, 60]),
  });
  const confirm = editor.getByRole("alertdialog", { name: "Replace bread.png?" });
  await confirm.getByRole("button", { name: "Replace file" }).click();
  await expect(uploadRow(editor, "new-bread.png")).toContainText("Uploaded.");
  await expect(editor.getByRole("definition").filter({ hasText: "640 × 480" })).toBeVisible();
  await expect(address(editor)).toHaveValue(/\/2-[0-9a-f]{8}\/new-bread\.png$/);
  const old = await page.request.get(bread!.url);
  expect(old.status()).toBe(200);
  expect(await old.body()).toEqual(await first.body());

  const entry = `${home}/content/article/${id}`;
  await visit(editor, entry);
  await publish(editor);
  await expect(editor.getByText("The entry is published.")).toBeVisible();

  // Deleting is refused and shows where the file is used.
  const details = `${home}/media/${bread!.id}`;
  await visit(editor, details);
  const remove = button(editor, "Delete");
  await expect(remove).toHaveAttribute("aria-disabled", "true");
  await expect(remove).toHaveAccessibleDescription(
    "You cannot delete this file, because entries use it. Remove it from them first.",
  );
  const uses = editor.getByRole("region", { name: "Used in" }).getByRole("listitem");
  await expect(uses).toHaveText(
    "Rye breadArticle, Field “Photo”, in the draft, in the published version",
  );
  expect(
    await refused(editor.request, tenant, "AssetService/DeleteAsset", { id: bread!.id }),
  ).toEqual({ code: "failed_precondition", reason: "ERROR_REASON_ASSET_IN_USE" });

  // Removed from the draft only: the published version still uses it.
  await visit(editor, entry);
  await button(photo(editor), "Remove new-bread.png").click();
  await expectSaved(editor);
  await visit(editor, details);
  await expect(uses).toHaveText("Rye breadArticle, Field “Photo”, in the published version");
  await expect(button(editor, "Delete")).toHaveAttribute("aria-disabled", "true");
  await uses.getByRole("link", { name: "Rye bread" }).click();
  await publish(editor);
  await expect(editor.getByText("The entry is published.")).toBeVisible();

  // Now it can go, and its addresses give 404.
  await visit(editor, details);
  await expect(editor.getByText("No entry uses this file.")).toBeVisible();
  const replaced = new URL(await address(editor).inputValue()).pathname;
  await button(editor, "Delete").click();
  const sure = editor.getByRole("alertdialog", { name: "Delete new-bread.png?" });
  await sure.getByRole("button", { name: "Delete" }).click();
  await expect(editor.getByText("The file is deleted.")).toBeVisible();
  await expect(tiles(editor).getByRole("link")).toHaveText([/loaf\.png/]);
  for (const url of [bread!.url, replaced, `${replaced}?w=320`]) {
    expect((await page.request.get(url)).status(), url).toBe(404);
  }
  await editor.context().close();
});

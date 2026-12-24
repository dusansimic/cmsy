// The task of the page builder, with the keyboard only: an editor makes the
// types, a writer builds a page, and an editor publishes it.
import type { Page } from "@playwright/test";
import {
  button,
  cards,
  choose as menu,
  heads,
  press,
  tabTo,
  textbox,
  toggle,
  write,
} from "../blocks.ts";
import {
  asTenant,
  createUser,
  entryId,
  expect,
  expectSaved,
  heading,
  reload,
  rpc,
  session,
  signIn,
  test,
  visit,
} from "../fixtures.ts";
import { png, tiles, upload } from "../media.ts";

interface FieldPlan {
  kind: "Text" | "Media" | "Blocks";
  label: string;
  /** Checkboxes of the dialog to select. */
  check?: string[];
}

/** Makes a type in the type editor with the keyboard. */
async function makeType(
  page: Page,
  home: string,
  kind: "block" | "content",
  label: string,
  fields: FieldPlan[],
  titleField: string,
) {
  await visit(page, `${home}/types`);
  const link = kind === "block" ? "New block type" : "New content type";
  await press(page, page.getByRole("link", { name: link }));
  await write(page, textbox(page, "Label"), label);
  await expect(textbox(page, "API name")).toHaveValue(label.toLowerCase());
  for (const field of fields) {
    await press(page, button(page, "Add field"));
    const dialog = page.getByRole("dialog", { name: "Add field" });
    await press(page, button(dialog, field.kind));
    await write(page, textbox(dialog, "Label"), field.label);
    for (const check of field.check ?? []) {
      const box = dialog.getByRole("checkbox", { name: check, exact: true });
      await press(page, box, "Space");
      await expect(box).toBeChecked();
    }
    await press(page, button(dialog, "Add field"));
    await expect(dialog).toBeHidden();
  }
  const title = page.getByRole("combobox", { name: "Title field" });
  await tabTo(page, title);
  // Text fields only: the arrow goes from "no title field" to the first one.
  await page.keyboard.press("ArrowDown");
  await expect(title.locator("option:checked")).toHaveText(titleField);
  await press(page, button(page, "Review changes"));
  const review = page.getByRole("dialog", { name: "Review changes" });
  await press(page, button(review, "Apply changes"));
  await expect(review).toBeHidden();
  await expect(heading(page, label)).toBeVisible();
}

/** Chooses a file of the library for the media field of an open block. */
async function choose(page: Page, within: ReturnType<typeof cards>, file: string) {
  await press(page, button(within, "Choose file: Picture"));
  const picker = page.getByRole("dialog", { name: "Choose file: Picture" });
  await press(page, tiles(picker).getByRole("button", { name: new RegExp(file) }));
  await expect(picker).toBeHidden();
  await expect(within.getByText(file, { exact: true })).toBeVisible();
}

/** Adds a block of a type with the picker of the list. */
async function add(page: Page, field: string, type: string) {
  await press(page, button(page, `Add block: ${field}`));
  const picker = page.getByRole("dialog", { name: "Add a block" });
  await press(page, button(picker, type));
  await expect(picker).toBeHidden();
}

test("a page builder page with the keyboard only", async ({ page, browser, api, tenant }) => {
  // Hundreds of keys, one after the other.
  test.slow();
  const home = `/t/${tenant.slug}`;
  const { page: editor } = await session(browser, api, tenant, "ROLE_EDITOR");

  await makeType(
    editor,
    home,
    "block",
    "Hero",
    [
      { kind: "Text", label: "Title" },
      { kind: "Media", label: "Picture", check: ["Pictures"] },
    ],
    "Title",
  );
  await makeType(
    editor,
    home,
    "block",
    "Card",
    [
      { kind: "Text", label: "Title" },
      { kind: "Media", label: "Picture", check: ["Pictures"] },
    ],
    "Title",
  );
  await makeType(
    editor,
    home,
    "block",
    "Section",
    [
      { kind: "Text", label: "Heading" },
      { kind: "Blocks", label: "Cards", check: ["Card"] },
    ],
    "Heading",
  );
  await makeType(
    editor,
    home,
    "content",
    "Page",
    [
      { kind: "Text", label: "Title" },
      { kind: "Blocks", label: "Content", check: ["Hero", "Section"] },
    ],
    "Title",
  );

  const bread = await upload(editor.request, tenant, "bread.png", png(60, 40, [180, 120, 40]));
  const cake = await upload(editor.request, tenant, "cake.png", png(40, 60, [200, 60, 120]));

  await signIn(page, tenant, await createUser(api, tenant));
  await visit(page, `${home}/content/page/new`);
  await write(page, textbox(page, /^Title/), "Home page");

  await add(page, "Content", "Hero");
  const list = cards(page, "Content");
  // A new block is open, and its first field has the focus.
  await expect(textbox(list.nth(0), "Title")).toBeFocused();
  await page.keyboard.type("Fresh bread");
  await choose(page, list.nth(0), "bread.png");

  await add(page, "Content", "Section");
  await expect(textbox(list.nth(1), "Heading")).toBeFocused();
  await page.keyboard.type("Our cakes");
  const section = list.nth(1);
  const inner = cards(section, "Cards");
  // With one accepted type, the block comes at once.
  await press(page, button(section, "Add block: Cards"));
  await expect(textbox(inner.nth(0), "Title")).toBeFocused();
  await page.keyboard.type("Plain cake");
  await press(page, button(section, "Add block: Cards"));
  await expect(textbox(inner.nth(1), "Title")).toBeFocused();
  await page.keyboard.type("Cream cake");
  await choose(page, inner.nth(1), "cake.png");

  // The focus stays on the same button, also when it is disabled then.
  await press(page, button(page, "Move Card 2 “Cream cake” up"));
  await expect(heads(section, "Cards")).toHaveText(["Card Cream cake", "Card Plain cake"]);
  await expect(button(page, "Move Card 1 “Cream cake” up")).toBeFocused();
  await expect(section.getByText("Card “Cream cake” moved to position 1 of 2.")).toHaveCount(0);
  await expect(page.getByText("Card “Cream cake” moved to position 1 of 2.")).toHaveCount(1);

  await press(page, button(page, "Move Section 2 “Our cakes” up"));
  await expect(button(page, "Move Section 1 “Our cakes” up")).toBeFocused();
  await expect(page.getByText("Section “Our cakes” moved to position 1 of 2.")).toHaveCount(1);
  await expect(toggle(list.nth(0))).toHaveText("Section Our cakes");
  await expect(toggle(list.nth(1))).toHaveText("Hero Fresh bread");

  const cardsNow = cards(list.nth(0), "Cards");
  await press(page, button(page, "More actions for Card 2 “Plain cake”"));
  await menu(page, page.getByRole("menuitem", { name: "Duplicate" }));
  await expect(cardsNow).toHaveCount(3);
  await expect(textbox(cardsNow.nth(2), "Title")).toBeFocused();
  await page.keyboard.press("ControlOrMeta+a");
  await page.keyboard.type("Copy of the cake");

  await press(page, button(page, "More actions for Card 3 “Copy of the cake”"));
  await menu(page, page.getByRole("menuitem", { name: "Remove" }));
  const sure = page.getByRole("alertdialog", { name: "Remove Card “Copy of the cake”?" });
  await press(page, button(sure, "Remove block"));
  await expect(sure).toBeHidden();
  await expect(cardsNow).toHaveCount(2);
  // The focus goes to the button that adds the next block.
  await expect(button(list.nth(0), "Add block: Cards")).toBeFocused();
  await expectSaved(page);

  const shown = async () => {
    await expect(textbox(page, /^Title/).first()).toHaveValue("Home page");
    await expect(heads(page, "Content")).toHaveText(["Section Our cakes", "Hero Fresh bread"]);
    await press(page, toggle(list.nth(0)));
    await expect(textbox(list.nth(0), "Heading")).toHaveValue("Our cakes");
    await expect(heads(list.nth(0), "Cards")).toHaveText(["Card Cream cake", "Card Plain cake"]);
    await press(page, toggle(cardsNow.nth(0)));
    await expect(textbox(cardsNow.nth(0), "Title")).toHaveValue("Cream cake");
    await expect(cardsNow.nth(0).getByText("cake.png", { exact: true })).toBeVisible();
    await press(page, toggle(list.nth(1)));
    await expect(textbox(list.nth(1), "Title")).toHaveValue("Fresh bread");
    await expect(list.nth(1).getByText("bread.png", { exact: true })).toBeVisible();
  };
  await reload(page);
  // Stored blocks are closed at first.
  await expect(toggle(list.nth(0))).toHaveAttribute("aria-expanded", "false");
  await shown();
  const id = await entryId(page);

  const publish = async () => {
    await visit(editor, `${home}/content/page/${id}`);
    await press(editor, button(editor, "Publish"));
    const dialog = editor.getByRole("dialog", { name: "Publish" });
    await press(editor, button(dialog, "Publish"));
    await expect(editor.getByText("The entry is published.")).toBeVisible();
  };
  await publish();

  // The picture of the block inside a block cannot be deleted.
  const details = `${home}/media/${cake.id}`;
  const uses = editor.getByRole("region", { name: "Used in" }).getByRole("listitem");
  await visit(editor, details);
  await expect(uses).toHaveText(
    "Home pagePage, Field “Content”, in the draft, in the published version",
  );
  await expect(button(editor, "Delete")).toHaveAttribute("aria-disabled", "true");
  const refusedNow = await editor.request.post("/rpc/cmsy.v1.AssetService/DeleteAsset", {
    data: { id: cake.id },
    headers: asTenant(tenant),
  });
  expect(await refusedNow.text()).toContain("ASSET_IN_USE");

  // The writer removes the picture. The website still uses it.
  await press(page, button(cardsNow.nth(0), "Remove cake.png"));
  await expectSaved(page);
  await visit(editor, details);
  await expect(uses).toHaveText("Home pagePage, Field “Content”, in the published version");
  await expect(button(editor, "Delete")).toHaveAttribute("aria-disabled", "true");

  await publish();
  await visit(editor, details);
  await expect(editor.getByText("No entry uses this file.")).toBeVisible();
  await press(editor, button(editor, "Delete"));
  const gone = editor.getByRole("alertdialog", { name: "Delete cake.png?" });
  await press(editor, button(gone, "Delete"));
  await expect(editor.getByText("The file is deleted.")).toBeVisible();

  // The other picture is still in use.
  const { uses: other } = await rpc<{ uses: object[] }>(
    editor.request,
    "AssetService/ListAssetUses",
    { id: bread.id },
    asTenant(tenant),
  );
  expect(other).toHaveLength(1);
  await editor.context().close();
});

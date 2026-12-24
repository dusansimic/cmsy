// Dragging in the entry form with a real pointer: blocks, and also files and
// text, which the dragging of blocks must not disturb.
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import {
  block,
  button,
  cards,
  fieldId,
  heads,
  outline,
  site,
  stored,
  textbox,
  toggle,
} from "../blocks.ts";
import {
  createEntry,
  createUser,
  expect,
  expectSaved,
  signIn,
  type Tenant,
  test,
  visit,
} from "../fixtures.ts";
import { listAssets, png } from "../media.ts";

/** A rich text with one paragraph. */
const paragraph = (text: string) => ({
  type: "doc",
  content: [{ type: "paragraph", content: [{ type: "text", text }] }],
});

/** A page with a Hero, a Section with three Cards, and a second Hero. */
async function fill(page: Page, api: APIRequestContext, tenant: Tenant) {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const types = await site(page.request, tenant, {
    card: [{ name: "body", label: "Body", richText: {} }],
  });
  const { hero, card, section } = types;
  const entry = await createEntry(page.request, tenant, types.page, {
    title: "Drag",
    content: [
      block(hero, { title: "Apple" }),
      block(section, {
        title: "Middle",
        cards: [
          block(card, { title: "One", body: paragraph("alpha beta gamma") }),
          block(card, { title: "Two" }),
          block(card, { title: "Three" }),
        ],
      }),
      block(hero, { title: "Zebra" }),
    ],
  });
  await page.setViewportSize({ width: 1280, height: 1000 });
  await visit(page, `/t/${tenant.slug}/content/page/${entry.id}`);
  await expect(heads(page, "Content")).toHaveCount(3);
  return { types, entry };
}

const handle = (card: Locator) => card.locator(":scope > div > [data-testid='drag-handle']");

/** Where the pointer goes: a part of an element, from its top. */
async function point(target: Locator, part: number) {
  const box = (await target.boundingBox())!;
  return { x: box.x + box.width / 2, y: box.y + box.height * part };
}

/** Drags from the handle of a card to a point, with a real pointer. */
async function drag(page: Page, card: Locator, to: { x: number; y: number }) {
  await handle(card).hover();
  await page.mouse.down();
  await page.mouse.move(to.x, to.y, { steps: 10 });
  // A second move, so that the browser sends "dragover" at the last place.
  await page.mouse.move(to.x, to.y + 1);
  await page.mouse.up();
}

test("changes the order in the top list and in a nested list", async ({ page, api, tenant }) => {
  const { types, entry } = await fill(page, api, tenant);
  const top = cards(page, "Content");
  const order = async () => outline(types, await stored(page.request, tenant, types, entry.id));
  const inSection = ["Middle", ["One", "Two", "Three"]];

  // The second Hero goes above the first one.
  await drag(page, top.nth(2), await point(top.nth(0), 0.2));
  await expect(heads(page, "Content")).toHaveText(["Hero Zebra", "Hero Apple", "Section Middle"]);
  await expectSaved(page);
  expect(await order()).toEqual(["Zebra", "Apple", inSection]);
  await expect(page.getByText("Hero “Zebra” moved to position 1 of 3.")).toHaveCount(1);

  // And down again, below the Section.
  await drag(page, top.nth(0), await point(top.nth(2), 0.8));
  await expect(heads(page, "Content")).toHaveText(["Hero Apple", "Section Middle", "Hero Zebra"]);

  // In the nested list.
  await toggle(top.nth(1)).click();
  const inner = cards(top.nth(1), "Cards");
  await drag(page, inner.nth(2), await point(inner.nth(0), 0.2));
  await expect(heads(top.nth(1), "Cards")).toHaveText(["Card Three", "Card One", "Card Two"]);
  await expectSaved(page);
  expect(await order()).toEqual(["Apple", ["Middle", ["Three", "One", "Two"]], "Zebra"]);
});

test("a drop outside of the own list changes nothing", async ({ page, api, tenant }) => {
  const { types, entry } = await fill(page, api, tenant);
  const top = cards(page, "Content");
  await toggle(top.nth(1)).click();
  const inner = cards(top.nth(1), "Cards");
  const before = await stored(page.request, tenant, types, entry.id);
  let saves = 0;
  page.on("request", (request) => {
    if (request.url().endsWith("/SaveEntry")) {
      saves += 1;
    }
  });

  const title = page.getByRole("heading", { level: 1 });
  // A block to the heading of the page. A card to the top list, to the title of
  // the page and to the heading: it can only move in the list of its Section.
  await drag(page, top.nth(2), await point(title, 0.5));
  await drag(page, inner.nth(0), await point(top.nth(0), 0.5));
  await drag(page, inner.nth(1), await point(textbox(page, "Title").first(), 0.5));
  await drag(page, inner.nth(2), await point(title, 0.5));
  // And to the empty margin of the window.
  await drag(page, top.nth(0), { x: 2, y: 2 });
  await expect(heads(page, "Content")).toHaveText(["Hero Apple", "Section Middle", "Hero Zebra"]);
  await expect(heads(top.nth(1), "Cards")).toHaveText(["Card One", "Card Two", "Card Three"]);
  await expectSaved(page);
  expect(saves).toBe(0);
  expect(await stored(page.request, tenant, types, entry.id)).toEqual(before);
  await expect(page.getByTestId("drop-line")).toHaveCount(0);
});

test("files from the desktop still upload into fields inside blocks", async ({
  page,
  api,
  tenant,
}) => {
  const { types, entry } = await fill(page, api, tenant);
  const top = cards(page, "Content");
  await toggle(top.nth(0)).click();
  await toggle(top.nth(1)).click();
  const one = cards(top.nth(1), "Cards").nth(0);
  await toggle(one).click();

  const files = (file: string, color: number[]) =>
    page.evaluateHandle(
      ({ name, bytes }) => {
        const data = new DataTransfer();
        data.items.add(new File([new Uint8Array(bytes)], name, { type: "image/png" }));
        return data;
      },
      { name: file, bytes: [...png(20, 20, color)] },
    );

  // On the dialog of the picture field of a block.
  await button(top.nth(0), "Choose file: Picture").click();
  const picker = page.getByRole("dialog", { name: "Choose file: Picture" });
  await expect(picker).toBeVisible();
  const first = await files("drop.png", [10, 20, 30]);
  await picker.dispatchEvent("dragover", { dataTransfer: first });
  await picker.dispatchEvent("drop", { dataTransfer: first });
  await expect(picker).toBeHidden();
  await expect(top.nth(0).getByRole("listitem").filter({ hasText: "drop.png" })).toBeVisible();

  // On a rich text in a block inside a block.
  const editor = textbox(one, "Body");
  await expect(editor).toBeVisible();
  const second = await files("into-text.png", [30, 20, 10]);
  const at = await point(editor.locator("p").first(), 0.5);
  await editor.dispatchEvent("dragover", { dataTransfer: second });
  await editor.dispatchEvent("drop", { dataTransfer: second, clientX: at.x, clientY: at.y });
  await expect(editor.locator("img")).toHaveCount(1);
  await expectSaved(page);

  const assets = await listAssets(page.request, tenant);
  const byName = Object.fromEntries(assets.map((asset) => [asset.fileName, asset.id]));
  const [apple, middle] = await stored(page.request, tenant, types, entry.id);
  expect(apple!.data[fieldId(types.hero, "picture")]).toBe(byName["drop.png"]);
  expect(JSON.stringify(middle)).toContain(byName["into-text.png"]);
  // Nothing else opened the file.
  await expect(page).toHaveURL(new RegExp(`/content/page/${entry.id}$`));
});

test("text can be dragged in the editor of a block", async ({ page, api, tenant }) => {
  const { types, entry } = await fill(page, api, tenant);
  const top = cards(page, "Content");
  await toggle(top.nth(1)).click();
  const one = cards(top.nth(1), "Cards").nth(0);
  await toggle(one).click();
  const editor = textbox(one, "Body");
  await expect(editor).toHaveText("alpha beta gamma");

  // Select a word, then drag it to the end of the line.
  const places = await editor.locator("p").evaluate((line) => {
    const text = line.firstChild!;
    const range = document.createRange();
    const middle = (from: number, to: number) => {
      range.setStart(text, from);
      range.setEnd(text, to);
      const box = range.getBoundingClientRect();
      return { x: box.x + box.width / 2, y: box.y + box.height / 2, right: box.right };
    };
    return { selected: middle(0, 5), end: middle(11, 16) };
  });
  await page.mouse.move(places.selected.x, places.selected.y);
  await page.mouse.dblclick(places.selected.x, places.selected.y);
  await expect.poll(() => page.evaluate(() => String(window.getSelection()).trim())).toBe("alpha");
  // Not a third click, which selects the line.
  await page.waitForTimeout(600);
  await page.mouse.down();
  // The first move is small, as of a hand. ProseMirror takes a first move of
  // more than 8 px for a selection with the mouse.
  await page.mouse.move(places.selected.x + 5, places.selected.y);
  await page.mouse.move(places.end.right + 4, places.end.y, { steps: 10 });
  await page.mouse.move(places.end.right + 5, places.end.y);
  await page.mouse.up();

  await expect(editor).toHaveText(/beta gamma\s?alpha$/);
  await expectSaved(page);
  await expect(heads(page, "Content")).toHaveText(["Hero Apple", "Section Middle", "Hero Zebra"]);
  const [, middle] = await stored(page.request, tenant, types, entry.id);
  expect(JSON.stringify(middle)).toContain("beta gammaalpha");
  expect(JSON.stringify(middle)).not.toContain("alpha beta");
});

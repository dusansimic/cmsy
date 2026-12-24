// Each kind of field inside a block and inside a block inside a block, and the
// pictures of rich text.
import type { Locator, Page } from "@playwright/test";
import {
  accepts,
  block,
  blockType,
  button,
  cards,
  type FieldSpec,
  fieldId,
  openAll,
  textbox,
} from "../blocks.ts";
import {
  createEntry,
  createType,
  createUser,
  entryId,
  expect,
  expectSaved,
  getDraft,
  reload,
  signIn,
  test,
  visit,
} from "../fixtures.ts";
import { listAssets, png, tiles, upload } from "../media.ts";

const input = (within: Locator, label: string) => within.getByLabel(label, { exact: true });
const group = (within: Locator, label: string) =>
  within.getByRole("group", { name: label, exact: true });

const options = [
  { value: "red", label: "Red" },
  { value: "blue", label: "Blue" },
  { value: "green", label: "Green" },
];

/** The controls of a block show the values that the test entered. */
async function check(card: Locator, title: string) {
  await expect(input(card, "Title")).toHaveValue(title);
  await expect(input(card, "Intro")).toHaveValue("First line\nSecond line");
  await expect(textbox(card, "Body")).toHaveText(`Text of ${title}`);
  await expect(input(card, "Stock")).toHaveValue("9223372036854775807");
  await expect(input(card, "Price")).toHaveValue("1234567890.000100");
  await expect(group(card, "Live").getByRole("radio", { name: "No", exact: true })).toBeChecked();
  await expect(input(card, "Released")).toHaveValue("1969-07-20");
  await expect(input(card, "Checked")).toHaveValue("2026-12-31T23:45");
  await expect(input(card, "Color")).toHaveValue("blue");
  const colors = group(card, "Colors");
  await expect(colors.getByRole("checkbox", { name: "Red" })).toBeChecked();
  await expect(colors.getByRole("checkbox", { name: "Green" })).toBeChecked();
  await expect(colors.getByRole("checkbox", { name: "Blue" })).not.toBeChecked();
  await expect(group(card, "Writer").getByRole("listitem")).toContainText(["Bob"]);
  await expect(group(card, "Others").getByRole("listitem")).toContainText(["Bob", "Ann"]);
  await expect(group(card, "Photo").getByRole("listitem")).toContainText(["red.png"]);
  await expect(group(card, "More").getByRole("listitem")).toContainText(["green.png", "red.png"]);
}

test("keeps the value of each kind of field in blocks", async ({ page, api, tenant }) => {
  test.slow();
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const author = await createType(page.request, tenant, {
    name: "author",
    label: "Author",
    titleField: "name",
    fields: [{ name: "name", label: "Name", text: {} }],
  });
  const ann = await createEntry(page.request, tenant, author, { name: "Ann" });
  const bob = await createEntry(page.request, tenant, author, { name: "Bob" });
  const fields: FieldSpec[] = [
    { name: "title", label: "Title", text: {} },
    { name: "intro", label: "Intro", longText: {} },
    { name: "body", label: "Body", richText: {} },
    { name: "stock", label: "Stock", integer: {} },
    { name: "price", label: "Price", decimal: {} },
    { name: "live", label: "Live", boolean: {} },
    { name: "released", label: "Released", date: {} },
    { name: "checked", label: "Checked", dateTime: {} },
    { name: "color", label: "Color", select: { options } },
    { name: "colors", label: "Colors", select: { options, multiple: true } },
    { name: "writer", label: "Writer", relation: { targetTypeId: author.id } },
    { name: "others", label: "Others", relation: { targetTypeId: author.id, multiple: true } },
    { name: "photo", label: "Photo", media: {} },
    { name: "more", label: "More", media: { multiple: true } },
  ];
  const full = await blockType(page.request, tenant, "full", "Full", fields, "title");
  const wrap = await blockType(page.request, tenant, "wrap", "Wrap", [
    { name: "inside", label: "Inside", ...accepts(full) },
  ]);
  const type = await createType(page.request, tenant, {
    name: "page",
    label: "Page",
    fields: [{ name: "content", label: "Content", ...accepts(full, wrap) }],
  });
  const red = await upload(page.request, tenant, "red.png", png(40, 30, [200, 0, 0]));
  const green = await upload(page.request, tenant, "green.png", png(40, 30, [0, 200, 0]));

  await signIn(page, tenant, await createUser(api, tenant));
  await visit(page, `/t/${tenant.slug}/content/page/new`);
  const list = cards(page, "Content");
  const add = async (name: string) => {
    await button(page, "Add block: Content").click();
    const picker = page.getByRole("dialog", { name: "Add a block" });
    await button(picker, name).click();
  };

  const enter = async (card: Locator, title: string) => {
    await input(card, "Title").fill(title);
    await input(card, "Intro").fill("First line\nSecond line");
    await textbox(card, "Body").click();
    await page.keyboard.type(`Text of ${title}`);
    await input(card, "Stock").fill("9223372036854775807");
    await input(card, "Price").fill("1234567890.000100");
    await group(card, "Live").getByRole("radio", { name: "No", exact: true }).check();
    await input(card, "Released").fill("1969-07-20");
    await input(card, "Checked").fill("2026-12-31T23:45");
    await input(card, "Color").selectOption({ label: "Blue" });
    await group(card, "Colors").getByRole("checkbox", { name: "Green" }).check();
    await group(card, "Colors").getByRole("checkbox", { name: "Red" }).check();
    await button(card, "Choose entry: Writer").click();
    const one = page.getByRole("dialog", { name: "Choose entry: Writer" });
    await one.getByRole("button", { name: /^Bob/ }).click();
    await expect(one).toBeHidden();
    await button(card, "Add entry: Others").click();
    const many = page.getByRole("dialog", { name: "Choose entry: Others" });
    await many.getByRole("button", { name: /^Ann/ }).click();
    await many.getByRole("button", { name: /^Bob/ }).click();
    await button(many, "Done").click();
    await button(card, "Move Bob up").click();
    await button(card, "Choose file: Photo").click();
    const photo = page.getByRole("dialog", { name: "Choose file: Photo" });
    await tiles(photo)
      .getByRole("button", { name: /red\.png/ })
      .click();
    await expect(photo).toBeHidden();
    await button(card, "Add files: More").click();
    const more = page.getByRole("dialog", { name: "Add files: More" });
    await tiles(more)
      .getByRole("button", { name: /red\.png/ })
      .click();
    await tiles(more)
      .getByRole("button", { name: /green\.png/ })
      .click();
    await button(more, "Done").click();
    await button(card, "Move green.png up").click();
  };

  await add("Full");
  await enter(list.nth(0), "Outer");
  await add("Wrap");
  await button(list.nth(1), "Add block: Inside").click();
  const nested = cards(list.nth(1), "Inside").nth(0);
  await enter(nested, "Deep");
  await expectSaved(page);
  const id = await entryId(page);

  const values = (title: string) => ({
    title,
    intro: "First line\nSecond line",
    body: {
      type: "doc",
      content: [{ type: "paragraph", content: [{ type: "text", text: `Text of ${title}` }] }],
    },
    stock: "9223372036854775807",
    price: "1234567890.000100",
    live: false,
    released: "1969-07-20",
    checked: expect.stringMatching(/^2026-12-3[01]T\d\d:45:00Z$/),
    color: "blue",
    colors: ["red", "green"],
    writer: bob.id,
    others: [bob.id, ann.id],
    photo: red.id,
    more: [green.id, red.id],
  });
  const byId = (title: string) =>
    Object.fromEntries(
      Object.entries(values(title)).map(([name, value]) => [fieldId(full, name), value]),
    );
  const expected = [
    { id: expect.any(String), type: full.id, data: byId("Outer") },
    {
      id: expect.any(String),
      type: wrap.id,
      data: {
        [fieldId(wrap, "inside")]: [{ id: expect.any(String), type: full.id, data: byId("Deep") }],
      },
    },
  ];
  const before = (await getDraft(page.request, tenant, type, id)).shared;
  expect(before.content).toEqual(expected);

  await reload(page);
  await openAll(page);
  await check(list.nth(0), "Outer");
  await check(nested, "Deep");
  // Loading and a look at the values change nothing.
  await expectSaved(page);
  expect((await getDraft(page.request, tenant, type, id)).shared).toEqual(before);
});

/** An event with files, as a paste from the desktop. */
async function paste(page: Page, editor: Locator, fileName: string, mime: string, content: Buffer) {
  const data = await page.evaluateHandle(
    (file) => {
      const transfer = new DataTransfer();
      transfer.items.add(
        new File([new Uint8Array(file.bytes)], file.fileName, { type: file.mime }),
      );
      return transfer;
    },
    { fileName, mime, bytes: [...content] },
  );
  await editor.evaluate((element, transfer) => {
    const event = new ClipboardEvent("paste", { bubbles: true, cancelable: true });
    // Firefox does not take the data in the constructor.
    Object.defineProperty(event, "clipboardData", { value: transfer });
    element.dispatchEvent(event);
  }, data);
}

test("puts pictures into rich text and takes them out", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const note = await blockType(page.request, tenant, "note", "Note", [
    { name: "body", label: "Body", richText: {} },
  ]);
  const wrap = await blockType(page.request, tenant, "wrap", "Wrap", [
    { name: "inside", label: "Inside", ...accepts(note) },
  ]);
  const type = await createType(page.request, tenant, {
    name: "page",
    label: "Page",
    fields: [{ name: "content", label: "Content", ...accepts(note, wrap) }],
  });
  const library = await upload(page.request, tenant, "library.png", png(80, 50));
  await upload(page.request, tenant, "paper.txt", Buffer.from("A note.\n"));
  const entry = await createEntry(page.request, tenant, type, {
    content: [block(note), block(wrap, { inside: [block(note)] })],
  });
  await visit(page, `/t/${tenant.slug}/content/page/${entry.id}`);
  await openAll(page);
  const list = cards(page, "Content");
  const places = [list.nth(0), cards(list.nth(1), "Inside").nth(0)];

  for (const [index, card] of places.entries()) {
    const editor = textbox(card, "Body");
    await editor.click();
    await page.keyboard.type("Before");
    await page.keyboard.press("Enter");
    // From the library. The picker has only pictures.
    await button(card, "Picture").click();
    const picker = page.getByRole("dialog", { name: "Picture for Body" });
    await expect(tiles(picker).filter({ hasText: "paper.txt" })).toHaveCount(0);
    await tiles(picker)
      .getByRole("button", { name: /library\.png/ })
      .click();
    await expect(picker).toBeHidden();
    await expect(editor).toBeFocused();
    await page.keyboard.type("After");
    // A picture file from the clipboard is uploaded.
    await paste(page, editor, `pasted-${index}.png`, "image/png", png(30, 30, [index * 90, 9, 9]));
    await expect(editor.locator("img")).toHaveCount(2);

    // A file that is not a picture is refused.
    await paste(page, editor, "letter.txt", "text/plain", Buffer.from("No.\n"));
    await expect(card.getByText("Only pictures can go into the text.")).toBeVisible();
    await expect(editor.locator("img")).toHaveCount(2);
  }
  await expectSaved(page);
  const stored = async () =>
    JSON.stringify((await getDraft(page.request, tenant, type, entry.id)).shared.content);
  const assets = await listAssets(page.request, tenant);
  const id = (name: string) => assets.find((asset) => asset.fileName === name)!.id;
  expect(assets.map((asset) => asset.fileName)).not.toContain("letter.txt");
  for (const name of ["pasted-0.png", "pasted-1.png"]) {
    expect(await stored()).toContain(`{"attrs":{"asset":"${id(name)}"},"type":"image"}`);
  }
  expect((await stored()).split(library.id)).toHaveLength(3);

  // A file with the name and type of a picture, which is not one, stays out.
  const first = textbox(places[0]!, "Body");
  await paste(page, first, "fake.png", "image/png", Buffer.from("This is not a picture.\n"));
  await expect(
    page.getByText(/^These files are in the library, but not in their field: fake/),
  ).toBeVisible();
  await expect(first.locator("img")).toHaveCount(2);
  await button(page, "Dismiss message").click();

  await reload(page);
  await openAll(page);
  for (const card of places) {
    const editor = textbox(card, "Body");
    await expect(editor.locator("img")).toHaveCount(2);
    await expect(editor).toContainText("Before");
  }

  // Removal with the keyboard: the arrows select the picture, Delete removes it.
  const deep = textbox(places[1]!, "Body");
  await deep.focus();
  await page.keyboard.press("ControlOrMeta+a");
  await page.keyboard.press("ArrowLeft");
  const selected = deep.locator(".ProseMirror-selectednode");
  for (let presses = 0; presses < 20 && (await selected.count()) === 0; presses++) {
    await page.keyboard.press("ArrowDown");
  }
  await expect(selected).toHaveCount(1);
  await expect(
    page.getByRole("link", { name: "Details of the selected picture (new tab)" }),
  ).toBeVisible();
  await page.keyboard.press("Delete");
  await expect(deep.locator("img")).toHaveCount(1);
  await expectSaved(page);
  expect((await stored()).match(/"type":"image"/g)).toHaveLength(3);
});

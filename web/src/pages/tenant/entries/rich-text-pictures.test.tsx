/** Pictures in rich text, and uploads that fields inside blocks wait for. */
import { create, type JsonObject } from "@bufbuild/protobuf";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { type Locator, userEvent } from "vitest/browser";
import { AssetKind } from "@/gen/cmsy/v1/media_pb";
import { ContentTypeKind, ContentTypeSchema } from "@/gen/cmsy/v1/schema_pb";
import { openPage, stored, typeIds } from "@/test/blocks";
import { assetIds, assetOf, bread, fakeUploads, fileOf, library, menu } from "@/test/media";
import { dropUploads } from "../media/upload-store";
import { type Block, isObject } from "./blocks";

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ["setTimeout", "clearTimeout"] });
  sessionStorage.clear();
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  dropUploads("bakery");
});

const pause = () => vi.advanceTimersByTimeAsync(1600);

const photo = create(ContentTypeSchema, {
  id: typeIds.hero,
  name: "photo",
  label: "Photo",
  kind: ContentTypeKind.BLOCK,
  fields: [
    {
      id: "image",
      name: "image",
      label: "Image",
      settings: { case: "media", value: { kinds: [AssetKind.IMAGE] } },
    },
    { id: "text", name: "text", label: "Text", settings: { case: "richText", value: {} } },
  ],
});
const page = create(ContentTypeSchema, {
  id: typeIds.page,
  name: "page",
  label: "Page",
  kind: ContentTypeKind.COLLECTION,
  fields: [
    {
      id: "content",
      name: "content",
      label: "Content",
      settings: { case: "blocks", value: { blockTypeIds: [typeIds.hero] } },
    },
  ],
});

const paragraph = (text?: string): JsonObject =>
  text ? { type: "paragraph", content: [{ type: "text", text }] } : { type: "paragraph" };
const picture = (asset: string): JsonObject => ({ type: "image", attrs: { asset } });

function open(content: Block[]) {
  const media = library(bread, menu);
  const opened = openPage(content, {}, media.services, [page, photo]);
  /** The rich text of each block, by block ID. */
  const texts = () =>
    Object.fromEntries(
      opened
        .saved()
        .map((block) => [
          block.id,
          isObject(block.data.text) ? block.data.text.content : undefined,
        ]),
    );
  return { ...opened, media, texts };
}

/** Opens a block and puts the cursor at the end of its text. */
async function edit(head: Locator, editor: Locator) {
  await head.click();
  await editor.click();
  await userEvent.keyboard("{Control>}{End}{/Control}");
}

function paste(target: Element, data: DataTransfer) {
  target.dispatchEvent(
    new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }),
  );
}

function files(...list: File[]) {
  const data = new DataTransfer();
  list.forEach((file) => data.items.add(file));
  return data;
}

const uploaded = assetOf({ id: "0199c000-0000-7000-8000-0000000000c9", fileName: "new.jpg" });

test("puts a picture of the library into the text", async () => {
  const { screen, texts, media } = open([
    stored("a", typeIds.hero, { text: { type: "doc", content: [paragraph("Bread")] } }),
  ]);
  const app = await screen;
  const editor = app.getByRole("textbox", { name: "Text" });
  await edit(app.getByRole("button", { name: /^Photo/ }), editor);

  await app.getByRole("button", { name: "Picture", exact: true }).click();
  const dialog = app.getByRole("dialog", { name: "Picture for Text" });
  await dialog.getByRole("button", { name: /bread\.jpg/ }).click();
  // Only pictures.
  expect(media.listed.mock.calls.at(-1)![0].kinds).toEqual([AssetKind.IMAGE]);

  await expect.element(dialog).not.toBeInTheDocument();
  await expect.element(app.getByRole("img", { name: "A loaf of bread" })).toBeVisible();
  await expect.element(editor).toHaveFocus();
  // The text goes on below the picture.
  await userEvent.keyboard("and more");
  await pause();
  await expect
    .poll(() => texts().a)
    .toEqual([paragraph("Bread"), picture(assetIds.bread), paragraph("and more")]);
});

test("selects and removes a picture with the keyboard, with a link to its details", async () => {
  const content = [paragraph("one"), picture(assetIds.bread), paragraph("two")];
  const { screen, texts } = open([stored("a", typeIds.hero, { text: { type: "doc", content } })]);
  const app = await screen;
  const editor = app.getByRole("textbox", { name: "Text" });
  await app.getByRole("button", { name: /^Photo/ }).click();
  await expect.element(app.getByRole("img", { name: "A loaf of bread" })).toBeVisible();
  await editor.getByText("one").click();
  const details = app.getByRole("link", { name: "Details of the selected picture (new tab)" });
  await expect.element(details).not.toBeInTheDocument();

  await userEvent.keyboard("{End}{ArrowRight}");

  await expect.element(details).toHaveAttribute("href", `/t/bakery/media/${assetIds.bread}`);
  await userEvent.keyboard("{Backspace}");
  await pause();
  await expect.poll(() => texts().a).toEqual([paragraph("one"), paragraph("two")]);
});

test("uploads a pasted picture and puts it where it was pasted", async () => {
  const sent = fakeUploads();
  const content = [paragraph("one"), paragraph("two")];
  const { screen, texts, media } = open([
    stored("a", typeIds.hero, { text: { type: "doc", content } }),
  ]);
  const app = await screen;
  const editor = app.getByRole("textbox", { name: "Text" });
  await app.getByRole("button", { name: /^Photo/ }).click();
  await editor.getByText("one").click();
  await userEvent.keyboard("{End}");

  paste(editor.element(), files(fileOf("new.jpg"), fileOf("menu.pdf", "application/pdf")));
  await expect.element(app.getByText("Only pictures can go into the text.")).toBeVisible();
  await expect.poll(() => sent.length).toBe(1);
  // The user goes on writing while the file uploads.
  await editor.getByText("two").click();
  await userEvent.keyboard("{End}!");
  media.add(uploaded);
  sent[0]!.done(uploaded);

  await pause();
  await expect
    .poll(() => texts().a)
    .toEqual([paragraph("one"), picture(uploaded.id), paragraph("two!")]);
});

test("leaves out pictures of other sites", async () => {
  const { screen, texts } = open([stored("a", typeIds.hero)]);
  const app = await screen;
  const editor = app.getByRole("textbox", { name: "Text" });
  await edit(app.getByRole("button", { name: /^Photo/ }), editor);
  const data = new DataTransfer();
  data.setData("text/html", '<p>Look <img src="https://example.org/x.png"> here</p>');
  data.setData("text/plain", "Look here");

  paste(editor.element(), data);
  await pause();

  await expect.poll(() => JSON.stringify(texts().a)).toContain("Look");
  expect(JSON.stringify(texts().a)).not.toContain("image");
});

test("an upload goes to the right block, also after it moved and closed", async () => {
  const sent = fakeUploads();
  const { screen, texts, media, saved } = open([
    stored("a", typeIds.hero, { text: { type: "doc", content: [paragraph("first")] } }),
    stored("b", typeIds.hero),
  ]);
  const app = await screen;
  const head = app.getByRole("button", { name: /^Photo/ }).first();
  await head.click();
  const editor = app.getByRole("textbox", { name: "Text" });
  await editor.click();
  paste(editor.element(), files(fileOf("new.jpg")));
  await userEvent.upload(
    await openPicker(app.getByRole("button", { name: "Choose file: Image" })),
    [fileOf("cover.jpg")],
  );
  await expect.poll(() => sent.length).toBe(2);
  await app.getByRole("dialog").getByRole("button", { name: "Cancel", exact: true }).click();

  await app.getByRole("button", { name: "Move Photo 1 down" }).click();
  await app.getByRole("button", { name: /^Photo/, expanded: true }).click();
  await expect.element(editor).not.toBeInTheDocument();

  media.add(uploaded);
  const cover = assetOf({ id: "0199c000-0000-7000-8000-0000000000ca", fileName: "cover.jpg" });
  media.add(cover);
  sent[0]!.done(uploaded);
  sent[1]!.done(cover);
  await pause();

  await expect.poll(() => saved().map((block) => block.id)).toEqual(["b", "a"]);
  await expect.poll(() => texts().a).toEqual([paragraph("first"), picture(uploaded.id)]);
  expect(saved()[1]!.data.image).toBe(cover.id);
  expect(saved()[0]!.data).toEqual({});
});

test("uploads a dropped picture and puts it where it was dropped", async () => {
  const sent = fakeUploads();
  const content = [paragraph("one"), paragraph("two")];
  const { screen, texts, media } = open([
    stored("a", typeIds.hero, { text: { type: "doc", content } }),
  ]);
  const app = await screen;
  const editor = app.getByRole("textbox", { name: "Text" });
  await app.getByRole("button", { name: /^Photo/ }).click();
  const second = editor.getByText("two");
  await expect.element(second).toBeVisible();
  const box = second.element().getBoundingClientRect();
  const drop = new DragEvent("drop", {
    dataTransfer: files(fileOf("new.jpg")),
    bubbles: true,
    cancelable: true,
    // At the end of the second line.
    clientX: box.right - 1,
    clientY: box.top + box.height / 2,
  });

  second.element().dispatchEvent(drop);

  // The browser does not open the file.
  expect(drop.defaultPrevented).toBe(true);
  await expect.poll(() => sent.length).toBe(1);
  media.add(uploaded);
  sent[0]!.done(uploaded);
  await pause();
  await expect
    .poll(() => JSON.stringify(texts().a))
    .toContain(JSON.stringify(picture(uploaded.id)));
});

test("tells if the block of an upload was removed", async () => {
  const sent = fakeUploads();
  const { screen, saved, media } = open([stored("a", typeIds.hero), stored("b", typeIds.hero)]);
  const app = await screen;
  await app
    .getByRole("button", { name: /^Photo/ })
    .first()
    .click();
  const editor = app.getByRole("textbox", { name: "Text" });
  await editor.click();
  paste(editor.element(), files(fileOf("new.jpg")));
  await expect.poll(() => sent.length).toBe(1);

  await app.getByRole("button", { name: "More actions for Photo 1" }).click();
  await app.getByRole("menuitem", { name: "Remove" }).click();
  media.add(uploaded);
  sent[0]!.done(uploaded);
  await pause();

  await expect.element(app.getByText(/but not in their field: new\.jpg/)).toBeVisible();
  await expect.poll(() => saved().map((block) => block.id)).toEqual(["b"]);
  expect(saved()[0]!.data).toEqual({});
});

/** Opens the picker of a media field and gives its file input. */
async function openPicker(button: Locator) {
  await button.click();
  await expect.poll(() => document.querySelector('input[type="file"]')).not.toBeNull();
  return document.querySelector<HTMLInputElement>('input[type="file"]')!;
}

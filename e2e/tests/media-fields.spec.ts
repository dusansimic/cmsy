// Media fields in the entry form, and the texts and the focus point of a picture.
import type { Locator, Page } from "@playwright/test";
import {
  addLanguage,
  asTenant,
  type ContentType,
  createEntry,
  createType,
  createUser,
  entryId,
  expect,
  expectSaved,
  getDraft,
  reload,
  rpc,
  signIn,
  test,
  visit,
} from "../fixtures.ts";
import { fileInput, getAsset, listAssets, png, sample, tiles, upload } from "../media.ts";

const button = (within: Page | Locator, name: string) =>
  within.getByRole("button", { name, exact: true });
const input = (within: Page | Locator, label: string) => within.getByLabel(label, { exact: true });
const field = (page: Page, label: string) =>
  page.getByRole("group", { name: new RegExp(`^${label}`) });
const chosen = (page: Page, label: string) => field(page, label).getByRole("listitem");
const title = (page: Page) => page.getByRole("textbox", { name: /^Title/ });

test("a media field made in the UI takes its kinds and keeps the order", async ({
  page,
  api,
  tenant,
}) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const type = await createType(page.request, tenant, {
    name: "gallery",
    label: "Gallery",
    titleField: "title",
    fields: [{ name: "title", label: "Title", text: {} }],
  });
  const home = `/t/${tenant.slug}`;

  await visit(page, `${home}/types/gallery`);
  const fields: [label: string, settings: string[]][] = [
    ["Pictures", ["More than one file", "Pictures"]],
    ["Sound", ["Audio"]],
  ];
  for (const [label, settings] of fields) {
    await button(page, "Add field").click();
    const dialog = page.getByRole("dialog", { name: "Add field" });
    await button(dialog, "Media").click();
    await input(dialog, "Label").fill(label);
    for (const setting of settings) {
      await dialog.getByRole("checkbox", { name: setting, exact: true }).check();
    }
    await button(dialog, "Add field").click();
    await expect(dialog).toBeHidden();
  }
  await button(page, "Review changes").click();
  const review = page.getByRole("dialog", { name: "Review changes" });
  await button(review, "Apply changes").click();
  await expect(page.getByText("The content type Gallery is saved.")).toBeVisible();

  const ids = new Map<string, string>();
  for (const [index, name] of ["red", "green", "blue"].entries()) {
    const color = [0, 0, 0];
    color[index] = 200;
    const asset = await upload(page.request, tenant, `${name}.png`, png(40, 30, color));
    ids.set(name, asset.id);
  }
  await upload(page.request, tenant, "note.txt", Buffer.from("A note.\n"));
  await upload(page.request, tenant, "sound.mp3", sample("sound.mp3"));

  // The dialog of a field shows only the kinds of the field.
  await visit(page, `${home}/content/gallery/new`);
  await title(page).fill("Colors");
  await button(field(page, "Sound"), "Choose file: Sound").click();
  const sound = page.getByRole("dialog", { name: "Choose file: Sound" });
  await expect(tiles(sound)).toHaveText([/sound\.mp3/]);
  await expect(fileInput(sound)).toHaveAttribute("accept", "audio/*");
  await sound.getByRole("button", { name: /sound\.mp3/ }).click();
  await expect(chosen(page, "Sound")).toContainText("sound.mp3");

  await button(field(page, "Pictures"), "Add files: Pictures").click();
  const picker = page.getByRole("dialog", { name: "Add files: Pictures" });
  await expect(tiles(picker)).toHaveCount(3);
  for (const name of ["red", "green", "blue"]) {
    const tile = picker.getByRole("button", { name: new RegExp(`${name}\\.png`) });
    await tile.click();
    await expect(tile).toHaveAttribute("aria-pressed", "true");
  }
  // An upload of another kind stays in the library, but not in the field.
  await fileInput(picker).setInputFiles({
    name: "late.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("Too late.\n"),
  });
  await expect(picker.getByRole("alert")).toHaveText(
    "Uploaded, but this field does not accept these files: late.txt",
  );
  await button(picker, "Done").click();

  const pictures = chosen(page, "Pictures");
  await expect(pictures).toHaveText([/red\.png/, /green\.png/, /blue\.png/]);
  await button(page, "Move blue.png up").click();
  await button(page, "Move blue.png up").click();
  await expect(pictures).toHaveText([/blue\.png/, /red\.png/, /green\.png/]);
  await button(page, "Remove red.png").click();
  await expect(pictures).toHaveText([/blue\.png/, /green\.png/]);
  await expectSaved(page);
  const id = await entryId(page);
  // The type again, with the fields that the UI made.
  const { types } = await rpc<{ types: ContentType[] }>(
    page.request,
    "SchemaService/ListContentTypes",
    {},
    asTenant(tenant),
  );
  const made = types.find((item) => item.id === type.id)!;
  const sounds = await listAssets(page.request, tenant, { search: "sound" });
  expect((await getDraft(page.request, tenant, made, id)).shared).toEqual({
    title: "Colors",
    pictures: [ids.get("blue"), ids.get("green")],
    sound: sounds[0]!.id,
  });
  await reload(page);
  await expect(pictures).toHaveText([/blue\.png/, /green\.png/]);
  await expect(chosen(page, "Sound")).toContainText("sound.mp3");
});

test("the publish dialog leads to a required picture, and its texts are for each language", async ({
  page,
  api,
  tenant,
}) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  await addLanguage(page.request, tenant, "sr", "Serbian");
  const type = await createType(page.request, tenant, {
    name: "article",
    label: "Article",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", translated: true, text: {} },
      { name: "photo", label: "Photo", required: true, media: { kinds: ["ASSET_KIND_IMAGE"] } },
    ],
  });
  const picture = await upload(page.request, tenant, "field.png", png(400, 200));
  const entry = await createEntry(
    page.request,
    tenant,
    type,
    {},
    { en: { title: "Harvest" }, sr: { title: "Žetva" } },
  );
  const address = `/t/${tenant.slug}/content/article/${entry.id}`;

  await visit(page, address);
  await button(page, "Publish").click();
  const publish = page.getByRole("dialog", { name: "Publish" });
  await publish.getByRole("button", { name: "Photo: Enter a value." }).click();
  await expect(publish).toBeHidden();
  await expect(field(page, "Photo")).toBeInViewport();
  await expect(field(page, "Photo")).toContainText("Enter a value.");

  await button(field(page, "Photo"), "Choose file: Photo").click();
  await page.getByRole("button", { name: /field\.png/ }).click();
  await expect(chosen(page, "Photo")).toContainText("No alternative text in en.");
  await expectSaved(page);
  await page.getByRole("tab", { name: /Serbian/ }).click();
  await expect(chosen(page, "Photo")).toContainText("No alternative text in Serbian.");

  // The page of the file opens in another tab.
  const popup = page.waitForEvent("popup");
  await chosen(page, "Photo").getByRole("link").click();
  const details = await popup;
  await input(details, "Alternative text: en").fill("A field of wheat");
  await input(details, "Alternative text: Serbian").fill("Polje pšenice");

  // The focus point by the keyboard.
  const across = details.getByRole("slider", { name: "Horizontal position" });
  const down = details.getByRole("slider", { name: "Vertical position" });
  await across.focus();
  await details.keyboard.press("Home");
  await details.keyboard.press("ArrowRight");
  await details.keyboard.press("ArrowRight");
  await details.keyboard.press("Tab");
  await expect(down).toBeFocused();
  await details.keyboard.press("End");
  await expect(across).toHaveAttribute("aria-valuetext", "2% from the left");
  await expect(down).toHaveAttribute("aria-valuetext", "100% from the top");
  await button(details, "Save").click();
  await expect(details.getByText("Saved.", { exact: true })).toBeVisible();
  expect(await getAsset(page.request, tenant, picture.id)).toMatchObject({
    focus: { x: 0.02, y: 1 },
    altTexts: [
      { locale: "en", text: "A field of wheat" },
      { locale: "sr", text: "Polje pšenice" },
    ],
  });

  // And by a click on the picture.
  const area = details.getByTestId("focus-picture");
  const box = (await area.boundingBox())!;
  await area.click({ position: { x: box.width * 0.25, y: box.height * 0.75 } });
  await button(details, "Save").click();
  await expect
    .poll(async () => (await getAsset(page.request, tenant, picture.id)).focus?.x)
    .toBeCloseTo(0.25, 1);
  expect((await getAsset(page.request, tenant, picture.id)).focus?.y).toBeCloseTo(0.75, 1);
  await reload(details);
  await expect(down).toHaveValue(/^7[4-6]$/);
  await details.close();

  await reload(page);
  await expect(chosen(page, "Photo")).toContainText("field.png");
  await expect(chosen(page, "Photo")).not.toContainText("No alternative text");
  await button(page, "Publish").click();
  await publish.getByRole("button", { name: "Publish" }).click();
  await expect(page.getByText("The entry is published.")).toBeVisible();
});

test("publishing refuses a file of a kind that the field does not accept", async ({
  page,
  api,
  tenant,
}) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const type = await createType(page.request, tenant, {
    name: "banner",
    label: "Banner",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", text: {} },
      { name: "image", label: "Image", media: { kinds: ["ASSET_KIND_IMAGE"] } },
    ],
  });
  const text = await upload(page.request, tenant, "words.txt", Buffer.from("Words.\n"));
  const entry = await createEntry(page.request, tenant, type, { title: "Sale", image: text.id });

  await visit(page, `/t/${tenant.slug}/content/banner/${entry.id}`);
  await button(page, "Publish").click();
  const publish = page.getByRole("dialog", { name: "Publish" });
  await expect(
    publish.getByRole("button", { name: "Image: This field does not accept this kind of file." }),
  ).toBeVisible();
});

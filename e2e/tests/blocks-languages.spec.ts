// Blocks fields with languages: a translated and a shared one, translation
// turned on and off with pictures in blocks, and a language added and removed.
import type { Locator } from "@playwright/test";
import {
  accepts,
  blockType,
  button,
  cards,
  changeType,
  field,
  fieldId,
  openAll,
  textbox,
} from "../blocks.ts";
import {
  addLanguage,
  asTenant,
  createType,
  createUser,
  entryId,
  expect,
  expectSaved,
  getDraft,
  reload,
  rpc,
  session,
  signIn,
  test,
  visit,
} from "../fixtures.ts";
import { png, tiles, upload } from "../media.ts";

test("translated and shared blocks keep their values and pictures", async ({
  page,
  browser,
  api,
  tenant,
}) => {
  test.slow();
  const { page: editor } = await session(browser, api, tenant, "ROLE_ADMIN");
  const request = editor.request;
  await addLanguage(request, tenant, "sr", "Serbian");
  const card = await blockType(request, tenant, "card", "Card", [
    { name: "title", label: "Title", text: {} },
    { name: "picture", label: "Picture", media: {} },
  ]);
  const type = await createType(request, tenant, {
    name: "page",
    label: "Page",
    fields: [
      { name: "title", label: "Title", text: {} },
      { name: "content", label: "Content", translated: true, ...accepts(card) },
      { name: "footer", label: "Footer", ...accepts(card) },
    ],
  });
  const picture = async (name: string, color: number[]) =>
    (await upload(request, tenant, `${name}.png`, png(30, 20, color))).id;
  const ids = {
    english: await picture("english", [200, 0, 0]),
    serbian: await picture("serbian", [0, 200, 0]),
    footer: await picture("footer", [0, 0, 200]),
    german: await picture("german", [200, 200, 0]),
  };

  await signIn(page, tenant, await createUser(api, tenant));
  await visit(page, `/t/${tenant.slug}/content/page/new`);
  const tab = (name: RegExp) => page.getByRole("tab", { name });
  const list = (label: string) => cards(page, label);
  const choose = async (within: Locator, name: string) => {
    await button(within, /^(Choose|Change) file: Picture$/).click();
    const picker = page.getByRole("dialog", { name: /file: Picture$/ });
    await tiles(picker)
      .getByRole("button", { name: new RegExp(`${name}\\.png`) })
      .click();
    await expect(picker).toBeHidden();
  };
  // With one accepted type, the block comes at once.
  await button(page, "Add block: Content").click();
  await textbox(list("Content").nth(0), "Title").fill("Hello");
  await choose(list("Content").nth(0), "english");
  await button(page, "Add block: Footer").click();
  await textbox(list("Footer").nth(0), "Title").fill("Contact");
  await choose(list("Footer").nth(0), "footer");

  await tab(/^Serbian/).click();
  await button(page, "Copy from en").click();
  await openAll(page);
  await textbox(list("Content").nth(0), "Title").fill("Zdravo");
  await choose(list("Content").nth(0), "serbian");
  await expectSaved(page);
  const id = await entryId(page);
  const card1 = (title: string, asset: string) => ({
    id: expect.any(String),
    type: card.id,
    data: { [fieldId(card, "title")]: title, [fieldId(card, "picture")]: asset },
  });
  const draft = () => getDraft(request, tenant, type, id);
  let now = await draft();
  expect(now.locales.en!.content).toEqual([card1("Hello", ids.english)]);
  expect(now.locales.sr!.content).toEqual([card1("Zdravo", ids.serbian)]);
  expect(now.shared.footer).toEqual([card1("Contact", ids.footer)]);

  const uses = async () => {
    const found: Record<string, number> = {};
    for (const [name, asset] of Object.entries(ids)) {
      const { total } = await rpc<{ total?: string }>(
        request,
        "AssetService/ListAssetUses",
        { id: asset },
        asTenant(tenant),
      );
      found[name] = Number(total ?? 0);
    }
    return found;
  };
  expect(await uses()).toEqual({ english: 1, serbian: 1, footer: 1, german: 0 });
  const publish = async () => {
    const { entry } = await draft();
    await rpc(
      request,
      "EntryService/PublishEntry",
      { id, revision: entry.revision, locales: ["en", "sr"] },
      asTenant(tenant),
    );
  };
  await publish();

  // Translation off, while the writer has an edit in a block of the default
  // language: the blocks of that language stay.
  await tab(/^en/).click();
  await textbox(list("Content").nth(0), "Title").fill("Hello again");
  await changeType(
    request,
    tenant,
    type.id,
    (value) => {
      field(value, "content").translated = false;
    },
    [],
    ["content"],
  );
  await expectSaved(page);
  await reload(page);
  await openAll(page);
  await expect(textbox(list("Content").nth(0), "Title")).toHaveValue("Hello again");
  now = await draft();
  expect(now.shared.content).toEqual([card1("Hello again", ids.english)]);
  expect(await uses()).toEqual({ english: 1, serbian: 0, footer: 1, german: 0 });

  // Translation on for the shared field: the default language gets the value. A
  // type without translated fields has no other languages.
  await changeType(request, tenant, type.id, (value) => {
    field(value, "footer").translated = true;
  });
  now = await draft();
  expect(now.locales.en!.footer).toEqual([card1("Contact", ids.footer)]);
  expect(Object.keys(now.locales)).toEqual(["en"]);
  expect(now.shared.footer).toBeUndefined();
  expect(await uses()).toEqual({ english: 1, serbian: 0, footer: 1, german: 0 });

  // A new language: a copy, with a picture of its own.
  await addLanguage(request, tenant, "de", "German");
  await reload(page);
  await tab(/^German/).click();
  await button(page, "Copy from en").click();
  await openAll(page);
  await choose(list("Footer").nth(0), "german");
  await expectSaved(page);
  expect(await uses()).toEqual({ english: 1, serbian: 0, footer: 1, german: 1 });
  expect((await draft()).locales.de!.footer).toEqual([card1("Contact", ids.german)]);

  // And the language is removed again.
  await rpc(request, "LocaleService/UpdateLocale", { code: "de", hidden: true }, asTenant(tenant));
  await rpc(
    request,
    "LocaleService/DeleteLocale",
    { code: "de", confirmCode: "de" },
    asTenant(tenant),
  );
  expect(await uses()).toEqual({ english: 1, serbian: 0, footer: 1, german: 0 });
  await reload(page);
  await expect(tab(/^German/)).toHaveCount(0);
  await openAll(page);
  await expect(list("Footer")).toHaveCount(1);
  await expect(list("Content")).toHaveCount(1);
  await editor.context().close();
});

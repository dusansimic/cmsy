// The block types change while a writer has a page open. No edit of a visible
// value is lost, and hidden values do not go live without a new publishing.
import type { APIRequestContext, Browser, Page } from "@playwright/test";
import {
  accepts,
  asList,
  block,
  type Block,
  blockType,
  button,
  cards,
  changeType,
  field,
  fieldId,
  heads,
  openAll,
  textbox,
} from "../blocks.ts";
import {
  asTenant,
  createEntry,
  createType,
  createUser,
  expect,
  expectSaved,
  reload,
  rpc,
  session,
  signIn,
  type Tenant,
  test,
  type Values,
  visit,
} from "../fixtures.ts";

/**
 * A published page with a Hero, a Section with a Card, and a second Hero, which
 * a writer has open.
 */
async function open(page: Page, browser: Browser, api: APIRequestContext, tenant: Tenant) {
  const { page: editor } = await session(browser, api, tenant, "ROLE_ADMIN");
  const title = { name: "title", label: "Title", text: {} };
  const sub = { name: "sub", label: "Subtitle", text: {} };
  const request = editor.request;
  const hero = await blockType(request, tenant, "hero", "Hero", [title, sub], "title");
  const card = await blockType(request, tenant, "card", "Card", [title, sub], "title");
  const section = await blockType(
    request,
    tenant,
    "section",
    "Section",
    [title, { name: "cards", label: "Cards", ...accepts(card) }],
    "title",
  );
  const type = await createType(request, tenant, {
    name: "page",
    label: "Page",
    fields: [{ name: "content", label: "Content", ...accepts(hero, section) }],
  });
  const entry = await createEntry(request, tenant, type, {
    content: [
      block(hero, { title: "Apple", sub: "Sweet" }),
      block(section, { title: "Middle", cards: [block(card, { title: "One", sub: "First" })] }),
      block(hero, { title: "Zebra", sub: "Striped" }),
    ],
  });

  const content = type.fields[0]!.id;
  const read = async () => {
    const { entry: now } = await rpc<{
      entry: { revision: string; draft: { shared?: Values }; published?: { shared?: Values } };
    }>(request, "EntryService/GetEntry", { id: entry.id }, asTenant(tenant));
    return now;
  };
  const publish = async () => {
    const { revision } = await read();
    await rpc(request, "EntryService/PublishEntry", { id: entry.id, revision }, asTenant(tenant));
  };
  await publish();
  const draft = async () => asList((await read()).draft.shared?.[content]);
  const published = async () => asList((await read()).published?.shared?.[content]);
  const value = (blocks: Block[], at: number, name: string) =>
    blocks[at]!.data[fieldId(at === 1 ? section : hero, name)];
  const inner = (blocks: Block[]) => asList(blocks[1]!.data[fieldId(section, "cards")]);

  await signIn(page, tenant, await createUser(api, tenant));
  const address = `/t/${tenant.slug}/content/page/${entry.id}`;
  await visit(page, address);
  await openAll(page);
  const list = cards(page, "Content");
  await expect(textbox(list.nth(2), "Title")).toHaveValue("Zebra");

  return {
    editor,
    entry,
    hero,
    card,
    section,
    type,
    draft,
    published,
    publish,
    value,
    inner,
    list,
    address,
  };
}

const changed = (page: Page) => page.getByText(/^The content type changed\./);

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

test("renamed and hidden parts of block types lose no edit", async ({
  page,
  browser,
  api,
  tenant,
}) => {
  const data = await open(page, browser, api, tenant);
  const { editor, hero, card, draft, published, publish, value, inner, list } = data;
  const request = editor.request;
  const cardBox = (name: string) => textbox(cards(list.nth(1), "Cards").nth(0), name);

  // A new name of a type and of a field. The writer goes on.
  await changeType(request, tenant, hero.id, (type) => {
    type.name = "banner";
    type.label = "Banner";
    const headline = field(type, "title");
    headline.name = "headline";
    headline.label = "Headline";
    type.titleField = "headline";
  });
  await textbox(list.nth(0), "Title").fill("Apple pie");
  await expectSaved(page);
  expect(value(await draft(), 0, "title")).toBe("Apple pie");
  await reload(page);
  await openAll(page);
  await expect(textbox(list.nth(0), "Headline")).toHaveValue("Apple pie");
  await expect(heads(page, "Content")).toHaveText([
    "Banner Apple pie",
    "Section Middle",
    "Banner Zebra",
  ]);

  // A field is hidden while the writer has an edit of it, and others.
  let save = await holdSave(page);
  await textbox(list.nth(0), "Subtitle").fill("Too late");
  await textbox(list.nth(2), "Headline").fill("Zebra crossing");
  await cardBox("Title").fill("One of one");
  await save.arrived;
  await changeType(request, tenant, hero.id, (type) => {
    field(type, "sub").hidden = true;
  });
  save.release();
  await expect(changed(page)).toBeVisible();
  await expect(textbox(list.nth(0), "Subtitle")).toHaveCount(0);
  await expectSaved(page);
  await expect(textbox(list.nth(2), "Headline")).toHaveValue("Zebra crossing");
  await expect(cardBox("Title")).toHaveValue("One of one");
  let now = await draft();
  expect(value(now, 2, "title")).toBe("Zebra crossing");
  expect(inner(now)[0]!.data[fieldId(card, "title")]).toBe("One of one");
  expect(now[0]!.data[fieldId(hero, "sub")]).toBeUndefined();

  // Publishing without the hidden field, then it is visible again: the draft
  // has the old values, the website does not.
  await publish();
  await changeType(request, tenant, hero.id, (type) => {
    field(type, "sub").hidden = false;
  });
  now = await draft();
  expect([value(now, 0, "sub"), value(now, 2, "sub")]).toEqual(["Sweet", "Striped"]);
  let live = await published();
  expect([value(live, 0, "sub"), value(live, 2, "sub")]).toEqual([undefined, undefined]);
  await publish();
  live = await published();
  expect(value(live, 0, "sub")).toBe("Sweet");

  // A block type is hidden while the writer works on a block of it.
  await reload(page);
  await openAll(page);
  save = await holdSave(page);
  await textbox(list.nth(0), "Headline").fill("Too late as well");
  await cardBox("Subtitle").fill("Kept");
  await save.arrived;
  await changeType(request, tenant, hero.id, (type) => {
    type.hidden = true;
  });
  save.release();
  await expect(changed(page)).toBeVisible();
  await expect(
    page.getByText("This block type is hidden. The website does not show the block."),
  ).toHaveCount(2);
  await expectSaved(page);
  now = await draft();
  expect(now.map((item) => item.data)[0]).toEqual({});
  expect(inner(now)[0]!.data[fieldId(card, "sub")]).toBe("Kept");

  // A move of the hidden block keeps its values.
  await button(page, "Move Banner 3 up").click();
  await expectSaved(page);
  await publish();
  live = await published();
  expect(live.map((item) => item.type)).toEqual([data.section.id]);
  await changeType(request, tenant, hero.id, (type) => {
    type.hidden = false;
  });
  now = await draft();
  expect(now.map((item) => item.data[fieldId(hero, "title")])).toEqual([
    "Apple pie",
    "Zebra crossing",
    undefined,
  ]);
  // Nothing of the hidden type is live before a new publishing.
  live = await published();
  expect(live.map((item) => item.type)).toEqual([data.section.id]);
  await editor.context().close();
});

test("a removed accepted type and a deleted field lose no edit", async ({
  page,
  browser,
  api,
  tenant,
}) => {
  const data = await open(page, browser, api, tenant);
  const { editor, hero, card, section, type, draft, published, value, inner, list } = data;
  const request = editor.request;
  const cardBox = (name: string) => textbox(cards(list.nth(1), "Cards").nth(0), name);

  // The field does not accept Hero any more. The blocks stay and can be edited.
  await changeType(request, tenant, type.id, (now) => {
    field(now, "content").blocks = { blockTypeIds: [section.id] };
  });
  await textbox(list.nth(0), "Title").fill("Apple pie");
  await expectSaved(page);
  expect(value(await draft(), 0, "title")).toBe("Apple pie");
  await reload(page);
  await openAll(page);
  await expect(
    page.getByText(
      "This field does not accept this type of block now. You cannot publish the entry with it.",
    ),
  ).toHaveCount(2);
  await expect(textbox(list.nth(0), "Title")).toHaveValue("Apple pie");
  const refusedPublish = await request.post("/rpc/cmsy.v1.EntryService/PublishEntry", {
    data: {
      id: data.entry.id,
      revision: (
        await rpc<{ entry: { revision: string } }>(
          request,
          "EntryService/GetEntry",
          { id: data.entry.id },
          asTenant(tenant),
        )
      ).entry.revision,
    },
    headers: asTenant(tenant),
  });
  expect(await refusedPublish.text()).toContain("BLOCK_TYPE");
  await changeType(request, tenant, type.id, (now) => {
    field(now, "content").blocks = { blockTypeIds: [hero.id, section.id] };
  });

  // A field is hidden and deleted permanently while the writer edits it.
  await reload(page);
  await openAll(page);
  const save = await holdSave(page);
  await cardBox("Subtitle").fill("Goes away with its field");
  await cardBox("Title").fill("One stays");
  await textbox(list.nth(2), "Title").fill("Zebra stays");
  await save.arrived;
  await changeType(request, tenant, card.id, (now) => {
    field(now, "sub").hidden = true;
  });
  await changeType(request, tenant, card.id, () => {}, ["sub"]);
  save.release();
  await expect(changed(page)).toBeVisible();
  await expectSaved(page);
  await expect(cardBox("Subtitle")).toHaveCount(0);
  await expect(cardBox("Title")).toHaveValue("One stays");
  await expect(textbox(list.nth(2), "Title")).toHaveValue("Zebra stays");
  const now = await draft();
  expect(inner(now)[0]!.data).toEqual({ [fieldId(card, "title")]: "One stays" });
  expect(value(now, 2, "title")).toBe("Zebra stays");
  // The deleted field is also not in the published version.
  expect(inner(await published())[0]!.data).toEqual({ [fieldId(card, "title")]: "One" });
  await editor.context().close();
});

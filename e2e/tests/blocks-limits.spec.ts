// The limits of the blocks: 500 blocks, 1 MB, and one level of blocks inside a
// block.
import {
  asList,
  block,
  blockType,
  button,
  cards,
  fieldId,
  openAll,
  site,
  stored,
  textbox,
  toggle,
} from "../blocks.ts";
import {
  asTenant,
  createEntry,
  createUser,
  expect,
  expectSaved,
  getDraft,
  refused,
  reload,
  rpc,
  saveEntry,
  saveState,
  signIn,
  test,
  visit,
} from "../fixtures.ts";

test("500 blocks are the most, and a page with them opens fast", async ({ page, api, tenant }) => {
  test.slow();
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const types = await site(page.request, tenant);
  const { hero, card, section } = types;
  const heroes = Array.from({ length: 497 }, (_, index) =>
    block(hero, { title: `Hero number ${index + 1}` }),
  );
  const entry = await createEntry(page.request, tenant, types.page, {
    title: "Large",
    content: [
      block(section, { title: "Holder", cards: [block(card, { title: "Only card" })] }),
      ...heroes,
    ],
  });
  const top = cards(page, "Content");
  const server = () => stored(page.request, tenant, types, entry.id);

  const start = Date.now();
  await visit(page, `/t/${tenant.slug}/content/page/${entry.id}`);
  await expect(top).toHaveCount(498);
  // The last button of the list answers, so the page is ready.
  await toggle(top.nth(497)).click();
  await expect(textbox(top.nth(497), "Title")).toHaveValue("Hero number 497");
  const opened = Date.now() - start;
  test.info().annotations.push({ type: "speed", description: `500 blocks open in ${opened} ms` });
  console.log(`500 closed blocks: ${opened} ms to load, show and open the last one`);
  expect(opened).toBeLessThan(15_000);
  await toggle(top.nth(497)).click();

  // A copy of the Section gives 501 blocks, so the form does not make it.
  const message = page.getByText("A field can have at most 500 blocks, also inside blocks.");
  await button(page, "More actions for Section 1 “Holder”").click();
  await page.getByRole("menuitem", { name: "Duplicate" }).click();
  await expect(message).toBeVisible();
  await expect(top).toHaveCount(498);
  await button(page, "Dismiss message").click();

  // Another user adds one block, and this user adds one. The server refuses the
  // 501 blocks of both, and the form says why and keeps everything.
  const { content } = (await getDraft(page.request, tenant, types.page, entry.id)).shared;
  await saveEntry(page.request, tenant, types.page, entry.id, {
    content: [...asList(content), block(hero, { title: "Of the other" })],
  });
  await button(page, "Add block: Content").click();
  const picker = page.getByRole("dialog", { name: "Add a block" });
  await button(picker, "Hero").click();
  await expect(saveState(page)).toContainText("Not saved");
  await expect(message.first()).toBeVisible();
  await expect(top).toHaveCount(500);
  expect(await server()).toHaveLength(499);

  // With one Hero less there are 500, and all is saved.
  await button(page, "More actions for Hero 498 “Hero number 497”").click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await button(page.getByRole("alertdialog"), "Remove block").click();
  await expectSaved(page);
  await expect(message).toHaveCount(0);
  const after = await server();
  expect(after).toHaveLength(499);
  expect(after[0]!.data[fieldId(section, "cards")]).toHaveLength(1);

  // At 500, no list takes more, also not the one inside a block.
  await toggle(top.nth(0)).click();
  for (const add of [button(page, "Add block: Content"), button(top.nth(0), "Add block: Cards")]) {
    await expect(add).toHaveAttribute("aria-disabled", "true");
    await expect(add).toHaveAccessibleDescription(
      "This field has the maximum number of blocks (500).",
    );
  }

  // The server refuses 501 blocks, also from another client.
  const { entry: now } = await rpc<{ entry: { revision: string } }>(
    page.request,
    "EntryService/GetEntry",
    { id: entry.id },
    asTenant(tenant),
  );
  const many = Array.from({ length: 501 }, () => block(hero));
  const response = await page.request.post("/rpc/cmsy.v1.EntryService/SaveEntry", {
    data: {
      id: entry.id,
      revision: now.revision,
      changes: { shared: { [fieldId(types.page, "content")]: many } },
    },
    headers: asTenant(tenant),
  });
  expect(response.ok()).toBe(false);
  expect(await response.text()).toContain("ENTRY_INVALID");
});

test("the blocks of a field have at most 1 MB", async ({ page, api, tenant }) => {
  test.slow();
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const types = await site(page.request, tenant, {
    card: [{ name: "text", label: "Text", longText: {} }],
  });
  const { card, section } = types;
  const long = "a".repeat(99_000);
  const entry = await createEntry(page.request, tenant, types.page, {
    title: "Heavy",
    content: [
      block(section, {
        title: "Holder",
        cards: Array.from({ length: 10 }, (_, index) =>
          block(card, { title: `Card ${index + 1}`, text: long }),
        ),
      }),
    ],
  });
  const address = `/t/${tenant.slug}/content/page/${entry.id}`;
  await visit(page, address);
  const holder = cards(page, "Content").nth(0);
  await toggle(holder).click();
  await button(holder, "Add block: Cards").click();
  const added = cards(holder, "Cards").nth(10);
  await textbox(added, "Title").fill("Too much");
  await textbox(added, "Text").fill(long);
  await expect(saveState(page)).toContainText("Not saved");
  const message = page.getByText(
    "The blocks of this field are larger than 1 MB. Make the content shorter.",
  );
  await expect(message.first()).toBeVisible();
  await expect(textbox(added, "Text")).toHaveValue(long);
  await textbox(added, "Text").fill("Short");
  await expectSaved(page);
  await expect(message).toHaveCount(0);
  await reload(page);
  await openAll(page);
  await expect(textbox(added, "Text")).toHaveValue("Short");
});

test("blocks go one level into a block, not two", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const types = await site(page.request, tenant);
  const { card, section } = types;
  const box = await blockType(page.request, tenant, "box", "Box", [
    { name: "title", label: "Title", text: {} },
  ]);

  // A type that a block accepts cannot get blocks itself.
  await visit(page, `/t/${tenant.slug}/types/card`);
  await button(page, "Add field").click();
  const dialog = page.getByRole("dialog", { name: "Add field" });
  const kind = button(dialog, "Blocks");
  await expect(kind).toHaveAttribute("aria-disabled", "true");
  await expect(dialog).toContainText("Not possible here: another block type accepts this one.");
  await page.keyboard.press("Escape");

  // A blocks field of a block offers only types without blocks.
  await visit(page, `/t/${tenant.slug}/types/box`);
  await button(page, "Add field").click();
  await button(dialog, "Blocks").click();
  await expect(dialog.getByRole("checkbox", { name: "Card" })).toBeVisible();
  await expect(dialog.getByRole("checkbox", { name: "Section" })).toHaveCount(0);
  await expect(dialog).toContainText(
    "Some block types are not in the list. Blocks can be only one level inside a block.",
  );

  // Also the server refuses a second level, in types and in values.
  const addBlocks = async (id: string, accepted: { id: string }) => {
    const { types: all } = await rpc<{ types: { id: string; fields: object[] }[] }>(
      page.request,
      "SchemaService/ListContentTypes",
      {},
      asTenant(tenant),
    );
    const type = all.find((item) => item.id === id)!;
    const more = { name: "more", label: "More", blocks: { blockTypeIds: [accepted.id] } };
    const change = { type: { ...type, fields: [...type.fields, more] } };
    return refused(page.request, tenant, "SchemaService/PlanChange", { change });
  };
  const notPossible = { code: "failed_precondition", reason: "ERROR_REASON_CHANGE_NOT_POSSIBLE" };
  expect(await addBlocks(card.id, box)).toEqual(notPossible);
  expect(await addBlocks(box.id, section)).toEqual(notPossible);

  const deep = block(card, { title: "Deep" });
  const content = [
    block(section, {
      title: "Outer",
      cards: [{ ...deep, data: { ...deep.data, [section.fields[1]!.id]: [block(card)] } }],
    }),
  ];
  const id = fieldId(types.page, "content");
  const response = await page.request.post("/rpc/cmsy.v1.EntryService/CreateEntry", {
    data: { typeId: types.page.id, values: { shared: { [id]: content } } },
    headers: asTenant(tenant),
  });
  // A block has no field for blocks here, so this is an unknown field.
  expect(await response.text()).toContain("SCHEMA_CHANGED");
});

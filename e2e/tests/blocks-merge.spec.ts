// Two users edit the blocks of one page at the same time.
import type { APIRequestContext, Browser, Page } from "@playwright/test";
import {
  block,
  button,
  cards,
  fieldId,
  heads,
  openAll,
  outline,
  site,
  stored,
  textbox,
} from "../blocks.ts";
import {
  createEntry,
  createUser,
  expect,
  expectSaved,
  session,
  signIn,
  type Tenant,
  test,
  visit,
} from "../fixtures.ts";
import { png, tiles, upload } from "../media.ts";

/** A page that two users have open. */
async function open(page: Page, browser: Browser, api: APIRequestContext, tenant: Tenant) {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const types = await site(page.request, tenant);
  const { hero, card, section } = types;
  const entry = await createEntry(page.request, tenant, types.page, {
    title: "Shared",
    content: [
      block(hero, { title: "Apple" }),
      block(section, {
        title: "Middle",
        cards: [block(card, { title: "One" }), block(card, { title: "Two" })],
      }),
      block(hero, { title: "Zebra" }),
    ],
  });
  const photo = await upload(page.request, tenant, "photo.png", png(30, 20));
  const address = `/t/${tenant.slug}/content/page/${entry.id}`;
  const other = (await session(browser, api, tenant)).page;
  for (const user of [page, other]) {
    await visit(user, address);
    await openAll(user);
    await expect(textbox(cards(user, "Content").nth(2), "Title")).toHaveValue("Zebra");
  }
  const server = () => stored(page.request, tenant, types, entry.id);
  return { types, entry, other, photo, server };
}

const top = (page: Page, index: number) => cards(page, "Content").nth(index);
/** The title of a block of the top list, not of the blocks inside it. */
const title = (page: Page, index: number) => textbox(top(page, index), "Title").first();
const card = (page: Page, index: number) =>
  textbox(cards(top(page, 1), "Cards").nth(index), "Title");
const merged = (page: Page) =>
  page.getByText("Somebody else saved this entry. Their changes are now in the form.");
const conflict = (page: Page) =>
  page.getByRole("dialog", { name: "Somebody else saved this entry" });

test("changes of different values of blocks stay without a question", async ({
  page,
  browser,
  api,
  tenant,
}) => {
  const { types, other, photo, server } = await open(page, browser, api, tenant);

  // Different blocks, also one inside a block.
  await title(page, 0).fill("Apple pie");
  await card(page, 0).fill("One of the first");
  await expectSaved(page);
  await card(other, 1).fill("Two of the second");
  await expect(merged(other)).toBeVisible();
  await expectSaved(other);
  await expect(title(other, 0)).toHaveValue("Apple pie");
  await expect(card(other, 0)).toHaveValue("One of the first");
  expect(outline(types, await server())).toEqual([
    "Apple pie",
    ["Middle", ["One of the first", "Two of the second"]],
    "Zebra",
  ]);

  // Different fields of one block. The first form is old now.
  await button(top(other, 0), "Choose file: Picture").click();
  const picker = other.getByRole("dialog", { name: "Choose file: Picture" });
  await tiles(picker)
    .getByRole("button", { name: /photo\.png/ })
    .click();
  await expectSaved(other);
  await title(page, 0).fill("Apple tart");
  await expectSaved(page);
  await expect(top(page, 0).getByRole("listitem").filter({ hasText: "photo.png" })).toBeVisible();
  await expect(card(page, 1)).toHaveValue("Two of the second");
  let [first] = await server();
  expect(first!.data).toEqual({
    [fieldId(types.hero, "title")]: "Apple tart",
    [fieldId(types.hero, "picture")]: photo.id,
  });

  // A move against an edit of the moved block, and of a block inside a moved one.
  await button(page, "Move Hero 3 “Zebra” up").click();
  await button(page, "Move Hero 2 “Zebra” up").click();
  await button(cards(top(page, 2), "Cards").nth(1), "Move Card 2 “Two of the second” up").click();
  await expectSaved(page);
  await title(other, 2).fill("Zebra crossing");
  await card(other, 1).fill("Two, edited while it moved");
  await expectSaved(other);
  await expect(heads(other, "Content")).toHaveText([
    "Hero Zebra crossing",
    "Hero Apple tart",
    "Section Middle",
  ]);
  expect(outline(types, await server())).toEqual([
    "Zebra crossing",
    "Apple tart",
    ["Middle", ["Two, edited while it moved", "One of the first"]],
  ]);
  [first] = await server();
  expect(first!.data).toEqual({ [fieldId(types.hero, "title")]: "Zebra crossing" });

  // And the other way: the edit is saved first, then the move.
  await title(other, 1).fill("Apple cake");
  await expectSaved(other);
  await button(page, "Move Hero 2 “Apple tart” up").click();
  await expectSaved(page);
  await expect(heads(page, "Content")).toHaveText([
    "Hero Apple cake",
    "Hero Zebra crossing",
    "Section Middle",
  ]);
  for (const user of [page, other]) {
    await expect(conflict(user)).toHaveCount(0);
  }
  await other.context().close();
});

test("the same value and a removed block need a choice", async ({ page, browser, api, tenant }) => {
  const { types, other, server } = await open(page, browser, api, tenant);
  const value = async () => outline(types, await server());

  // The same field of the same block.
  await title(page, 0).fill("Mine first");
  await expectSaved(page);
  await title(other, 0).fill("Theirs second");
  const same = conflict(other);
  await expect(same).toBeVisible();
  await expect(same.getByRole("group", { name: "Content" })).toContainText("Mine first");
  await expect(same.getByRole("group", { name: "Content" })).toContainText("Theirs second");
  // Nothing is lost before the choice.
  expect((await value())[0]).toBe("Mine first");
  await same.getByRole("radio", { name: /Your version/ }).check();
  await button(same, "Save selection").click();
  await expectSaved(other);
  expect((await value())[0]).toBe("Theirs second");

  // A removal against an edit: the user who removes has the old form.
  await card(other, 0).fill("Edited, do not lose");
  await expectSaved(other);
  // The first form did not load since the choice.
  await button(top(page, 1), "More actions for Card 1 “One”").click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await button(page.getByRole("alertdialog"), "Remove block").click();
  const removal = conflict(page);
  await expect(removal).toBeVisible();
  await expect(removal).toContainText("Edited, do not lose");
  expect((await value())[1]).toEqual(["Middle", ["Edited, do not lose", "Two"]]);
  await button(removal, "Use all saved").click();
  await expectSaved(page);
  await expect(card(page, 0)).toHaveValue("Edited, do not lose");
  expect((await value())[1]).toEqual(["Middle", ["Edited, do not lose", "Two"]]);

  // An edit against a removal: the user who edits has the old form.
  await button(top(page, 2), "More actions for Hero 3 “Zebra”").click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await button(page.getByRole("alertdialog"), "Remove block").click();
  await expectSaved(page);
  await title(other, 2).fill("Zebra stays");
  const edit = conflict(other);
  await expect(edit).toBeVisible();
  await expect(edit).toContainText("Zebra stays");
  expect(await value()).toHaveLength(2);
  await edit.getByRole("radio", { name: /Your version/ }).check();
  await button(edit, "Save selection").click();
  await expectSaved(other);
  expect((await value())[2]).toBe("Zebra stays");
  await other.context().close();
});

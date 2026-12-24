// The checks of the pages, dialogs and open states of the page builder: axe in
// both themes, and no horizontal scroll at 320 px.
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import {
  accepts,
  block,
  blockType,
  button,
  cards,
  changeType,
  field,
  openAll,
  textbox,
  toggle,
} from "../blocks.ts";
import {
  createEntry,
  createType,
  createUser,
  expect,
  expectDialog,
  expectNoViolations,
  expectPage,
  heading,
  saveEntry,
  settle,
  signIn,
  type Tenant,
  test,
  visit,
} from "../fixtures.ts";
import { png, upload } from "../media.ts";

/** A long word, which must wrap on a narrow window. */
const long = "Extraordinarily".repeat(5);

/** A page with blocks of many states, and block types for each dialog. */
async function fill(page: Page, api: APIRequestContext, tenant: Tenant) {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_ADMIN"));
  const request = page.request;
  const picture = await upload(request, tenant, "picture.png", png(300, 200));
  const card = await blockType(
    request,
    tenant,
    "card",
    "Card",
    [
      { name: "title", label: "Title", required: true, text: {} },
      { name: "body", label: "Body", richText: {} },
      { name: "picture", label: "Picture", media: {} },
      { name: "more", label: "More files", media: { multiple: true } },
      {
        name: "colors",
        label: "Colors",
        select: { multiple: true, options: [{ value: "red", label: "Red" }] },
      },
      { name: "live", label: "Live", boolean: {} },
      { name: "when", label: "When", dateTime: {} },
    ],
    "title",
  );
  const section = await blockType(
    request,
    tenant,
    "section",
    "Section",
    [
      { name: "title", label: "Title", text: {} },
      { name: "cards", label: "Cards", required: true, ...accepts(card) },
    ],
    "title",
  );
  // From eight types on, the picker has a search.
  const others = [];
  for (let index = 1; index <= 7; index++) {
    others.push(
      await blockType(request, tenant, `other${index}`, `${long} ${index}`, [
        { name: "title", label: "Title", text: {} },
      ]),
    );
  }
  const unused = await blockType(request, tenant, "unused", "Unused", []);
  await changeType(request, tenant, unused.id, (type) => {
    type.hidden = true;
  });
  const type = await createType(request, tenant, {
    name: "page",
    label: "Page",
    fields: [
      { name: "title", label: "Title", text: {} },
      { name: "content", label: "Content", ...accepts(section, ...others) },
    ],
  });
  const body = {
    type: "doc",
    content: [
      { type: "paragraph", content: [{ type: "text", text: "Before" }] },
      { type: "image", attrs: { asset: picture.id } },
      { type: "paragraph", content: [{ type: "text", text: "After" }] },
    ],
  };
  const sectionId = crypto.randomUUID();
  const full = block(
    section,
    {
      title: long,
      cards: [
        block(card, {
          title: long,
          body,
          picture: picture.id,
          more: [picture.id],
          colors: ["red"],
          live: true,
          when: "2026-12-31T10:00:00Z",
        }),
        block(card),
      ],
    },
    sectionId,
  );
  const entry = await createEntry(request, tenant, type, {
    title: "States",
    content: [
      full,
      block(section, { title: "Empty" }),
      block(others[0]!, { title: "Hidden soon" }),
      block(others[1]!, { title: "Not accepted soon" }),
    ],
  });
  return {
    card,
    section,
    others,
    unused,
    type,
    entry,
    sectionId,
    address: `/t/${tenant.slug}/content/page/${entry.id}`,
    types: `/t/${tenant.slug}/types`,
  };
}

/** Checks a state of a page that needs actions of the user. */
async function expectState(page: Page, path: string, open: () => Promise<unknown>) {
  await page.setViewportSize({ width: 1280, height: 900 });
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
    await page.goto("about:blank");
    await visit(page, path);
    await open();
    await expectNoViolations(page);
  }
  await page.setViewportSize({ width: 320, height: 720 });
  await settle(page);
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow, "the page is wider than 320 px").toBeLessThanOrEqual(0);
}

const top = (page: Page) => cards(page, "Content");

test("the entry form with blocks is accessible", async ({ page, api, tenant }) => {
  test.slow();
  const data = await fill(page, api, tenant);
  const { address } = data;
  await expectPage(page, address, toggle(top(page).nth(0)));
  await expectState(page, address, async () => {
    await openAll(page);
    await expect(textbox(page, "Body").first().locator("img")).toBeVisible();
  });
  // A new entry without blocks.
  await expectPage(page, `/t/${tenant.slug}/content/page/new`, button(page, "Add block: Content"));
  // The menu of a card.
  await expectState(page, address, async () => {
    await button(page, `More actions for Section 1 “${long}”`).click();
    await expect(page.getByRole("menu")).toBeVisible();
  });
  // A selected picture in rich text, with the link to its details.
  await expectState(page, address, async () => {
    await openAll(page);
    await textbox(page, "Body").first().locator("img").click();
    await expect(
      page.getByRole("link", { name: "Details of the selected picture (new tab)" }),
    ).toBeVisible();
  });
});

test("the dialogs of blocks are accessible", async ({ page, api, tenant }) => {
  test.slow();
  const data = await fill(page, api, tenant);
  const { address } = data;
  const dialog = (name: string | RegExp): Locator => page.getByRole("dialog", { name });
  const picker = dialog("Add a block");
  await expectDialog(page, address, picker, () => button(page, "Add block: Content").click());
  await page.setViewportSize({ width: 1280, height: 900 });
  await expectDialog(page, address, picker, async () => {
    await button(page, "Add block: Content").click();
    await picker.getByRole("searchbox").fill("nothing like it");
    await expect(picker).toContainText("No block type has this name.");
  });

  await page.setViewportSize({ width: 1280, height: 900 });
  await expectDialog(page, address, page.getByRole("alertdialog"), async () => {
    await button(page, `More actions for Section 1 “${long}”`).click();
    await page.getByRole("menuitem", { name: "Remove" }).click();
  });

  await page.setViewportSize({ width: 1280, height: 900 });
  await expectDialog(page, address, dialog("Picture for Body"), async () => {
    await openAll(page);
    await button(page, "Picture").first().click();
  });

  await page.setViewportSize({ width: 1280, height: 900 });
  const publish = dialog("Publish");
  await expectDialog(page, address, publish, async () => {
    await button(page, "Publish").click();
    await expect(publish.getByRole("listitem").first()).toBeVisible();
  });
  // The form after a link of the problem list: the error at its control.
  await expectState(page, address, async () => {
    await button(page, "Publish").click();
    await publish.getByRole("listitem").first().getByRole("button").click();
    await expect(publish).toBeHidden();
    await expect(page.locator(":focus")).toHaveCount(1);
  });

  // Two users changed the same block.
  await page.setViewportSize({ width: 1280, height: 900 });
  const conflict = dialog("Somebody else saved this entry");
  let round = 0;
  await expectDialog(page, address, conflict, async () => {
    round += 1;
    const title = textbox(top(page).nth(0), "Title").first();
    await toggle(top(page).nth(0)).click();
    await expect(title).toBeVisible();
    // Another user changes the same value and removes the other blocks.
    // A removed value in a block is null. A missing key does not remove it.
    const theirs = { title: `Their ${long} ${round}`, cards: null };
    const content = [block(data.section, theirs, data.sectionId)];
    await saveEntry(page.request, tenant, data.type, data.entry.id, { content });
    await title.fill(`My title ${round}`);
  });
});

test("cards of hidden and removed types are accessible", async ({ page, api, tenant }) => {
  const data = await fill(page, api, tenant);
  await changeType(page.request, tenant, data.others[0]!.id, (type) => {
    type.hidden = true;
  });
  await changeType(page.request, tenant, data.type.id, (type) => {
    field(type, "content").blocks = {
      blockTypeIds: [data.section.id, data.others[0]!.id],
    };
  });
  await expectPage(
    page,
    data.address,
    page.getByText("This block type is hidden. The website does not show the block."),
  );
  await expectState(page, data.address, async () => {
    await openAll(page);
    await expect(
      page.getByText(/^This field does not accept this type of block now\./),
    ).toHaveCount(1);
  });
});

test("the pages of block types are accessible", async ({ page, api, tenant }) => {
  test.slow();
  const { types, unused, others } = await fill(page, api, tenant);
  await expectPage(page, types, page.getByRole("link", { name: "Unused" }));
  await expectPage(page, `${types}/new?kind=block`, heading(page, "New block type"));
  await expectPage(page, `${types}/section`, heading(page, "Section"));

  const add = () => button(page, "Add field").click();
  const dialog = page.getByRole("dialog", { name: "Add field" });
  // The chooser with a kind that is not possible.
  await page.setViewportSize({ width: 1280, height: 900 });
  await expectDialog(page, `${types}/card`, dialog, async () => {
    await add();
    await expect(button(dialog, "Blocks")).toHaveAttribute("aria-disabled", "true");
  });
  // The settings of a blocks field, with the search and the note.
  await page.setViewportSize({ width: 1280, height: 900 });
  await expectDialog(page, `${types}/other1`, dialog, async () => {
    await add();
    await button(dialog, "Blocks").click();
    await expect(dialog.getByRole("checkbox", { name: "Card" })).toBeVisible();
  });
  // Without a choice, the field has an error.
  await page.setViewportSize({ width: 1280, height: 900 });
  await expectDialog(page, `${types}/page`, dialog, async () => {
    await add();
    await button(dialog, "Blocks").click();
    await dialog.getByLabel("Label", { exact: true }).fill("More");
    await button(dialog, "Add field").click();
    await expect(dialog.getByText("Select one or more block types.")).toBeVisible();
  });

  await page.setViewportSize({ width: 1280, height: 900 });
  await expectDialog(
    page,
    `${types}/new?kind=block`,
    page.getByRole("dialog", { name: "Review changes" }),
    async () => {
      await textbox(page, "Label").fill(long);
      await textbox(page, "API name").fill("long");
      await button(page, "Review changes").click();
    },
  );
  await page.setViewportSize({ width: 1280, height: 900 });
  const gone = page.getByRole("dialog", { name: /^Delete/ });
  await expectDialog(page, `${types}/${unused.name}`, gone, async () => {
    await button(page, "Delete permanently").click();
    await expect(gone.getByRole("textbox")).toBeVisible();
  });
  // A type that a field accepts cannot be deleted. The dialog tells why.
  await changeType(page.request, tenant, others[2]!.id, (type) => {
    type.hidden = true;
  });
  await page.setViewportSize({ width: 1280, height: 900 });
  await expectDialog(page, `${types}/${others[2]!.name}`, gone, async () => {
    await button(page, "Delete permanently").click();
    await expect(gone.getByRole("listitem")).toContainText("Content");
  });
});

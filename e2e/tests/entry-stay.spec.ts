// An automatic save must not move the form or close what the user has open. A
// save can end at any time, also between the press and the release of a click.
import type { Locator, Page } from "@playwright/test";
import {
  addLanguage,
  createEntry,
  createType,
  createUser,
  entryId,
  expect,
  expectSaved,
  rpc,
  asTenant,
  signIn,
  type Tenant,
  test,
  visit,
} from "../fixtures.ts";
import { fileInput, png, tiles, upload, uploadRow } from "../media.ts";

const CREATE = "**/rpc/cmsy.v1.EntryService/CreateEntry";
const SAVE = "**/rpc/cmsy.v1.EntryService/SaveEntry";

// The title is long, so that it needs more than one line in the heading.
const longTitle = "A very long title of an entry that does not fit on one line of the page";

const input = (within: Page | Locator, label: string) => within.getByLabel(label, { exact: true });
const button = (within: Page | Locator, name: string) =>
  within.getByRole("button", { name, exact: true });
const title = (page: Page) => page.getByRole("textbox", { name: /^Title/ });

/** Holds the next request to this address until the test lets it go. */
async function hold(page: Page, address: string | RegExp) {
  let arrive!: () => void;
  let release!: () => void;
  const arrived = new Promise<void>((resolve) => (arrive = resolve));
  const released = new Promise<void>((resolve) => (release = resolve));
  await page.route(
    address,
    async (route) => {
      arrive();
      await released;
      await route.continue();
    },
    { times: 1 },
  );
  return { arrived, release };
}

/**
 * The place of each element, from the top of the page. It does not count the
 * movement of a pressed button, which is not a change of the layout.
 */
const places = (targets: Locator[]) =>
  Promise.all(
    targets.map((target) =>
      target.evaluate((element) => {
        let top = 0;
        for (let node: Element | null = element; node instanceof HTMLElement;) {
          top += node.offsetTop;
          node = node.offsetParent;
        }
        return top;
      }),
    ),
  );

/** Presses the button of the mouse on the element, and does not release it. */
async function press(page: Page, target: Locator) {
  await target.scrollIntoViewIfNeeded();
  await target.hover();
  await page.mouse.down();
}

async function setup(page: Page, api: Parameters<typeof createUser>[0], tenant: Tenant) {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  await addLanguage(page.request, tenant, "sr", "Serbian");
  const author = await createType(page.request, tenant, {
    name: "author",
    label: "Author",
    titleField: "name",
    fields: [{ name: "name", label: "Name", text: {} }],
  });
  await createEntry(page.request, tenant, author, { name: "Mika" });
  const type = await createType(page.request, tenant, {
    name: "story",
    label: "Story",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", text: {} },
      { name: "note", label: "Note", translated: true, text: {} },
      { name: "live", label: "Live", boolean: {} },
      { name: "author", label: "Author", relation: { targetTypeId: author.id } },
      { name: "photos", label: "Photos", media: { multiple: true } },
      { name: "body", label: "Body", richText: {} },
    ],
  });
  return { type, address: `/t/${tenant.slug}/content/story/new` };
}

const controls = (page: Page) => [
  title(page),
  page.getByRole("tab", { name: /Serbian/ }),
  page.getByRole("radio", { name: "Yes" }),
  button(page, "Choose entry: Author"),
  button(page, "Add files: Photos"),
  page.getByRole("button", { name: "Link", exact: true }),
];

test("the first save moves no control, and a click during it works", async ({
  page,
  api,
  tenant,
}) => {
  const { address } = await setup(page, api, tenant);
  // Without a scroll, no browser corrects the position when the page changes.
  await page.setViewportSize({ width: 1280, height: 1400 });
  const clicks: [target: Locator, check: () => Promise<void>][] = [
    [
      button(page, "Add files: Photos"),
      () => expect(page.getByRole("dialog", { name: "Add files: Photos" })).toBeVisible(),
    ],
    [
      button(page, "Choose entry: Author"),
      () => expect(page.getByRole("dialog", { name: "Choose entry: Author" })).toBeVisible(),
    ],
    [
      page.getByRole("tab", { name: /Serbian/ }),
      () =>
        expect(page.getByRole("tab", { name: /Serbian/ })).toHaveAttribute("aria-selected", "true"),
    ],
    [
      page.getByRole("radio", { name: "Yes" }),
      () => expect(page.getByRole("radio", { name: "Yes" })).toBeChecked(),
    ],
  ];

  for (const [target, check] of clicks) {
    await visit(page, address);
    await expect(button(page, "Add files: Photos")).toBeVisible();
    await expect(page.getByRole("textbox", { name: "Body" })).toBeVisible();
    await title(page).fill(longTitle);

    const create = await hold(page, CREATE);
    // The press takes the focus from the title, which saves.
    await press(page, target);
    await create.arrived;
    // Measure during the press: it can open a tab.
    const before = await places(controls(page));
    create.release();
    await entryId(page);
    await expectSaved(page);
    expect(await places(controls(page))).toEqual(before);
    await page.mouse.up();
    await check();
  }
});

test("a save that removes the ready mark moves no control", async ({ page, api, tenant }) => {
  const { type } = await setup(page, api, tenant);
  await signIn(page, tenant, await createUser(api, tenant));
  const entry = await createEntry(page.request, tenant, type, { title: "Ready" }, { en: {} });
  await rpc(
    page.request,
    "EntryService/SetReady",
    { id: entry.id, revision: entry.revision, ready: true },
    asTenant(tenant),
  );
  await page.setViewportSize({ width: 1280, height: 1400 });
  await visit(page, `/t/${tenant.slug}/content/story/${entry.id}`);
  const warning = page.getByText("This draft is ready for review");
  await expect(warning).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Body" })).toBeVisible();
  await title(page).fill("Not ready now");
  const targets = [...controls(page), button(page, "Delete")];
  const before = await places(targets);

  const save = await hold(page, SAVE);
  await press(page, button(page, "Add files: Photos"));
  await save.arrived;
  save.release();
  await expectSaved(page);
  await expect(warning).toBeHidden();
  await expect(page.getByText("This draft is no longer marked as ready")).toBeVisible();
  expect(await places(targets)).toEqual(before);
  await page.mouse.up();
  await expect(page.getByRole("dialog", { name: "Add files: Photos" })).toBeVisible();
});

test("open dialogs and their text stay when a new entry gets its address", async ({
  page,
  api,
  tenant,
}) => {
  const { address } = await setup(page, api, tenant);
  const dialogs: [open: string, name: string, field: string][] = [
    ["Add files: Photos", "Add files: Photos", "Search names and alternative texts"],
    ["Choose entry: Author", "Choose entry: Author", "Search titles"],
    ["Link", "Link", "Address"],
  ];

  for (const [open, name, field] of dialogs) {
    await visit(page, address);
    await expect(page.getByRole("textbox", { name: "Body" })).toBeVisible();
    const create = await hold(page, CREATE);
    await title(page).fill("Open");
    await button(page, open).click();
    const dialog = page.getByRole("dialog", { name });
    await input(dialog, field).fill("typed");
    await create.arrived;
    create.release();
    await entryId(page);
    await expect(page.getByTestId("save-state")).toHaveText(/^Saved /);
    await expect(dialog).toBeVisible();
    await expect(input(dialog, field)).toHaveValue("typed");
  }
});

test("the media picker keeps its search and a running upload when the entry is made", async ({
  page,
  api,
  tenant,
}) => {
  const { address } = await setup(page, api, tenant);
  await upload(page.request, tenant, "old.png", png(10, 10));
  await visit(page, address);

  // The dialog opens before the entry is made: nothing is changed yet.
  await button(page, "Add files: Photos").click();
  const picker = page.getByRole("dialog", { name: "Add files: Photos" });
  await input(picker, "Search names and alternative texts").fill("png");
  await expect(tiles(picker)).toHaveCount(1);

  // The first upload ends, so the field has a value and the entry is made. The
  // second one still runs.
  let release!: () => void;
  const released = new Promise<void>((resolve) => (release = resolve));
  await page.route("**/upload/**", async (route) => {
    if (route.request().headers()["cmsy-file-name"] === "slow.png") {
      await released;
    }
    await route.continue();
  });
  await fileInput(picker).setInputFiles([
    { name: "fast.png", mimeType: "image/png", buffer: png(20, 20) },
    { name: "slow.png", mimeType: "image/png", buffer: png(30, 30) },
  ]);
  await entryId(page);
  await expectSaved(page);
  await expect(picker).toBeVisible();
  await expect(input(picker, "Search names and alternative texts")).toHaveValue("png");
  await expect(uploadRow(picker, "slow.png")).toBeVisible();

  release();
  await expect(tiles(picker)).toHaveCount(3);
  await button(picker, "Done").click();
  await expect(page.getByRole("group", { name: /^Photos/ }).getByRole("listitem")).toHaveText([
    /fast\.png/,
    /slow\.png/,
  ]);
});

test("the form opens only when the code of its controls is there", async ({
  page,
  api,
  tenant,
}) => {
  const { address } = await setup(page, api, tenant);
  const editor = await hold(page, /\/assets\/rich-text-editor-[^/]+\.js$/);

  await visit(page, address);
  await editor.arrived;
  // All other requests of the page are done.
  await expect(page.getByRole("status").first()).toBeAttached();
  await expect(title(page)).toBeHidden();

  editor.release();
  await expect(title(page)).toBeVisible();
  const before = await places(controls(page));
  await expect(page.getByRole("textbox", { name: "Body" })).toBeVisible();
  expect(await places(controls(page))).toEqual(before);
});

// The automatic save of the entry form, when the network or the server is slow,
// gone or says no.
import type { Page, Route } from "@playwright/test";
import {
  type ContentType,
  createEntry,
  createType,
  createUser,
  entryId,
  expect,
  expectSaved,
  fillLogin,
  getDraft,
  rpc,
  saveState,
  signIn,
  asTenant,
  type Tenant,
  test,
  visit,
} from "../fixtures.ts";

const SAVE = "**/rpc/cmsy.v1.EntryService/SaveEntry";
const CREATE = "**/rpc/cmsy.v1.EntryService/CreateEntry";

const input = (page: Page, label: string) => page.getByLabel(label, { exact: true });
const leaveDialog = (page: Page) =>
  page.getByRole("alertdialog", { name: "Leave without saving?" });

/** Holds the next request to this address until the test lets it go. */
async function hold(page: Page, address: string) {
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

const refuse = (route: Route) =>
  route.fulfill({
    status: 403,
    contentType: "application/json",
    body: JSON.stringify({ code: "permission_denied", message: "not now" }),
  });

async function setup(
  page: Page,
  api: Parameters<typeof createUser>[0],
  tenant: Tenant,
): Promise<{ type: ContentType; writer: Awaited<ReturnType<typeof createUser>> }> {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const type = await createType(page.request, tenant, {
    name: "note",
    label: "Note",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", text: {} },
      { name: "body", label: "Body", longText: {} },
    ],
  });
  const writer = await createUser(api, tenant);
  await signIn(page, tenant, writer);
  return { type, writer };
}

const count = async (page: Page, tenant: Tenant, type: ContentType) =>
  (
    await rpc<{ entries?: object[] }>(
      page.request,
      "EntryService/ListEntries",
      { typeId: type.id },
      asTenant(tenant),
    )
  ).entries?.length ?? 0;

test("saves what the user types while a save runs", async ({ page, api, tenant }) => {
  const { type } = await setup(page, api, tenant);
  await visit(page, `/t/${tenant.slug}/content/note/new`);

  // First while the entry is made.
  const create = await hold(page, CREATE);
  await input(page, "Title").pressSequentially("One");
  await create.arrived;
  await expect(saveState(page)).toHaveText("Saving");
  await input(page, "Title").pressSequentially(" two");
  await input(page, "Body").pressSequentially("body");
  create.release();
  await expectSaved(page);
  const id = await entryId(page);
  await expect(input(page, "Title")).toHaveValue("One two");
  expect((await getDraft(page.request, tenant, type, id)).shared).toEqual({
    title: "One two",
    body: "body",
  });

  // Then while a change is saved.
  const save = await hold(page, SAVE);
  await input(page, "Body").pressSequentially(" three");
  await save.arrived;
  await input(page, "Body").pressSequentially(" four");
  await input(page, "Title").fill("Changed during the save");
  save.release();
  await expectSaved(page);
  await expect(input(page, "Body")).toHaveValue("body three four");
  expect((await getDraft(page.request, tenant, type, id)).shared).toEqual({
    title: "Changed during the save",
    body: "body three four",
  });
  expect(await count(page, tenant, type)).toBe(1);
});

test("keeps the edits while the network is off", async ({ page, context, api, tenant }) => {
  const { type } = await setup(page, api, tenant);
  const entry = await createEntry(page.request, tenant, type, { title: "Online" });
  await visit(page, `/t/${tenant.slug}/content/note/${entry.id}`);
  await expect(input(page, "Title")).toHaveValue("Online");

  await context.setOffline(true);
  await input(page, "Title").fill("Written offline");
  // The form tries some times before it says so.
  await expect(saveState(page)).toContainText("Not saved", { timeout: 20_000 });
  const again = page.getByRole("button", { name: "Try again" });
  await expect(again).toBeVisible();
  await input(page, "Body").fill("Also offline");
  await expect(input(page, "Title")).toHaveValue("Written offline");

  await context.setOffline(false);
  // It is saved without an action of the user.
  await expectSaved(page);
  await expect(again).toBeHidden();
  expect((await getDraft(page.request, tenant, type, entry.id)).shared).toEqual({
    title: "Written offline",
    body: "Also offline",
  });
});

test("saves before the user leaves, or asks", async ({ page, api, tenant }) => {
  const { type, writer } = await setup(page, api, tenant);
  const entry = await createEntry(page.request, tenant, type, { title: "First" });
  const address = `/t/${tenant.slug}/content/note/${entry.id}`;
  const stored = async () => (await getDraft(page.request, tenant, type, entry.id)).shared.title;
  const list = page.getByRole("link", { name: "All entries: Note" });
  await visit(page, address);

  // The link is used before the automatic save runs.
  await input(page, "Title").fill("Second");
  await list.click();
  await expect(page.getByRole("link", { name: "Second" })).toBeVisible();
  expect(await stored()).toBe("Second");

  // The server says no: the user decides.
  await page.getByRole("link", { name: "Second" }).click();
  await page.route(SAVE, refuse);
  await input(page, "Title").fill("Third");
  await list.click();
  await leaveDialog(page).getByRole("button", { name: "Stay on this page" }).click();
  await expect(page).toHaveURL(address);
  await expect(input(page, "Title")).toHaveValue("Third");

  // The browser asks before it closes the page.
  const asked = page.waitForEvent("dialog");
  const closing = page.close({ runBeforeUnload: true });
  const question = await asked;
  expect(question.type()).toBe("beforeunload");
  await question.dismiss();
  await closing;
  await expect(input(page, "Title")).toHaveValue("Third");

  // So does "Sign out".
  const signOut = page.getByRole("button", { name: "Sign out" });
  const signOutDialog = page.getByRole("alertdialog", { name: "Sign out without saving?" });
  await signOut.click();
  await signOutDialog.getByRole("button", { name: "Cancel" }).click();
  await expect(input(page, "Title")).toHaveValue("Third");

  await list.click();
  await leaveDialog(page).getByRole("button", { name: "Leave", exact: true }).click();
  await expect(page.getByRole("link", { name: "Second" })).toBeVisible();
  await page.getByRole("link", { name: "Second" }).click();
  await expect(input(page, "Title")).toHaveValue("Second");

  // Sign out removes the edits, also for the next session in this tab.
  await input(page, "Title").fill("Fourth");
  await signOut.click();
  await signOutDialog.getByRole("button", { name: "Sign out" }).click();
  await expect(page).toHaveURL(`/t/${tenant.slug}/login`);
  await page.unroute(SAVE);
  await fillLogin(page, writer.email);
  await expect(page.getByRole("link", { name: "Note" })).toBeVisible();
  await visit(page, address);
  await expect(input(page, "Title")).toHaveValue("Second");
  await expectSaved(page);
  expect(await stored()).toBe("Second");
});

test("a new entry keeps the focus and the cursor", async ({ page, api, tenant }) => {
  const { type } = await setup(page, api, tenant);
  await visit(page, `/t/${tenant.slug}/content/note/new`);
  const create = await hold(page, CREATE);
  const body = input(page, "Body");
  await body.pressSequentially("world");
  await body.press("Home");
  await create.arrived;
  create.release();
  const id = await entryId(page);
  await expect(body).toBeFocused();
  await page.keyboard.type("Hello ");
  await expect(body).toHaveValue("Hello world");
  await expectSaved(page);
  await expect
    .poll(async () => (await getDraft(page.request, tenant, type, id)).shared.body)
    .toBe("Hello world");
});

test("does not make a second entry when an answer is lost", async ({ page, api, tenant }) => {
  // The form tries each save some times, with longer waits.
  test.slow();
  const { type } = await setup(page, api, tenant);
  await visit(page, `/t/${tenant.slug}/content/note/new`);

  // The server makes the entry, but no answer arrives, also not after a new try.
  let lost = true;
  const ids: unknown[] = [];
  await page.route(CREATE, async (route) => {
    const body: { id?: unknown } = route.request().postDataJSON();
    ids.push(body.id);
    if (!lost) {
      await route.continue();
      return;
    }
    if (ids.length === 1) {
      await route.fetch();
    }
    await route.abort("connectionreset");
  });
  await input(page, "Title").fill("Only once");
  await expect.poll(() => ids.length).toBeGreaterThan(0);
  // What the user writes now is saved too.
  await input(page, "Body").fill("written later");
  await expect(saveState(page)).toContainText("Not saved", { timeout: 40_000 });
  expect(await count(page, tenant, type)).toBe(1);

  lost = false;
  await page.getByRole("button", { name: "Try again" }).click();
  await expectSaved(page);
  const id = await entryId(page);
  expect(new Set(ids).size).toBe(1);
  expect(ids[0]).toBe(id);
  await expect(input(page, "Body")).toHaveValue("written later");
  await expect
    .poll(async () => (await getDraft(page.request, tenant, type, id)).shared)
    .toEqual({ title: "Only once", body: "written later" });
  expect(await count(page, tenant, type)).toBe(1);
});

// What an admin does with a webhook, and what the receiver gets.
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import { createWebhook, publish, type WebhookSettings } from "../api.ts";
import {
  createEntry,
  createType,
  createUser,
  expect,
  signIn,
  type Tenant,
  test,
  visit,
} from "../fixtures.ts";
import { expectSigned, parse, receiver } from "../servers.ts";

const button = (within: Page | Locator, name: string | RegExp) =>
  within.getByRole("button", { name, exact: typeof name === "string" });
const textbox = (within: Page | Locator, name: string) =>
  within.getByRole("textbox", { name, exact: true });
const deliveries = (page: Page) =>
  page.getByRole("list", { name: "Deliveries" }).getByRole("listitem");

/**
 * Signs in an admin and makes a webhook for a new receiver. add publishes a new
 * entry, and returns its ID.
 */
async function setup(
  page: Page,
  api: APIRequestContext,
  tenant: Tenant,
  url: string,
  settings: Partial<WebhookSettings> = {},
) {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_ADMIN"));
  const request = page.request;
  const type = await createType(request, tenant, {
    name: "note",
    label: "Note",
    fields: [{ name: "title", label: "Title", text: {} }],
  });
  const webhook = await createWebhook(request, tenant, { url, ...settings });
  const home = `/t/${tenant.slug}/webhooks`;
  const add = async () => {
    const entry = await createEntry(request, tenant, type, { title: "News" });
    await publish(request, tenant, entry);
    return entry.id;
  };
  return { webhook, home, own: `${home}/${webhook.id}`, add };
}

/** Chooses an action in the menu of the webhook "Build". */
async function action(page: Page, name: string) {
  await button(page, "Actions for Build").click();
  await page.getByRole("menuitem", { name, exact: true }).click();
}

const events = (ids: string[]) => ids.map((id) => ({ type: "entry.published", entry: { id } }));

test("a failed delivery shows its problem, and the admin sends it again", async ({
  page,
  api,
  tenant,
}) => {
  await using hook = await receiver();
  const { webhook, own, home } = await setup(page, api, tenant, hook.url);
  hook.answer(500);
  await visit(page, own);
  // A test is not repeated, so it fails at once.
  await button(page, "Send test").click();
  const first = await hook.request(0);
  const item = deliveries(page);
  await expect(item).toContainText("Failed");
  await expect(item).toContainText("The receiver answered with status 500.");
  await expect(item).toContainText("The receiver has a problem. Look at its log.");

  hook.answer(204);
  await button(item, /^Send again: delivery of /).click();
  const second = await hook.request(1);
  expectSigned(second, webhook.secret);
  expect(second.headers["webhook-id"]).toBe(first.headers["webhook-id"]);
  expect(second.body).toBe(first.body);
  await expect(item).toContainText("Sent");
  await expect(item).not.toContainText("The receiver answered with status 500.");

  await visit(page, home);
  await expect(page.getByRole("row", { name: /Build/ })).toContainText("Sent");
});

test("cmsy repeats a request after a failure", async ({ page, api, tenant }) => {
  await using hook = await receiver();
  const { webhook, own, add } = await setup(page, api, tenant, hook.url);

  // The first repeat comes after 5 seconds.
  hook.answer(204, 500);
  await add();
  const first = await hook.request(0);
  const second = await hook.request(1);
  expectSigned(second, webhook.secret);
  expect(second.headers["webhook-id"]).toBe(first.headers["webhook-id"]);
  expect(second.body).toBe(first.body);
  expect(Number(second.headers["webhook-timestamp"])).toBeGreaterThan(
    Number(first.headers["webhook-timestamp"]),
  );
  await visit(page, own);
  await expect(deliveries(page)).toContainText("Sent");
  await expect(deliveries(page)).toContainText("Attempts:2");

  // The second repeat comes after 5 minutes, so the delivery waits.
  hook.answer(500);
  await add();
  await hook.request(3);
  await visit(page, own);
  const waiting = deliveries(page).first();
  await expect(waiting).toContainText("Waiting");
  await expect(waiting).toContainText("The receiver answered with status 500.");
  await expect(waiting).toContainText("Next attempt:");
  await expect(button(waiting, /^Send again/)).toHaveCount(0);
});

test("a webhook collects several changes in one request", async ({ page, api, tenant }) => {
  await using hook = await receiver();
  const { own, add } = await setup(page, api, tenant, hook.url, { collectSeconds: 10 });
  const ids = [await add(), await add(), await add()];
  await visit(page, own);
  await expect(deliveries(page)).toContainText("Collects events");

  const request = await hook.request(0);
  expect(parse(request).data.events).toMatchObject(events(ids));
  await expect(deliveries(page)).toContainText("Sent");
  await expect(deliveries(page)).toContainText("3 events: ");
  expect(hook.requests).toHaveLength(1);
});

test("a new secret signs with the old one, and a webhook that is off keeps nothing", async ({
  page,
  api,
  tenant,
}) => {
  await using hook = await receiver();
  const { webhook, home, add } = await setup(page, api, tenant, hook.url);
  await visit(page, home);

  await action(page, "New secret");
  const sure = page.getByRole("alertdialog", { name: "Make a new secret for Build?" });
  await button(sure, "Make new secret").click();
  const shown = page.getByRole("dialog", { name: "New secret for Build" });
  const secret = await textbox(shown, "Signing secret").inputValue();
  expect(secret).not.toBe(webhook.secret);
  await button(shown, "Done").click();
  await button(page.getByRole("alertdialog"), "Close without copying").click();
  await expect(shown).toBeHidden();
  await expect(button(page, "Actions for Build")).toBeFocused();

  await action(page, "Send test");
  const sample = await hook.request(0);
  expectSigned(sample, secret, webhook.secret);
  expect(parse(sample)).toMatchObject({ type: "webhook.test", data: { events: [] } });
  await expect(deliveries(page)).toContainText("Test");
  await expect(deliveries(page)).toContainText("Sent");

  const turn = async (state: "On" | "Off") => {
    await visit(page, home);
    await action(page, "Edit");
    const dialog = page.getByRole("dialog", { name: "Edit Build" });
    await dialog.getByRole("checkbox", { name: "On" }).setChecked(state === "On");
    await button(dialog, "Save").click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole("cell", { name: state, exact: true })).toBeVisible();
  };
  await turn("Off");
  await add();
  await turn("On");
  const after = await add();
  expect(parse(await hook.request(1)).data.events).toMatchObject(events([after]));
});

test("a receiver that is gone turns its webhook off", async ({ page, api, tenant }) => {
  await using hook = await receiver();
  const { home, own, add } = await setup(page, api, tenant, hook.url);
  hook.answer(410);
  await add();
  await hook.request(0);

  await visit(page, own);
  await expect(deliveries(page)).toContainText("Failed");
  await expect(page.getByRole("note")).toContainText("The receiver answered 410 Gone");
  await expect(button(deliveries(page), /^Send again/)).toBeDisabled();
  await visit(page, home);
  await expect(page.getByText("Turned off: the receiver answered 410 Gone.")).toBeVisible();

  hook.answer(204);
  await action(page, "Edit");
  const dialog = page.getByRole("dialog", { name: "Edit Build" });
  await expect(dialog.getByText("The receiver is gone")).toBeVisible();
  await dialog.getByRole("checkbox", { name: "On" }).check();
  await button(dialog, "Save").click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText("Turned off:")).toHaveCount(0);
  const next = await add();
  expect(parse(await hook.request(1)).data.events).toMatchObject(events([next]));
});

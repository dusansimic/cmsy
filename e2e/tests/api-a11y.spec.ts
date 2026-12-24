// Who sees the pages of tokens and webhooks, and their accessibility.
import type { Locator, Page } from "@playwright/test";
import { createToken, createWebhook, read } from "../api.ts";
import {
  asAdmin,
  createType,
  createUser,
  expect,
  expectDialog,
  expectPage,
  heading,
  refused,
  session,
  signIn,
  test,
  visit,
} from "../fixtures.ts";
import { receiver } from "../servers.ts";

const button = (within: Page | Locator, name: string | RegExp) =>
  within.getByRole("button", { name, exact: typeof name === "string" });
const methods = [
  "ApiTokenService/ListApiTokens",
  "WebhookService/ListWebhooks",
  "WebhookService/ListDeliveries",
];
const id = "00000000-0000-4000-8000-000000000000";

test("only admins of the tenant see the tokens and the webhooks", async ({
  api,
  tenant,
  browser,
}) => {
  for (const role of ["ROLE_EDITOR", "ROLE_WRITER"] as const) {
    const { page } = await session(browser, api, tenant, role);
    for (const path of ["api-tokens", "webhooks", `webhooks/${id}`]) {
      await visit(page, `/t/${tenant.slug}/${path}`);
      await expect(heading(page, "Administrators only")).toBeVisible();
    }
    const nav = page.getByRole("navigation", { name: "Main" });
    await expect(nav.getByRole("link", { name: "Media" })).toBeVisible();
    await expect(nav.getByRole("link", { name: /API tokens|Webhooks/ })).toHaveCount(0);
    for (const method of methods) {
      const data = method.endsWith("Deliveries") ? { webhookId: id } : {};
      expect(await refused(page.request, tenant, method, data), method).toMatchObject({
        code: "permission_denied",
      });
    }
    await page.context().close();
  }
  // The deployment admin reads no content of a tenant.
  for (const method of methods.slice(0, 2)) {
    const response = await api.post(`/rpc/cmsy.v1.${method}`, {
      data: {},
      headers: asAdmin(tenant),
    });
    expect(response.status(), method).toBe(403);
  }
});

test("the pages of tokens and webhooks have no accessibility violations", async ({
  page,
  api,
  tenant,
  baseURL,
}) => {
  // Many pages and dialogs, each in two themes.
  test.slow();
  await using hook = await receiver();
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_ADMIN"));
  const request = page.request;
  const home = `/t/${tenant.slug}`;
  await createType(request, tenant, {
    name: "product",
    label: "Product",
    previewUrl: "https://example.com/{locale}/products/{slug}",
    fields: [{ name: "name", label: "Name", text: {} }],
  });
  await createToken(request, tenant, "PUBLISHED", { name: "The website of the bakery" });
  await createToken(request, tenant, "PREVIEW", { name: "Editors".repeat(12) });
  const expiresAt = new Date(Date.now() + 2000);
  const old = await createToken(request, tenant, "PUBLISHED", {
    name: "Old",
    expiresAt: expiresAt.toISOString(),
  });
  await expect.poll(() => Date.now()).toBeGreaterThan(expiresAt.getTime());
  expect(await read(baseURL!, tenant, "schema", old)).toMatchObject({
    status: 401,
    code: "invalid_token",
  });

  // One webhook with a failed delivery, and one that is gone.
  hook.answer(410);
  const gone = await createWebhook(request, tenant, { url: hook.url, name: "Gone".repeat(20) });
  await createWebhook(request, tenant, { url: hook.url });
  await request.post("/rpc/cmsy.v1.WebhookService/SendTestWebhook", {
    data: { id: gone.id },
    headers: { "Cmsy-Tenant": tenant.slug },
  });
  await hook.request(0);

  const row = page.getByRole("row", { name: /Old/ });
  await expectPage(page, `${home}/api-tokens`, row.getByText("Expired"));
  await expectPage(page, `${home}/webhooks`, page.getByText("Turned off:"));
  const body = page.getByText("Request body", { exact: true });
  await page.setViewportSize({ width: 1280, height: 720 });
  await visit(page, `${home}/webhooks/${gone.id}`);
  await expect(body).toBeVisible();
  await expectPage(page, `${home}/webhooks/${gone.id}`, body);
  await body.click();
  await expectPage(page, `${home}/webhooks/${gone.id}`, body);
  await expectPage(page, `${home}/types/product`, page.getByText("Preview address").first());

  const open = (name: string) => () => button(page, name).first().click();
  const dialog = (name: string | RegExp) => page.getByRole("dialog", { name });
  await expectDialog(page, `${home}/api-tokens`, dialog("New API token"), open("New token"));
  await expectDialog(page, `${home}/api-tokens`, dialog(/ is created$/), async () => {
    await button(page, "New token").click();
    await dialog("New API token").getByRole("textbox", { name: "Name" }).fill("Shown");
    await button(dialog("New API token"), "Create token").click();
  });
  await expectDialog(
    page,
    `${home}/api-tokens`,
    page.getByRole("alertdialog", { name: "Delete the token Old?" }),
    open("Delete Old"),
  );
  await expectDialog(page, `${home}/webhooks`, dialog("New webhook"), open("New webhook"));
  await expectDialog(page, `${home}/webhooks`, dialog("Edit Build"), async () => {
    await button(page, "Actions for Build").click();
    await page.getByRole("menuitem", { name: "Edit" }).click();
  });
});

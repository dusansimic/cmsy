// What the tests of all real providers do.
import type { Browser, Locator, Page } from "@playwright/test";
import { expect, heading, type Tenant } from "../fixtures.ts";

export interface Account {
  name: string;
  /** The first field of the login page of the provider. */
  field: (page: Page) => Locator;
  logIn: (page: Page) => Promise<void>;
}

/** Fills the form of a preset and saves it. */
export async function savePreset(
  page: Page,
  tenant: Tenant,
  settings: { preset: string; address: string; application: [label: string, value: string] },
  client = "cmsy",
) {
  await page.goto(`/admin/tenants/${tenant.slug}/provider`);
  await page.getByLabel("Preset").selectOption({ label: settings.preset });
  await page.getByLabel("Address of the provider").fill(settings.address);
  await page.getByLabel(settings.application[0]).fill(settings.application[1]);
  await page.getByLabel("Client ID").fill(client);
  await page.getByLabel("Client secret", { exact: true }).fill("cmsy-idp-client-secret");
  await save(page);
}

export async function save(page: Page) {
  await page.getByRole("button", { name: "Save provider" }).click();
  await expect(page.getByText("The provider is saved.")).toBeVisible();
  await page.getByRole("button", { name: "Dismiss message" }).click();
}

/** Logs in on the provider, or passes if the provider knows the browser. */
async function passProvider(page: Page, account: Account, after: Locator) {
  await expect(account.field(page).or(after)).toBeVisible({ timeout: 30_000 });
  if (await account.field(page).isVisible()) {
    await account.logIn(page);
  }
  await expect(after).toBeVisible({ timeout: 30_000 });
}

/** Presses the test button of the provider page and passes the new window. */
export async function testSignIn(page: Page, account: Account) {
  const opened = page.waitForEvent("popup");
  await page.getByRole("button", { name: "Test sign-in" }).click();
  const popup = await opened;
  await passProvider(popup, account, heading(popup, "Test sign-in complete"));
  await popup.close();
}

/** A new person asks for access, gets the approval and signs in. */
export async function approveAndSignIn(
  browser: Browser,
  admin: Page,
  tenant: Tenant,
  button: string,
  account: Account,
) {
  const context = await browser.newContext();
  const page = await context.newPage();
  const start = () => page.getByRole("button", { name: `Continue with ${button}` }).click();
  await page.goto(`/t/${tenant.slug}/login`);
  await start();
  await passProvider(page, account, heading(page, "Waiting for approval"));

  await admin.goto(`/admin/tenants/${tenant.slug}/users`);
  await admin.getByRole("button", { name: `Approve ${account.name}` }).click();
  const dialog = admin.getByRole("dialog", { name: `Approve ${account.name}?` });
  await dialog.getByRole("button", { name: "Approve" }).click();
  await expect(admin.getByText(`${account.name} is approved.`)).toBeVisible();

  await page.getByRole("link", { name: "Back to sign-in" }).click();
  await start();
  await passProvider(page, account, heading(page, `Welcome, ${account.name}`));
  await context.close();
}

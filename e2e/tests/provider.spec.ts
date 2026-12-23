import type { Page } from "@playwright/test";
import {
  answerProvider,
  asAdmin,
  expect,
  heading,
  issuer,
  oidcClient,
  person,
  type Person,
  rpc,
  test,
  visit,
} from "../fixtures.ts";

/** Runs the test of the provider in its new window. */
async function testSignIn(page: Page, who: Person) {
  const opened = page.waitForEvent("popup");
  await page.getByRole("button", { name: "Test sign-in" }).click();
  const popup = await opened;
  await answerProvider(popup, who);
  await expect(heading(popup, "Test sign-in complete")).toBeVisible();
  await popup.close();
}

test("saves a provider and tests it with a good and a bad result", async ({
  adminPage: page,
  api,
  tenant,
}) => {
  await visit(page, `/admin/tenants/${tenant.slug}/provider`);
  await page.getByLabel("Preset").selectOption({ label: "Other OpenID Connect" });
  await page.getByLabel("Issuer address").fill(issuer(tenant));
  await page.getByLabel("Client ID").fill(oidcClient.id);
  await page.getByLabel("Client secret", { exact: true }).fill(oidcClient.secret);
  await page.getByLabel("Button label").fill("Test provider");
  await page.getByRole("button", { name: "Save provider" }).click();
  await expect(page.getByText("The provider is saved.")).toBeVisible();
  // The secret does not come back.
  await expect(page.getByLabel("Client secret", { exact: true })).toHaveValue("");

  const who = person();
  await testSignIn(page, who);
  await expect(page.getByText("The test passed.")).toBeVisible();
  await expect(page.getByRole("definition").filter({ hasText: who.email })).toBeVisible();

  await page.getByLabel("Allowed email domains").fill("other.test");
  // The test uses the saved settings.
  await expect(page.getByRole("button", { name: "Test sign-in" })).toBeDisabled();
  await page.getByRole("button", { name: "Save provider" }).click();
  await expect(page.getByRole("button", { name: "Test sign-in" })).toBeEnabled();
  await testSignIn(page, person());
  await expect(page.getByText("The test failed.")).toBeVisible();
  await expect(page.getByText("The email domain is not allowed")).toBeVisible();

  // A test makes no user.
  const list = await rpc<{ users?: object[] }>(api, "UserService/ListUsers", {}, asAdmin(tenant));
  expect(list.users ?? []).toEqual([]);
});

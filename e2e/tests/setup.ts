import { admin, adminState, expect, expectPage, heading, test, visit } from "../fixtures.ts";

test("the deployment admin completes the setup with the link of the log", async ({ page }) => {
  const link = process.env.E2E_SETUP_LINK ?? "";

  // These pages are gone after the setup, so they are checked here.
  await expectPage(page, "/", page.getByRole("link", { name: "Set up cmsy" }));
  await expectPage(page, link, page.getByRole("button", { name: "Create account" }));

  // Each check leaves the page narrow.
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.goto("about:blank");
  await visit(page, link);
  await expect(heading(page, "Set up cmsy")).toBeVisible();
  // The secret does not stay in the address.
  await expect(page).toHaveURL("/setup");

  await page.getByLabel("Name").fill(admin.name);
  await page.getByLabel("Email").fill(admin.email);
  await page.getByLabel("Password", { exact: true }).fill(admin.password);
  await page.getByRole("button", { name: "Create account" }).click();

  await expect(heading(page, "Tenants")).toBeVisible();
  await page.context().storageState({ path: adminState });
});

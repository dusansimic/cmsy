import { cmsyCommand } from "../stack.ts";
import { admin, expect, fillLogin, heading, test, visit } from "../fixtures.ts";

test("the reset command gives a link that sets a new password", async ({ adminPage, page }) => {
  const link = cmsyCommand("admin", "reset-password").match(/http:\S+\/admin\/reset#\S+/)?.[0];
  expect(link).toBeDefined();

  await visit(page, link!);
  await page.getByLabel("New password").fill("the new password of the root admin");
  await page.getByRole("button", { name: "Set password" }).click();
  await expect(heading(page, "Tenants")).toBeVisible();

  // The reset ends the older sessions.
  await visit(adminPage, "/admin");
  await expect(heading(adminPage, "Sign in")).toBeVisible();

  await fillLogin(adminPage, admin.email, "the new password of the root admin");
  await expect(heading(adminPage, "Tenants")).toBeVisible();
});

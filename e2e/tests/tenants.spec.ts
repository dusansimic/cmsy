import { createUser, expect, fillLogin, heading, tabTo, test, unique, visit } from "../fixtures.ts";

test("creates a tenant with the keyboard only", async ({ adminPage: page }) => {
  const id = unique();
  await visit(page, "/admin");
  const add = page.getByRole("button", { name: "New tenant" });
  await tabTo(page, add);
  await page.keyboard.press("Enter");

  const dialog = page.getByRole("dialog", { name: "Create a tenant" });
  await expect(dialog.getByLabel("Name")).toBeFocused();
  await page.keyboard.type(`Bakery ${id}`);
  // The slug follows the name.
  await expect(dialog.getByLabel("Slug")).toHaveValue(`bakery-${id}`);
  await tabTo(page, dialog.getByRole("button", { name: "Create tenant" }));
  await page.keyboard.press("Enter");

  await expect(page.getByRole("link", { name: `Bakery ${id}` })).toBeVisible();
  await expect(dialog).toBeHidden();
  await expect(add).toBeFocused();
});

test("changes the slug of a tenant", async ({ adminPage, page, api, tenant }) => {
  const user = await createUser(api, tenant);
  const slug = `renamed-${unique()}`;
  await visit(adminPage, `/admin/tenants/${tenant.slug}`);
  await adminPage.getByLabel("Slug").fill(slug);
  await expect(adminPage.getByRole("alert").getByText("The addresses change")).toBeVisible();

  await adminPage.getByRole("button", { name: "Save", exact: true }).click();

  await expect(adminPage.getByText("The tenant is saved.")).toBeVisible();
  await expect(adminPage).toHaveURL(`/admin/tenants/${slug}`);
  await visit(page, `/t/${tenant.slug}/login`);
  await expect(heading(page, "Unknown site")).toBeVisible();
  await visit(page, `/t/${slug}/login`);
  await fillLogin(page, user.email);
  await expect(heading(page, `Welcome, ${user.name}`)).toBeVisible();
});

test("deletes a tenant", async ({ adminPage: page, tenant }) => {
  await visit(page, `/admin/tenants/${tenant.slug}`);
  await page.getByRole("button", { name: "Delete tenant" }).click();
  const dialog = page.getByRole("dialog", { name: `Delete ${tenant.name}?` });
  await dialog.getByLabel(/Type the slug/).fill("another-slug");
  await dialog.getByRole("button", { name: "Delete tenant" }).click();
  await expect(dialog.getByText("This is not the slug of the tenant.")).toBeVisible();

  await dialog.getByLabel(/Type the slug/).fill(tenant.slug);
  await dialog.getByRole("button", { name: "Delete tenant" }).click();

  await expect(page.getByText(`The tenant ${tenant.name} is deleted.`)).toBeVisible();
  await expect(page).toHaveURL("/admin");
  await expect(page.getByRole("link", { name: tenant.name })).toBeHidden();
  await visit(page, `/t/${tenant.slug}/login`);
  await expect(heading(page, "Unknown site")).toBeVisible();
});

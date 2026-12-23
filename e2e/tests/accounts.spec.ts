import type { Page } from "@playwright/test";
import {
  asTenant,
  createUser,
  expect,
  fillLogin,
  heading,
  password,
  signIn,
  test,
  unique,
  visit,
} from "../fixtures.ts";

/** Invites on the users page and returns the link. */
async function invite(page: Page, email: string, role: string) {
  await page.getByRole("button", { name: "Invite user" }).click();
  const dialog = page.getByRole("dialog", { name: "Invite a user" });
  await dialog.getByLabel("Email").fill(email);
  await dialog.getByLabel("Role").selectOption({ label: role });
  await dialog.getByRole("button", { name: "Create invite" }).click();
  const ready = page.getByRole("dialog", { name: `Invite for ${email}` });
  const link = await ready.getByLabel("Invite link").inputValue();
  await ready.getByRole("button", { name: "Done" }).click();
  await expect(ready).toBeHidden();
  return link;
}

async function userAction(page: Page, name: string, action: string) {
  await page.getByRole("button", { name: `Actions for ${name}` }).click();
  await page.getByRole("menuitem", { name: action }).click();
}

test("invites a user who accepts, logs out and logs in", async ({ page, api, tenant, browser }) => {
  const boss = await createUser(api, tenant, "ROLE_ADMIN");
  await signIn(page, tenant, boss);
  await visit(page, `/t/${tenant.slug}/users`);
  const id = unique();
  const email = `new-${id}@example.com`;
  const link = await invite(page, email, "Editor");

  const guest = await (await browser.newContext()).newPage();
  await visit(guest, link);
  await expect(heading(guest, `Join ${tenant.name}`)).toBeVisible();
  await guest.getByLabel("Name").fill(`New ${id}`);
  await guest.getByLabel("Password", { exact: true }).fill(password);
  await guest.getByRole("button", { name: "Create account" }).click();
  await expect(heading(guest, `Welcome, New ${id}`)).toBeVisible();
  await expect(guest.getByText(`Your role in ${tenant.name} is Editor.`)).toBeVisible();

  await guest.getByRole("button", { name: "Sign out" }).click();
  await expect(heading(guest, `Sign in to ${tenant.name}`)).toBeVisible();
  await fillLogin(guest, email);
  await expect(heading(guest, `Welcome, New ${id}`)).toBeVisible();

  // The link works one time.
  await visit(guest, link);
  await expect(heading(guest, "This invite does not work")).toBeVisible();
  await guest.context().close();
});

test("sets a new password with a reset link", async ({ page, api, tenant, browser }) => {
  const boss = await createUser(api, tenant, "ROLE_ADMIN");
  const user = await createUser(api, tenant);
  await signIn(page, tenant, boss);
  await visit(page, `/t/${tenant.slug}/users`);
  await userAction(page, user.name, "Password reset link");
  await page.getByRole("button", { name: "Create link" }).click();
  const link = await page.getByLabel("Reset link", { exact: true }).inputValue();

  const guest = await (await browser.newContext()).newPage();
  await visit(guest, link);
  await guest.getByLabel("New password").fill("another very long password");
  await guest.getByRole("button", { name: "Set password" }).click();
  await expect(heading(guest, `Welcome, ${user.name}`)).toBeVisible();

  await guest.getByRole("button", { name: "Sign out" }).click();
  await fillLogin(guest, user.email, password);
  await expect(guest.getByRole("alert")).toContainText("The email or the password is wrong.");
  await fillLogin(guest, user.email, "another very long password");
  await expect(heading(guest, `Welcome, ${user.name}`)).toBeVisible();
  await guest.context().close();
});

test("does not let the last administrator disable or demote themselves", async ({
  page,
  api,
  tenant,
}) => {
  const boss = await createUser(api, tenant, "ROLE_ADMIN");
  await signIn(page, tenant, boss);
  await visit(page, `/t/${tenant.slug}/users`);
  const refusal = "This is the last active administrator.";

  await userAction(page, boss.name, "Disable");
  const disable = page.getByRole("alertdialog", { name: `Disable ${boss.name}?` });
  await disable.getByRole("button", { name: "Disable" }).click();
  await expect(disable.getByRole("alert")).toContainText(refusal);
  await disable.getByRole("button", { name: "Cancel" }).click();

  await userAction(page, boss.name, "Change role");
  const role = page.getByRole("dialog", { name: `Change the role of ${boss.name}` });
  await role.getByLabel("Role").selectOption({ label: "Writer" });
  await role.getByRole("button", { name: "Change role" }).click();
  await expect(role.getByRole("alert")).toContainText(refusal);
});

test("stops a client after five wrong passwords", async ({ page, request, api, tenant }) => {
  const user = await createUser(api, tenant);
  for (let attempt = 0; attempt < 5; attempt++) {
    const response = await request.post("/rpc/cmsy.v1.AuthService/Login", {
      data: { email: user.email, password: "a wrong password" },
      headers: asTenant(tenant),
    });
    expect(response.status()).toBe(401);
  }

  await visit(page, `/t/${tenant.slug}/login`);
  await fillLogin(page, user.email);

  await expect(page.getByRole("alert")).toContainText("Too many attempts.");

  // The limit counts by address. This also shows that each test has its own.
  const other = await request.post("/rpc/cmsy.v1.AuthService/Login", {
    data: { email: user.email, password },
    headers: { ...asTenant(tenant), "X-Forwarded-For": "198.19.0.1" },
  });
  expect(other.ok()).toBe(true);
});

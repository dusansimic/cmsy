import type { Page } from "@playwright/test";
import {
  answerProvider,
  createUser,
  expect,
  fillLogin,
  heading,
  password,
  type Person,
  person,
  providerSignIn,
  saveProvider,
  signIn,
  type Tenant,
  test,
  visit,
} from "../fixtures.ts";

async function signInWithProvider(page: Page, tenant: Tenant, who: Person) {
  await visit(page, `/t/${tenant.slug}/login`);
  await page.getByRole("button", { name: "Continue with Test provider" }).click();
  await answerProvider(page, who);
}

test("a new person waits, gets the approval and signs in", async ({
  page,
  api,
  tenant,
  browser,
}) => {
  await saveProvider(api, tenant);
  const boss = await createUser(api, tenant, "ROLE_ADMIN");
  const who = person();

  await signInWithProvider(page, tenant, who);
  await expect(heading(page, "Waiting for approval")).toBeVisible();

  const admin = await (await browser.newContext()).newPage();
  await signIn(admin, tenant, boss);
  await visit(admin, `/t/${tenant.slug}/users`);
  await admin.getByRole("button", { name: `Approve ${who.name}` }).click();
  const dialog = admin.getByRole("dialog", { name: `Approve ${who.name}?` });
  await dialog.getByRole("button", { name: "Approve" }).click();
  await expect(admin.getByText(`${who.name} is approved.`)).toBeVisible();
  await admin.context().close();

  await page.getByRole("link", { name: "Back to sign-in" }).click();
  await page.getByRole("button", { name: "Continue with Test provider" }).click();
  await answerProvider(page, who);
  await expect(heading(page, `Welcome, ${who.name}`)).toBeVisible();
  await expect(page.getByText(`Your role in ${tenant.name} is Writer.`)).toBeVisible();
});

test("a rejected person cannot sign in", async ({ page, request, adminPage, api, tenant }) => {
  await saveProvider(api, tenant);
  const who = person();
  expect((await providerSignIn(request, tenant, who)).pathname).toBe(`/t/${tenant.slug}/waiting`);

  await visit(adminPage, "/admin/waiting");
  await adminPage.getByRole("button", { name: `Reject ${who.name}` }).click();
  await adminPage
    .getByRole("alertdialog", { name: `Reject ${who.name}?` })
    .getByRole("button", { name: "Reject" })
    .click();
  await expect(adminPage.getByText(`${who.name} is rejected.`)).toBeVisible();
  // The row is gone, and the focus does not go to the page body.
  await expect(adminPage.getByRole("button", { name: `Reject ${who.name}` })).toBeHidden();
  expect(await adminPage.evaluate(() => document.activeElement?.tagName)).not.toBe("BODY");

  await signInWithProvider(page, tenant, who);
  await expect(page.getByRole("alert")).toContainText("Your account was rejected.");
});

test("disabling a signed-in user sends them to the login page", async ({
  page,
  request,
  api,
  tenant,
  browser,
}) => {
  await saveProvider(api, tenant);
  const boss = await createUser(api, tenant, "ROLE_ADMIN");
  const who = person();
  await providerSignIn(request, tenant, who);
  const admin = await (await browser.newContext()).newPage();
  await signIn(admin, tenant, boss);
  await visit(admin, `/t/${tenant.slug}/users`);
  await admin.getByRole("button", { name: `Approve ${who.name}` }).click();
  await admin.getByRole("dialog").getByRole("button", { name: "Approve" }).click();
  await expect(admin.getByText(`${who.name} is approved.`)).toBeVisible();

  await signInWithProvider(page, tenant, who);
  await expect(heading(page, `Welcome, ${who.name}`)).toBeVisible();

  await admin.getByRole("button", { name: `Actions for ${who.name}` }).click();
  await admin.getByRole("menuitem", { name: "Disable" }).click();
  await admin
    .getByRole("alertdialog", { name: `Disable ${who.name}?` })
    .getByRole("button", { name: "Disable" })
    .click();
  await expect(admin.getByText(`${who.name} is disabled.`)).toBeVisible();
  await admin.context().close();

  // The next action of the user goes to the login page.
  await page.getByRole("link", { name: "My profile" }).click();
  await expect(heading(page, `Sign in to ${tenant.name}`)).toBeVisible();
  await expect(page).toHaveURL(/[?&]next=/);
  await page.getByRole("button", { name: "Continue with Test provider" }).click();
  await answerProvider(page, who);
  await expect(page.getByRole("alert")).toContainText("Your account is disabled.");
});

test("only the domains of the list can ask for access", async ({ page, api, tenant }) => {
  await saveProvider(api, tenant, { allowedDomains: ["allowed.test"] });

  await signInWithProvider(page, tenant, person("other.test"));
  await expect(page.getByRole("alert")).toContainText("The domain of your email is not allowed");

  await signInWithProvider(page, tenant, person("allowed.test"));
  await expect(heading(page, "Waiting for approval")).toBeVisible();
});

test("an email of a local account asks for the password", async ({ page, api, tenant }) => {
  await saveProvider(api, tenant);
  const user = await createUser(api, tenant);

  await signInWithProvider(page, tenant, { ...person(), email: user.email });
  await expect(page.getByRole("alert")).toContainText("An account with this email exists already.");

  await fillLogin(page, user.email);
  await expect(heading(page, `Welcome, ${user.name}`)).toBeVisible();

  // Now the user connects the account. A wrong password does not open the provider.
  const who = { ...person(), email: user.email };
  await page.getByRole("link", { name: "My profile" }).click();
  await page.getByRole("button", { name: "Connect Test provider" }).click();
  const dialog = page.getByRole("dialog", { name: "Connect Test provider" });
  const current = dialog.getByLabel("Current password", { exact: true });
  await current.fill("not the right password");
  await dialog.getByRole("button", { name: "Continue" }).click();
  await expect(current).toHaveAccessibleDescription(/password is wrong/);
  await current.fill(password);
  await dialog.getByRole("button", { name: "Continue" }).click();
  await answerProvider(page, who);
  await expect(page.getByText("The provider is connected.")).toBeVisible();

  await page.getByRole("button", { name: "Sign out" }).click();
  await signInWithProvider(page, tenant, who);
  await expect(heading(page, `Welcome, ${user.name}`)).toBeVisible();
});

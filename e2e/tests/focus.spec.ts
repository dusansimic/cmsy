// After a removal the button that opened the dialog is gone. The focus must not
// go to the page body then, or a keyboard and a screen reader lose their place.
import type { Locator, Page } from "@playwright/test";
import { createToken, createWebhook } from "../api.ts";
import {
  asTenant,
  createEntry,
  createType,
  createUser,
  expect,
  rpc,
  saveProvider,
  signIn,
  test,
  visit,
} from "../fixtures.ts";
import { png, upload } from "../media.ts";

const button = (within: Page | Locator, name: string) =>
  within.getByRole("button", { name, exact: true });

/** Waits for the notice of the removal, then looks where the focus is. */
async function expectFocusKept(page: Page, notice: string) {
  await expect(page.getByText(notice)).toBeVisible();
  await expect(page.locator("[role='dialog'], [role='alertdialog']")).toHaveCount(0);
  // The focus can move a short time after the dialog is gone.
  await page.evaluate(() => new Promise((resolve) => setTimeout(resolve, 300)));
  const focus = await page.evaluate(() => document.activeElement?.tagName);
  expect(focus, `the focus after "${notice}"`).not.toBe("BODY");
}

/** Clicks the button and then the button of the dialog that it opens. */
async function remove(page: Page, open: string, confirm: string) {
  await button(page, open).click();
  await button(page.locator("[role='dialog'], [role='alertdialog']"), confirm).click();
}

test("the focus stays in the page after a removal of content", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_ADMIN"));
  const request = page.request;
  const home = `/t/${tenant.slug}`;
  const type = await createType(request, tenant, {
    name: "note",
    label: "Note",
    fields: [{ name: "title", label: "Title", text: {} }],
  });
  const entry = await createEntry(request, tenant, type, { title: "Old news" });
  await createType(request, tenant, { name: "archive", label: "Archive", hidden: true });
  const picture = await upload(request, tenant, "cake.png", png(40, 30));
  const locale = { code: "sr", name: "Serbian" };
  await rpc(request, "LocaleService/AddLocale", locale, asTenant(tenant));
  // Only a hidden language can be deleted.
  const hidden = { ...locale, hidden: true };
  await rpc(request, "LocaleService/UpdateLocale", hidden, asTenant(tenant));
  await createToken(request, tenant);
  await createWebhook(request, tenant, { url: "http://host.docker.internal:9/none" });
  const invite = "new@example.com";
  await rpc(
    request,
    "UserService/InviteUser",
    { email: invite, role: "ROLE_WRITER" },
    asTenant(tenant),
  );

  await visit(page, `${home}/content/note/${entry.id}`);
  await remove(page, "Delete", "Delete entry");
  await expectFocusKept(page, "The entry is deleted.");

  await visit(page, `${home}/media/${picture.id}`);
  await remove(page, "Delete", "Delete");
  await expectFocusKept(page, "The file is deleted.");

  await visit(page, `${home}/types/archive`);
  await button(page, "Delete permanently").click();
  const gone = page.getByRole("dialog", { name: "Delete Archive permanently?" });
  await gone.getByLabel("Type the API name “archive” to confirm").fill("archive");
  await button(gone, "Delete permanently").click();
  await expectFocusKept(page, "The content type Archive is deleted.");

  await visit(page, `${home}/languages`);
  await button(page, "Actions for Serbian").click();
  await page.getByRole("menuitem", { name: "Delete permanently" }).click();
  const language = page.getByRole("dialog", { name: "Delete Serbian permanently?" });
  await language.getByLabel("Type the code “sr” to confirm").fill("sr");
  await button(language, "Delete permanently").click();
  await expectFocusKept(page, "The language Serbian is deleted.");

  await visit(page, `${home}/users`);
  await remove(page, `Revoke the invite for ${invite}`, "Revoke");
  await expectFocusKept(page, `The invite for ${invite} is revoked.`);

  await visit(page, `${home}/api-tokens`);
  await remove(page, "Delete Website", "Delete");
  await expectFocusKept(page, "The token Website is deleted.");

  await visit(page, `${home}/webhooks`);
  await button(page, "Actions for Build").click();
  await page.getByRole("menuitem", { name: "Delete" }).click();
  await button(page.getByRole("alertdialog"), "Delete").click();
  await expectFocusKept(page, "The webhook Build is deleted.");
});

test("the focus stays in the page after a removal by a user or the deployment admin", async ({
  page,
  browser,
  adminPage,
  api,
  tenant,
}) => {
  const user = await createUser(api, tenant);
  await signIn(page, tenant, user);
  const other = await browser.newContext();
  await signIn(await other.newPage(), tenant, user);
  await visit(page, `/t/${tenant.slug}/profile`);
  await remove(page, "End all other sessions", "End all other sessions");
  await expectFocusKept(page, "The sessions are ended.");
  await other.close();

  await saveProvider(api, tenant);
  await visit(adminPage, `/admin/tenants/${tenant.slug}/provider`);
  await remove(adminPage, "Delete provider", "Delete provider");
  await expectFocusKept(adminPage, "The provider is deleted.");

  await visit(adminPage, `/admin/tenants/${tenant.slug}`);
  await button(adminPage, "Delete tenant").click();
  const gone = adminPage.getByRole("dialog", { name: `Delete ${tenant.name}?` });
  await gone.getByLabel(/Type the slug/).fill(tenant.slug);
  await button(gone, "Delete tenant").click();
  await expectFocusKept(adminPage, `The tenant ${tenant.name} is deleted.`);
});

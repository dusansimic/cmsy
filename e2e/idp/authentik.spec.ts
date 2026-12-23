// These tests also prove what the plan says about authentik: without a signing
// key it signs with HS256, and it sends email_verified: false.
import type { Page } from "@playwright/test";
import { expect, type Tenant, test } from "../fixtures.ts";
import { type Account, approveAndSignIn, save, savePreset, testSignIn } from "./provider.ts";

const identifier = (page: Page) => page.getByRole("textbox", { name: "Email or Username" });
const ada: Account = {
  name: "Ada Authentik",
  field: identifier,
  logIn: async (page) => {
    await identifier(page).fill("ada");
    await page.getByRole("button", { name: "Log in" }).click();
    await page.getByRole("textbox", { name: "Password" }).fill("the password of ada");
    await page.getByRole("button", { name: "Continue" }).click();
  },
};

const saveAuthentik = (page: Page, tenant: Tenant, application = "cmsy") =>
  savePreset(
    page,
    tenant,
    {
      preset: "authentik",
      address: process.env.E2E_AUTHENTIK_URL ?? "",
      application: ["Application slug", application],
    },
    application,
  );

test("authentik: the preset passes the test and signs a person in", async ({
  adminPage: page,
  tenant,
  browser,
}) => {
  await saveAuthentik(page, tenant);

  await testSignIn(page, ada);
  await expect(page.getByText("The test passed.")).toBeVisible();

  await approveAndSignIn(browser, page, tenant, "authentik", ada);
});

test("authentik: without a signing key the test shows the signing problem", async ({
  adminPage: page,
  tenant,
}) => {
  await saveAuthentik(page, tenant, "cmsy-nokey");

  // The discovery fails, so no login page comes.
  const opened = page.waitForEvent("popup");
  await page.getByRole("button", { name: "Test sign-in" }).click();
  await (await opened).close();

  await expect(page.getByText("The test failed.")).toBeVisible();
  await expect(page.getByText("The signing algorithm is not accepted")).toBeVisible();
});

test("authentik: a domain list needs trust in the emails", async ({ adminPage: page, tenant }) => {
  await saveAuthentik(page, tenant);
  await page.getByLabel("Allowed email domains").fill("example.com");
  await expect(page.getByText("The domain list will refuse most users")).toBeVisible();
  await save(page);

  await testSignIn(page, ada);
  await expect(page.getByText("The test failed.")).toBeVisible();
  await expect(page.getByText("The email is not verified")).toBeVisible();
  // The claim email_verified of authentik.
  await expect(page.getByRole("definition").filter({ hasText: /^false$/ })).toBeVisible();

  await page.getByLabel("Trust emails from this provider").check();
  await save(page);
  await testSignIn(page, ada);
  await expect(page.getByText("The test passed.")).toBeVisible();
});

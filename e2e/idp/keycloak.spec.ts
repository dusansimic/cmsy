import { expect, test } from "../fixtures.ts";
import { type Account, approveAndSignIn, savePreset, testSignIn } from "./provider.ts";

const kim: Account = {
  name: "Kim Keycloak",
  field: (page) => page.getByLabel("Username or email"),
  logIn: async (page) => {
    await page.getByLabel("Username or email").fill("kim");
    await page.getByLabel("Password", { exact: true }).fill("the password of kim");
    await page.getByRole("button", { name: "Sign In" }).click();
  },
};

test("Keycloak: the preset passes the test and signs a person in", async ({
  adminPage: page,
  tenant,
  browser,
}) => {
  await savePreset(page, tenant, {
    preset: "Keycloak",
    address: process.env.E2E_KEYCLOAK_URL ?? "",
    application: ["Realm", "cmsy"],
  });

  await testSignIn(page, kim);
  await expect(page.getByText("The test passed.")).toBeVisible();

  await approveAndSignIn(browser, page, tenant, "Keycloak", kim);
});

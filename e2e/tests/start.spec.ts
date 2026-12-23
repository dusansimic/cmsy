import { AxeBuilder } from "@axe-core/playwright";
import { expect, type Page, test } from "@playwright/test";

const wcag22aa = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"];

declare global {
  interface Window {
    reportViolation: (violation: string) => void;
  }
}

const version = (page: Page) => page.getByRole("status").getByRole("definition");

test("shows the version of the server", async ({ page, request }) => {
  const response = await request.post("/rpc/cmsy.v1.SystemService/GetInfo", { data: {} });
  expect(response.ok()).toBe(true);
  const info: { version: string } = await response.json();
  expect(info.version).toBeTruthy();

  await page.goto("/");

  await expect(page.getByRole("heading", { level: 1, name: "Welcome to cmsy" })).toBeVisible();
  await expect(version(page)).toHaveText(info.version);
});

for (const colorScheme of ["light", "dark"] as const) {
  test(`has no accessibility violations with the ${colorScheme} theme`, async ({ page }) => {
    await page.emulateMedia({ colorScheme });
    await page.goto("/");
    await expect(version(page)).toBeVisible();
    // The app follows the system theme. Make sure that this run tests that theme.
    await expect(page.locator("html")).toHaveCSS("color-scheme", colorScheme);

    const { violations } = await new AxeBuilder({ page }).withTags(wcag22aa).analyze();

    expect(violations).toEqual([]);
  });
}

test("has no console errors and no CSP violations", async ({ page }) => {
  const errors: string[] = [];
  page.on("console", (message) => {
    if (message.type() === "error") {
      errors.push(message.text());
    }
  });
  page.on("pageerror", (error) => errors.push(error.message));
  await page.exposeFunction("reportViolation", (violation: string) => errors.push(violation));
  await page.addInitScript(() => {
    document.addEventListener("securitypolicyviolation", (event) => {
      window.reportViolation(`CSP ${event.violatedDirective}: ${event.blockedURI}`);
    });
  });

  await page.goto("/");
  await expect(version(page)).toBeVisible();
  // Fonts and the icon can load after the content.
  await page.waitForLoadState("networkidle");

  expect(errors).toEqual([]);
});

test("shows the not-found page for an unknown address", async ({ page }) => {
  await page.goto("/there/is/no/page");
  await expect(page.getByRole("heading", { level: 1, name: "Page not found" })).toBeVisible();

  await page.getByRole("link", { name: "Go to the start page" }).click();

  await expect(page).toHaveURL("/");
  await expect(page.getByRole("heading", { level: 1, name: "Welcome to cmsy" })).toBeVisible();
});

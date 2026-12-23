import { expect, heading, test, visit } from "../fixtures.ts";
import type { Page } from "@playwright/test";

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

  await visit(page, "/");

  await expect(heading(page, "Welcome to cmsy")).toBeVisible();
  await expect(version(page)).toHaveText(info.version);
});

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

  await visit(page, "/");
  await expect(version(page)).toBeVisible();
  // Fonts and the icon can load after the content.
  await page.waitForLoadState("networkidle");

  expect(errors).toEqual([]);
});

test("shows the not-found page for an unknown address", async ({ page }) => {
  await visit(page, "/there/is/no/page");
  await expect(heading(page, "Page not found")).toBeVisible();

  await page.getByRole("link", { name: "Go to the start page" }).click();

  await expect(page).toHaveURL("/");
  await expect(heading(page, "Welcome to cmsy")).toBeVisible();
});

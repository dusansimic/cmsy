import { expect, test } from "vitest";
import { renderApp } from "@/test/render";

test("shows a not-found page and leads back to the start page", async () => {
  const screen = await renderApp({ path: "/no/such/page" });

  await expect
    .element(screen.getByRole("heading", { level: 1, name: "Page not found" }))
    .toBeVisible();
  await expect.poll(() => document.title).toBe("Page not found · cmsy");

  await screen.getByRole("link", { name: "Go to the start page" }).click();

  await expect
    .element(screen.getByRole("heading", { level: 1, name: "Welcome to cmsy" }))
    .toBeVisible();
  // The focus moves to the content after a navigation.
  await expect.element(screen.getByRole("main")).toHaveFocus();
});

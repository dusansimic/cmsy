import { afterEach, beforeEach, expect, test } from "vitest";
import { syncTheme, useThemeStore } from "@/stores/theme";
import { renderApp } from "@/test/render";

let stop: () => void;

beforeEach(() => {
  localStorage.clear();
  useThemeStore.setState({ theme: "system" });
  stop = syncTheme();
});

afterEach(() => stop());

test("selects a theme and keeps the choice", async () => {
  const screen = await renderApp();
  const dark = screen.getByRole("button", { name: "Dark theme" });
  const light = screen.getByRole("button", { name: "Light theme" });

  await expect
    .element(screen.getByRole("button", { name: "System theme" }))
    .toHaveAttribute("aria-pressed", "true");

  await dark.click();
  await expect.element(dark).toHaveAttribute("aria-pressed", "true");
  await expect.poll(() => document.documentElement.classList.contains("dark")).toBe(true);
  expect(localStorage.getItem("cmsy-theme")).toContain('"theme":"dark"');

  await light.click();
  await expect.poll(() => document.documentElement.classList.contains("dark")).toBe(false);

  // A second press does not remove the selection.
  await light.click();
  await expect.element(light).toHaveAttribute("aria-pressed", "true");
});

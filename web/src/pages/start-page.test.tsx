import { Code, ConnectError } from "@connectrpc/connect";
import { expect, test } from "vitest";
import { renderApp } from "@/test/render";

test("shows a loading state until the server answers", async () => {
  const screen = await renderApp({ system: { getInfo: () => new Promise(() => {}) } });

  await expect.element(screen.getByRole("status")).toHaveTextContent("Loading server information");
});

test("shows the server version", async () => {
  const screen = await renderApp();

  await expect
    .element(screen.getByRole("heading", { level: 1, name: "Welcome to cmsy" }))
    .toBeVisible();
  await expect.element(screen.getByRole("definition")).toHaveTextContent("1.2.3");
  await expect.poll(() => document.title).toBe("cmsy");
});

test("shows an error and loads again on request", async () => {
  let calls = 0;
  const screen = await renderApp({
    system: {
      getInfo: () => {
        calls += 1;
        if (calls === 1) {
          throw new ConnectError("down", Code.Unavailable);
        }
        return { version: "1.2.3" };
      },
    },
  });

  await expect
    .element(screen.getByRole("alert"))
    .toMatchTextContent("Cannot read the server information");

  await screen.getByRole("button", { name: "Try again" }).click();

  await expect.element(screen.getByRole("definition")).toHaveTextContent("1.2.3");
  await expect.element(screen.getByRole("alert")).not.toBeInTheDocument();
});

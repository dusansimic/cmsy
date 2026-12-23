import { expect, test, vi } from "vitest";
import { routes } from "@/routes";
import { renderApp } from "@/test/render";

function BrokenPage(): never {
  throw new Error("broken");
}

test("shows an error inside the app shell when a page fails", async () => {
  // React Router prints the error. It is expected here.
  vi.spyOn(console, "error").mockImplementation(() => {});
  const [shell] = routes;
  const [boundary] = shell!.children!;

  const screen = await renderApp({
    routes: [
      {
        ...shell,
        index: false,
        children: [{ ...boundary, index: false, children: [{ path: "/", Component: BrokenPage }] }],
      },
    ],
  });

  await expect
    .element(screen.getByRole("heading", { level: 1, name: "Something went wrong" }))
    .toBeVisible();
  await expect.element(screen.getByRole("banner")).toBeVisible();
  await expect.element(screen.getByRole("button", { name: "Reload page" })).toBeVisible();
});

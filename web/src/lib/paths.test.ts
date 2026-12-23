import { expect, test } from "vitest";
import { returnPath } from "./paths";

test("goes back to a page of the same account", () => {
  expect(returnPath("/t/bakery/users?x=1", { tenant: "bakery" })).toBe("/t/bakery/users?x=1");
  expect(returnPath("/admin/waiting", { deployment: true })).toBe("/admin/waiting");
});

test.each([
  null,
  "",
  "https://evil.example/t/bakery",
  "//evil.example/t/bakery",
  "//",
  "///",
  "/\t/",
  "/\\evil.example",
  "javascript:alert(1)",
  "t/bakery/users",
  "/t/bakery-two",
  "/t/bakery/../other",
  "/admin",
  "/t/bakery/login",
])("does not go to %s", (next) => {
  expect(returnPath(next, { tenant: "bakery" })).toBe("/t/bakery");
});

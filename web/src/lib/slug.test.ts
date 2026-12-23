import { expect, test } from "vitest";
import { apiName, slugify } from "./slug";

test("makes a slug with hyphens", () => {
  expect(slugify("  Đorđe's Bakery! ")).toBe("djordje-s-bakery");
  expect(slugify("a".repeat(70))).toHaveLength(63);
});

test.each([
  ["Product page", "product_page"],
  ["Cena (€)", "cena"],
  ["2024 prices", "prices"],
  ["_Internal_", "internal"],
  ["Žuta Šljiva", "zuta_sljiva"],
  ["Цена", ""],
  [`${"a".repeat(39)} b`, "a".repeat(39)],
])("makes the API name of %j", (label, name) => {
  expect(apiName(label)).toBe(name);
});

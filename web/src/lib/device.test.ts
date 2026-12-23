import { expect, test } from "vitest";
import { parseDevice } from "./device";
import { slugify } from "./slug";

test.each([
  [
    "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140 Safari/537.36",
    "Chrome",
    "Linux",
  ],
  [
    "Mozilla/5.0 (Windows NT 10.0) AppleWebKit/537.36 Chrome/140 Safari/537.36 Edg/140",
    "Edge",
    "Windows",
  ],
  [
    "Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X) AppleWebKit/605.1.15 Version/26.0 Safari/604.1",
    "Safari",
    "iOS",
  ],
  ["Mozilla/5.0 (Macintosh; rv:140.0) Gecko/20100101 Firefox/140.0", "Firefox", "macOS"],
])("reads the browser and the system of %s", (userAgent, browser, system) => {
  expect(parseDevice(userAgent)).toEqual({ browser, system });
});

test("does not guess an unknown user agent", () => {
  expect(parseDevice("curl/8.0")).toBeUndefined();
});

test.each([
  ["Bakery Novi Sad", "bakery-novi-sad"],
  ["  Đorđe's Čarda! ", "djordje-s-carda"],
  ["---", ""],
])("makes a slug from %s", (name, slug) => {
  expect(slugify(name)).toBe(slug);
});

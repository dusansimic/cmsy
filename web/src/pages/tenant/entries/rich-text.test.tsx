/** In the browser, because the check reads HTML entities as a website does. */
import { expect, test } from "vitest";
// The server tests its rules with the same file.
import links from "../../../../../server/internal/richtext/testdata/links.json";
import { cleanDoc, isAllowedLink } from "./rich-text";

test("allows the same links as the server", () => {
  expect(links.allowed.length).toBeGreaterThan(0);
  expect(links.refused.length).toBeGreaterThan(0);
  for (const href of links.allowed) {
    expect([href, isAllowedLink(href)]).toEqual([href, true]);
  }
  for (const href of [...links.refused, `/${"a".repeat(2048)}`]) {
    expect([href, isAllowedLink(href)]).toEqual([href, false]);
  }
});

const listFrom = (start: number) => cleanDoc({ type: "orderedList", attrs: { start, type: null } });

// The server does not store it, so a saved value would differ from the sent one.
test("does not send the start of a list that starts at 1", () => {
  expect(listFrom(1)).toEqual({ type: "orderedList" });
  expect(listFrom(3)).toEqual({ type: "orderedList", attrs: { start: 3 } });
});

import { create } from "@bufbuild/protobuf";
import { afterAll, beforeAll, describe, expect, test, vi } from "vitest";
import { ContentTypeSchema, TextFormat } from "@/gen/cmsy/v1/schema_pb";
import { article, entryOf } from "@/test/entries";
import {
  followingSlugs,
  fromLocalInput,
  hintFor,
  localeState,
  previewLink,
  toLocalInput,
} from "./model";
import { cleanDoc } from "./rich-text";

beforeAll(() => {
  vi.stubGlobal("window", { location: { origin: "http://cms.example.com" } });
});
afterAll(() => {
  vi.unstubAllGlobals();
});

test("keeps the moment of a date and time", () => {
  expect(fromLocalInput(toLocalInput("2026-12-31T10:05:00Z"))).toBe("2026-12-31T10:05:00Z");
  expect(fromLocalInput(toLocalInput("2026-06-01T23:59:30Z"))).toBe("2026-06-01T23:59:30Z");
  expect(fromLocalInput("")).toBeNull();
  expect(toLocalInput(undefined)).toBe("");
});

test("lets a slug follow its source only while it is the slug of the source", () => {
  const values = {
    shared: {},
    locales: { en: { title: "Rye bread", slug: "rye-bread" }, sr: { title: "Hleb", slug: "x" } },
  };

  expect([...followingSlugs(article, values, "en", false)]).toEqual(["en/slug"]);
  expect([...followingSlugs(article, values, "en", true)]).toEqual([]);
});

test("gives the state of each language", () => {
  const entry = entryOf({
    published: { locales: [{ locale: "en", values: { title: "Rye bread" } }] },
  });
  const values = { shared: {}, locales: { en: { title: "Rye bread" }, sr: {} } };

  expect(localeState(entry, values, "en")).toBe("published");
  expect(localeState(entry, values, "sr")).toBe("draft");
  expect(localeState(entry, values, "de")).toBe("none");
  expect(localeState(entry, { shared: {}, locales: { en: {} } }, "en")).toBe("changed");
});

describe("preview", () => {
  const values = { shared: {}, locales: { sr: { slug: "raž & so" } } };

  test("fills in the parts of the address", () => {
    expect(previewLink(article, values, "sr", "id1")).toEqual({
      url: "https://example.com/sr/articles/ra%C5%BE%20%26%20so",
    });
  });

  test("says what is missing", () => {
    expect(previewLink(article, values, "en", "id1")).toEqual({ missing: "slug" });
  });

  test("is not there without a preview address", () => {
    const type = create(ContentTypeSchema, { ...article, previewUrl: "" });
    expect(previewLink(type, values, "sr", "id1")).toBeUndefined();
  });
});

const field = (settings: (typeof article.fields)[number]["settings"]) => ({
  ...article.fields[0]!,
  settings,
});

test("gives hints for values that the server will refuse", () => {
  const integer = field({
    case: "integer",
    value: { $typeName: "cmsy.v1.IntegerSettings", min: 1n },
  });
  const email = field({
    case: "text",
    value: {
      $typeName: "cmsy.v1.TextSettings",
      maxLength: 8,
      pattern: "",
      format: TextFormat.EMAIL,
      unique: false,
    },
  });

  expect(hintFor(integer, "1.5")).toEqual({ key: "integer" });
  expect(hintFor(integer, "0")).toEqual({ key: "tooSmall", limit: "1" });
  expect(hintFor(integer, "2")).toBeUndefined();
  expect(hintFor(email, "abc")).toEqual({ key: "email" });
  expect(hintFor(email, "abcdefghi@x.com")).toEqual({ key: "tooLong", limit: "8" });
});

test("removes all attributes of a document that are not used", () => {
  expect(
    cleanDoc({
      type: "doc",
      content: [
        { type: "orderedList", attrs: { start: 3, type: null } },
        { type: "codeBlock", attrs: { language: null } },
        {
          type: "paragraph",
          content: [
            {
              type: "text",
              text: "a",
              marks: [
                { type: "link", attrs: { href: "/x", target: "_blank", class: "c" } },
                { type: "link", attrs: { href: "javascript:x" } },
                { type: "bold" },
              ],
            },
          ],
        },
      ],
    }),
  ).toEqual({
    type: "doc",
    content: [
      { type: "orderedList", attrs: { start: 3 } },
      { type: "codeBlock" },
      {
        type: "paragraph",
        content: [
          {
            type: "text",
            text: "a",
            marks: [{ type: "link", attrs: { href: "/x" } }, { type: "bold" }],
          },
        ],
      },
    ],
  });
});

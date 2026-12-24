import { z } from "astro/zod";
import { describe, expect, test } from "vitest";
import type { ApiType } from "../src/api.js";
import { model } from "../src/model.js";
import { article, field, id, media, testSchema } from "./server.js";

const schema = testSchema();
const fields = schema.content_types[0]!.fields;
const values = (more: Record<string, unknown> = {}) => {
  const item = article(1, more);
  return {
    ...item.fields,
    published_at: item.published_at,
    updated_at: item.updated_at,
    locale: null,
  };
};
const parses = (data: unknown) =>
  z.safeParse(model(fields, schema.block_types).schema, data).success;

describe("model", () => {
  test("accepts what the API promises", () => {
    expect(parses(values())).toBe(true);
    const full = values({
      title: null,
      color: "a removed option",
      tags: ["a", "removed"],
      author: { id: id(2), type: "author" },
      related: [{ id: id(3), type: "article" }],
      cover: media(4, { width: null, height: null }),
      gallery: [media(5, { kind: "a new kind", new_member: 1 })],
      sections: [
        // Members of data can be missing or null.
        { id: id(6), type: "hero", data: {} },
        { id: id(7), type: "hero", data: { heading: null, image: null, link: null, inner: [] } },
        { id: id(8), type: "quote", data: { text: "x", new_member: true } },
        // A block of a type that the field does not accept any more.
        { id: id(9), type: "removed", data: { any: 1 } },
      ],
    });
    expect(parses(full)).toBe(true);
  });

  test.each([
    ["a missing field", { title: undefined }],
    ["a wrong type", { views: 12 }],
    [
      "a wrong value in a known block",
      { sections: [{ id: id(6), type: "quote", data: { text: 1 } }] },
    ],
    ["null for a list", { tags: null }],
  ])("refuses %s", (_name, change) => {
    expect(parses(values(change))).toBe(false);
  });

  test("escapes all texts of the schema", () => {
    const evil = 'x*/ import "evil"; /*';
    const blockType: ApiType = {
      name: 'bad"name\n',
      kind: "block",
      fields: [field('na"me', "text", { label: "line\nbreak */" })],
    };
    const { types } = model(
      [
        field("color", "select", { label: evil, options: [{ value: '"; evil(); "' }] }),
        field("title", "text", { label: "The title" }),
        field("blocks", "blocks", { block_types: [blockType.name] }),
        field("later", "a_new_kind"),
      ],
      [blockType],
    );
    expect(types).not.toContain('import "evil"');
    expect(types).not.toContain("*/ import");
    expect(types).toContain('"color": "\\"; evil(); \\"" | (string & {}) | null;');
    expect(types).toContain('  /** The title */\n  "title": string | null;');
    expect(types).toContain(
      'type Block0 = CmsyBlock<"bad\\"name\\n", {\n  "na\\"me"?: string | null;\n}>;',
    );
    expect(types).toContain('"later": unknown;');
  });

  test("ends for block types that contain each other", () => {
    const blockTypes: ApiType[] = ["a", "b"].map((name) => ({
      name,
      kind: "block",
      fields: [field("inner", "blocks", { block_types: ["a", "b"] })],
    }));
    const result = model([field("list", "blocks", { block_types: ["a"] })], blockTypes);
    expect(result.types).toContain('CmsyBlock<"a", Record<string, unknown>>');
    const data = {
      list: [{ id: id(1), type: "a", data: { inner: [{ id: id(2), type: "b", data: {} }] } }],
      published_at: "",
      updated_at: "",
      locale: null,
    };
    expect(z.safeParse(result.schema, data).success).toBe(true);
  });
});

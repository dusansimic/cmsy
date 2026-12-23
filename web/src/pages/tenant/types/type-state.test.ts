import { create } from "@bufbuild/protobuf";
import { expect, test } from "vitest";
import { ContentTypeKind, ContentTypeSchema, TextFormat } from "@/gen/cmsy/v1/schema_pb";
import {
  editorReducer,
  type Editor,
  fieldChanged,
  fieldKinds,
  fromType,
  hasEdits,
  isInt64,
  isLarger,
  kindsFor,
  newField,
  openEditor,
  toChange,
  type TypeAction,
} from "./type-state";

/** A type with one field of each kind. */
const product = create(ContentTypeSchema, {
  id: "type-1",
  name: "product",
  label: "Product",
  kind: ContentTypeKind.COLLECTION,
  titleField: "title",
  previewUrl: "https://example.com/{locale}/{slug}",
  public: true,
  revision: 7n,
  fields: [
    {
      id: "f1",
      name: "title",
      label: "Title",
      help: "Short",
      required: true,
      translated: true,
      settings: {
        case: "text",
        value: { maxLength: 80, pattern: "a+", format: TextFormat.URL, unique: true },
      },
    },
    { id: "f2", name: "text", label: "Text", settings: { case: "longText", value: {} } },
    {
      id: "f3",
      name: "slug",
      label: "Slug",
      settings: { case: "slug", value: { sourceField: "title" } },
    },
    { id: "f4", name: "body", label: "Body", settings: { case: "richText", value: {} } },
    {
      id: "f5",
      name: "stock",
      label: "Stock",
      settings: { case: "integer", value: { min: 0n, max: 9223372036854775807n } },
    },
    {
      id: "f6",
      name: "price",
      label: "Price",
      settings: { case: "decimal", value: { min: "0.05" } },
    },
    { id: "f7", name: "sold", label: "Sold", settings: { case: "boolean", value: {} } },
    { id: "f8", name: "day", label: "Day", settings: { case: "date", value: {} } },
    { id: "f9", name: "time", label: "Time", settings: { case: "dateTime", value: {} } },
    {
      id: "f10",
      name: "color",
      label: "Color",
      hidden: true,
      settings: {
        case: "select",
        value: { options: [{ value: "red", label: "Red" }], multiple: true },
      },
    },
    {
      id: "f11",
      name: "maker",
      label: "Maker",
      settings: { case: "relation", value: { targetTypeId: "type-2", multiple: true } },
    },
  ],
});

const edit = (...actions: TypeAction[]): Editor =>
  actions.reduce(editorReducer, openEditor(product));

const names = (editor: Editor) => toChange(editor.edit).type?.fields.map((field) => field.name);

test("converts a type to the state and back without a change", () => {
  const change = toChange(fromType(product));

  expect(change.type).toEqual(product);
  expect(change.deleteFieldIds).toEqual([]);
  expect(hasEdits(fromType(product), product)).toBe(false);
});

test("keeps the numbers of an integer field exact", () => {
  const state = fromType(product);
  const stock = state.fields[4]!;
  expect(stock.min).toBe("0");
  expect(stock.max).toBe("9223372036854775807");

  stock.min = "-9223372036854775808";
  stock.max = "";
  const settings = toChange(state).type?.fields[4]?.settings;

  expect(settings?.value).toMatchObject({ min: -9223372036854775808n });
  expect(settings?.value).not.toHaveProperty("max", expect.anything());
});

test("gives an empty new type with no edits", () => {
  const editor = openEditor(undefined);

  expect(editor.edit.kind).toBe(ContentTypeKind.COLLECTION);
  expect(toChange(editor.edit).type).toMatchObject({ id: "", revision: 0n, fields: [] });
  expect(hasEdits(editor.edit, undefined)).toBe(false);
  expect(hasEdits({ ...editor.edit, label: "A" }, undefined)).toBe(true);
});

test("makes the API name of a new type from the label until the user changes it", () => {
  let editor = openEditor(undefined);
  editor = editorReducer(editor, { type: "set", values: { label: "Product page" } });
  expect(editor.edit.name).toBe("product_page");

  editor = editorReducer(editor, { type: "set", values: { name: "page" } });
  editor = editorReducer(editor, { type: "set", values: { label: "Other" } });
  expect(editor.edit.name).toBe("page");
});

test("keeps the API name of a saved type when the label changes", () => {
  expect(edit({ type: "set", values: { label: "Goods" } }).edit.name).toBe("product");
});

test("follows a new name of the title field and of the source of a slug", () => {
  const title = fromType(product).fields[0]!;
  const editor = edit({ type: "saveField", field: { ...title, name: "heading" } });
  const type = toChange(editor.edit).type;

  expect(type?.titleField).toBe("heading");
  expect(type?.fields[2]?.settings.value).toMatchObject({ sourceField: "heading" });
});

test("drops the title field while it is hidden, and the slug source while it is deleted", () => {
  const hidden = edit({ type: "hideField", key: "f1", hidden: true });
  const type = toChange(hidden.edit).type;

  expect(type?.titleField).toBe("");
  // A hidden field can stay the source. It keeps "required" for later.
  expect(type?.fields[2]?.settings.value).toMatchObject({ sourceField: "title" });
  expect(type?.fields[0]).toMatchObject({ hidden: true, required: true });

  const deleted = editorReducer(hidden, { type: "deleteField", key: "f1", deleted: true });
  expect(toChange(deleted.edit).type?.fields[1]?.settings.value).toMatchObject({
    sourceField: "",
  });

  // Showing it again brings everything back.
  const shown = editorReducer(hidden, { type: "hideField", key: "f1", hidden: false });
  expect(hasEdits(shown.edit, product)).toBe(false);
});

test("puts a deleted field in the list of IDs, and undoes it", () => {
  const deleted = edit({ type: "deleteField", key: "f10", deleted: true });

  expect(toChange(deleted.edit).deleteFieldIds).toEqual(["f10"]);
  expect(names(deleted)).not.toContain("color");

  const undone = editorReducer(deleted, { type: "deleteField", key: "f10", deleted: false });
  expect(hasEdits(undone.edit, product)).toBe(false);
});

test("moves, adds and removes fields", () => {
  const moved = edit({ type: "moveField", key: "f2", by: -1 });
  expect(names(moved)?.slice(0, 2)).toEqual(["text", "title"]);
  expect(hasEdits(moved.edit, product)).toBe(true);

  // Nothing moves past the ends.
  expect(edit({ type: "moveField", key: "f1", by: -1 }).edit).toEqual(fromType(product));
  expect(edit({ type: "moveField", key: "f11", by: 1 }).edit).toEqual(fromType(product));

  const field = { ...newField("new-1"), name: "extra", label: "Extra" };
  const added = edit({ type: "saveField", field });
  expect(toChange(added.edit).type?.fields.at(-1)).toMatchObject({ id: "", name: "extra" });
  expect(editorReducer(added, { type: "removeField", key: "new-1" }).edit).toEqual(
    fromType(product),
  );
});

test("loads a new version and drops the edits", () => {
  const newer = create(ContentTypeSchema, { ...product, label: "Goods", revision: 8n });
  const editor = editorReducer(edit({ type: "set", values: { label: "Mine" } }), {
    type: "load",
    saved: newer,
  });

  expect(editor.edit).toMatchObject({ label: "Goods", revision: 8n });
  expect(hasEdits(editor.edit, editor.saved)).toBe(false);
});

test("marks a field as changed only for its own values", () => {
  const [title, , slug] = fromType(product).fields;

  expect(fieldChanged(title!, title!)).toBe(false);
  expect(fieldChanged({ ...title!, help: "Long" }, title!)).toBe(true);
  // A new name of the source does not change the slug field.
  expect(fieldChanged(slug!, slug!)).toBe(false);
  // Settings of another kind are not part of the field.
  expect(fieldChanged({ ...title!, min: "1" }, title!)).toBe(false);
});

test("allows only safe changes of the kind of a saved field", () => {
  const fields = new Map(fromType(product).fields.map((field) => [field.kind, field]));

  expect(kindsFor(undefined)).toEqual(fieldKinds);
  expect(kindsFor(fields.get("integer"))).toEqual(["integer", "decimal"]);
  expect(kindsFor(fields.get("text"))).toEqual(["text", "longText"]);
  expect(kindsFor(fields.get("decimal"))).toEqual(["decimal"]);
  expect(kindsFor(fields.get("longText"))).toEqual(["longText"]);
});

test.each([
  ["0", true],
  ["-9223372036854775808", true],
  ["9223372036854775807", true],
  ["9223372036854775808", false],
  ["1.5", false],
  ["1e3", false],
  [" 1", false],
  ["", false],
])("checks the int64 %j", (value, ok) => {
  expect(isInt64(value)).toBe(ok);
});

test("compares decimal numbers exactly", () => {
  expect(isLarger("0.100000000000000000000000000002", "0.100000000000000000000000000001")).toBe(
    true,
  );
  expect(isLarger("-2", "-1.5")).toBe(false);
  expect(isLarger("-1.5", "-2")).toBe(true);
  expect(isLarger("1.50", "1.5")).toBe(false);
});

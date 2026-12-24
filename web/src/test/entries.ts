/** A content type with all kinds of fields, and a server of entries in memory. */
import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  type Entry,
  EntrySchema,
  EntryStatus,
  EntrySummarySchema,
  type FieldErrorSchema,
} from "@/gen/cmsy/v1/entries_pb";
import { ErrorDetailSchema, ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { LocaleSchema } from "@/gen/cmsy/v1/locales_pb";
import { ContentTypeKind, ContentTypeSchema } from "@/gen/cmsy/v1/schema_pb";
import { type Block, isBlockList } from "@/pages/tenant/entries/blocks";
import { applyChanges, type Changes, type Draft } from "@/pages/tenant/entries/values";

export const ids = {
  article: "0199c000-0000-7000-8000-0000000000b1",
  person: "0199c000-0000-7000-8000-0000000000b2",
  settings: "0199c000-0000-7000-8000-0000000000b3",
  entry: "0199c000-0000-7000-8000-0000000000e1",
  anna: "0199c000-0000-7000-8000-0000000000e2",
  boris: "0199c000-0000-7000-8000-0000000000e3",
};

export const locales = [
  create(LocaleSchema, { code: "en", name: "English", isDefault: true }),
  create(LocaleSchema, { code: "sr", name: "Serbian" }),
];

export const article = create(ContentTypeSchema, {
  id: ids.article,
  name: "article",
  label: "Article",
  kind: ContentTypeKind.COLLECTION,
  titleField: "title",
  previewUrl: "https://example.com/{locale}/articles/{slug}",
  fields: [
    {
      id: "title",
      name: "title",
      label: "Title",
      required: true,
      translated: true,
      settings: { case: "text", value: {} },
    },
    {
      id: "slug",
      name: "slug",
      label: "Slug",
      translated: true,
      settings: { case: "slug", value: { sourceField: "title" } },
    },
    { id: "views", name: "views", label: "Views", settings: { case: "integer", value: {} } },
    { id: "code", name: "code", label: "Code", settings: { case: "text", value: {} } },
  ],
});

export const person = create(ContentTypeSchema, {
  id: ids.person,
  name: "person",
  label: "Person",
  kind: ContentTypeKind.COLLECTION,
  titleField: "name",
  fields: [{ id: "name", name: "name", label: "Name", settings: { case: "text", value: {} } }],
});

export const settings = create(ContentTypeSchema, {
  id: ids.settings,
  name: "settings",
  label: "Site settings",
  kind: ContentTypeKind.SINGLE,
  fields: [{ id: "motto", name: "motto", label: "Motto", settings: { case: "text", value: {} } }],
});

/** The values of an entry, not a full message. */
export type EntryInit = Exclude<MessageInitShape<typeof EntrySchema>, Entry>;

export const at = timestampFromDate(new Date("2026-12-20T10:00:00Z"));

export function entryOf(init: EntryInit = {}) {
  return create(EntrySchema, {
    id: ids.entry,
    typeId: ids.article,
    revision: 1n,
    status: EntryStatus.DRAFT,
    draft: {
      shared: { views: "7" },
      locales: [{ locale: "en", values: { title: "Rye bread", slug: "rye-bread" } }],
    },
    createdAt: at,
    createdByName: "Anna",
    updatedAt: at,
    updatedByName: "Anna",
    ...init,
  });
}

export const summary = (id: string, title: string, typeId = ids.person) =>
  create(EntrySummarySchema, { id, typeId, title, status: EntryStatus.PUBLISHED });

export function entryError(
  reason: ErrorReason,
  fieldErrors: MessageInitShape<typeof FieldErrorSchema>[] = [],
) {
  return new ConnectError("server text that no user must see", Code.FailedPrecondition, undefined, [
    { desc: ErrorDetailSchema, value: { reason, fieldErrors } },
  ]);
}

const many = Array.from({ length: 12 }, (_, i) => ({
  value: `t${i + 1}`,
  label: `Topic ${i + 1}`,
}));

/** A type with a field of each kind, none of them translated. */
export const everything = create(ContentTypeSchema, {
  id: "0199c000-0000-7000-8000-0000000000b4",
  name: "everything",
  label: "Everything",
  kind: ContentTypeKind.COLLECTION,
  titleField: "name",
  fields: [
    { id: "name", name: "name", label: "Name", settings: { case: "text", value: {} } },
    {
      id: "intro",
      name: "intro",
      label: "Intro",
      help: "A short text.",
      settings: { case: "longText", value: {} },
    },
    { id: "body", name: "body", label: "Body", settings: { case: "richText", value: {} } },
    { id: "slug", name: "slug", label: "Slug", settings: { case: "slug", value: {} } },
    { id: "count", name: "count", label: "Count", settings: { case: "integer", value: {} } },
    { id: "price", name: "price", label: "Price", settings: { case: "decimal", value: {} } },
    { id: "live", name: "live", label: "Live", settings: { case: "boolean", value: {} } },
    {
      id: "agree",
      name: "agree",
      label: "Agree",
      required: true,
      settings: { case: "boolean", value: {} },
    },
    { id: "day", name: "day", label: "Day", settings: { case: "date", value: {} } },
    { id: "moment", name: "moment", label: "Moment", settings: { case: "dateTime", value: {} } },
    {
      id: "color",
      name: "color",
      label: "Color",
      settings: {
        case: "select",
        value: {
          options: [
            { value: "red", label: "Red" },
            { value: "blue", label: "Blue" },
          ],
        },
      },
    },
    {
      id: "topics",
      name: "topics",
      label: "Topics",
      settings: { case: "select", value: { options: many, multiple: true } },
    },
    {
      id: "author",
      name: "author",
      label: "Author",
      settings: { case: "relation", value: { targetTypeId: ids.person } },
    },
    {
      id: "editors",
      name: "editors",
      label: "Editors",
      settings: { case: "relation", value: { targetTypeId: ids.person, multiple: true } },
    },
  ],
});

const kept = (blocks: Block[]): Block[] =>
  blocks.map((block) => ({
    ...block,
    data: Object.fromEntries(
      Object.entries(block.data).flatMap(([field, value]) =>
        value === null ? [] : [[field, isBlockList(value) ? kept(value) : value]],
      ),
    ),
  }));

const keptValues = (values: Draft["shared"]) =>
  Object.fromEntries(
    Object.entries(values).map(([field, value]) => [
      field,
      isBlockList(value) ? kept(value) : value,
    ]),
  );

/** The draft that the server has after a save. A null in a block removes the value. */
export function savedDraft(draft: Draft, changes: Changes): Draft {
  const next = applyChanges(draft, changes);
  return {
    shared: keptValues(next.shared),
    locales: Object.fromEntries(
      Object.entries(next.locales).map(([code, values]) => [code, keptValues(values)]),
    ),
  };
}

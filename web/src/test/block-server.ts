/**
 * A server of one entry with blocks, in memory. It has the rules of the real
 * server for stored values in blocks: see the comment of EntryService. The types
 * of the server can change while clients still have the old ones.
 */
import { create, type JsonValue } from "@bufbuild/protobuf";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { type ContentType, ContentTypeKind, ContentTypeSchema } from "@/gen/cmsy/v1/schema_pb";
import { allBlocks, asBlocks, type Block, byId, isBlockList } from "@/pages/tenant/entries/blocks";
import { applyChanges, type Changes, type Draft, toVersion } from "@/pages/tenant/entries/values";
import { entryError, entryOf, locales } from "./entries";

const text = (id: string) => ({
  id,
  name: id,
  label: id,
  settings: { case: "text" as const, value: {} },
});
const blocks = (id: string, type: string) => ({
  id,
  name: id,
  label: id,
  settings: { case: "blocks" as const, value: { blockTypeIds: [type] } },
});

/**
 * The parts that an admin hides and shows: a field of each level, and the type
 * of the inner blocks.
 */
export interface Hidden {
  note: boolean;
  extra: boolean;
  card: boolean;
}

export function typesOf(hidden: Hidden, without: ReadonlySet<string> = new Set()) {
  const block = { kind: ContentTypeKind.BLOCK };
  const card = create(ContentTypeSchema, {
    ...block,
    id: "card",
    name: "card",
    hidden: hidden.card,
    fields: [text("text"), { ...text("extra"), hidden: hidden.extra }],
  });
  const section = create(ContentTypeSchema, {
    ...block,
    id: "section",
    name: "section",
    fields: [text("title"), { ...text("note"), hidden: hidden.note }, blocks("cards", "card")],
  });
  const type = create(ContentTypeSchema, {
    id: "page",
    fields: [{ ...blocks("page", "section"), translated: true }],
  });
  const all = [type, section, card].filter((item) => !without.has(item.id));
  for (const item of all) {
    item.fields = item.fields.filter((field) => !without.has(field.id));
  }
  return { type, types: all, locales };
}

const schemaChanged = () => entryError(ErrorReason.SCHEMA_CHANGED);

export function blockServer(start: Block[]) {
  const hidden: Hidden = { note: false, extra: false, card: false };
  /** The IDs of deleted fields and block types. */
  const deleted = new Set<string>();
  let draft: Draft = { shared: {}, locales: { en: { page: start } } };
  let revision = 1n;

  const context = () => typesOf(hidden, deleted);
  const typeOf = (id: string): ContentType | undefined =>
    context().types.find((type) => type.id === id);

  /** A value as the answers have it. */
  const shown = (list: Block[]): Block[] =>
    list.map((block) => {
      const type = typeOf(block.type);
      const data: Block["data"] = {};
      for (const field of type && !type.hidden ? type.fields : []) {
        const value = block.data[field.id];
        if (!field.hidden && value !== undefined) {
          data[field.id] = isBlockList(value) ? shown(value) : value;
        }
      }
      return { ...block, data };
    });

  /** A value of a request, with the hidden values of the stored one. */
  const decode = (value: JsonValue, stored: Map<string, Block>): Block[] =>
    asBlocks(value).map((block) => {
      const type = typeOf(block.type);
      const old = stored.get(block.id);
      const before = old?.type === block.type ? old : undefined;
      if (!type || (!before && type.hidden)) {
        throw entryError(ErrorReason.ENTRY_INVALID, [
          { fieldId: "page", blockId: block.id, blocksFieldId: "page", locale: "en" },
        ]);
      }
      if (type.hidden) {
        if (Object.keys(block.data).length > 0) {
          throw schemaChanged();
        }
        return { ...block, data: before!.data };
      }
      const visible = type.fields.filter((field) => !field.hidden).map((field) => field.id);
      if (Object.keys(block.data).some((id) => !visible.includes(id))) {
        throw schemaChanged();
      }
      const data: Block["data"] = {};
      for (const field of type.fields) {
        const given = block.data[field.id];
        const kept = before?.data[field.id];
        if (field.hidden ? kept !== undefined : given === undefined) {
          if (!field.hidden && kept !== undefined) {
            // The client does not know the value, so it did not remove it.
            throw schemaChanged();
          }
          if (kept !== undefined) {
            data[field.id] = kept;
          }
        } else if (!field.hidden && given !== null && given !== undefined) {
          const next = field.id === "cards" ? decode(given, stored) : given;
          if (!Array.isArray(next) || next.length > 0) {
            data[field.id] = next;
          }
        }
      }
      return { ...block, data };
    });

  const answer = () =>
    entryOf({
      revision,
      typeId: "page",
      draft: toVersion({
        shared: draft.shared,
        locales: Object.fromEntries(
          Object.entries(draft.locales).map(([code, values]): [string, Draft["shared"]] => [
            code,
            values?.page ? { page: shown(asBlocks(values.page)) } : {},
          ]),
        ),
      }),
    });

  return {
    hidden,
    deleted,
    context,
    answer,
    /** All stored values, also the hidden ones. */
    stored: () => asBlocks(draft.locales.en?.page),
    revision: () => revision,
    save(sent: bigint, changes: Changes) {
      if (sent !== revision) {
        throw entryError(ErrorReason.ENTRY_CHANGED);
      }
      const given = changes.locales.en?.page;
      if (given !== undefined) {
        const stored = byId(allBlocks(draft.locales.en?.page));
        const page = given === null ? null : decode(given, stored);
        const next: Draft = { shared: {}, locales: { en: { page } } };
        draft = applyChanges(draft, { ...changes, ...next });
        revision++;
      }
      return answer();
    },
  };
}

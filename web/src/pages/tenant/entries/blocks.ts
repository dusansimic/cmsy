/**
 * The value of a blocks field: a list of blocks, and blocks inside blocks. All
 * functions are pure and recursive. They keep the objects that do not change, so
 * that React does not draw them again. This file has no React code.
 */
import type { JsonValue } from "@bufbuild/protobuf";
import type { FieldError } from "@/gen/cmsy/v1/entries_pb";
import type { ContentType } from "@/gen/cmsy/v1/schema_pb";
import { uuidv7 } from "@/lib/uuid";

/** The levels of blocks inside a block. The server has the same constant. */
export const maxBlockDepth = 1;
/** The most blocks of one value, on all levels. */
export const maxBlocks = 500;

export type Block = {
  id: string;
  type: string;
  /** The values by field ID of the block type. */
  data: { [field: string]: JsonValue };
};

export const isObject = (value: unknown): value is Record<string, JsonValue> =>
  typeof value === "object" && value !== null && !Array.isArray(value);

/** Compares two values. The order of the keys does not count. */
export function equal(a: JsonValue | undefined, b: JsonValue | undefined): boolean {
  if (a === b) {
    return true;
  }
  if (Array.isArray(a)) {
    return Array.isArray(b) && a.length === b.length && a.every((item, i) => equal(item, b[i]));
  }
  if (isObject(a) && isObject(b)) {
    const keys = Object.keys(a);
    return keys.length === Object.keys(b).length && keys.every((key) => equal(a[key], b[key]));
  }
  return (a ?? null) === null && (b ?? null) === null;
}

const isBlock = (value: unknown): value is Block =>
  isObject(value) &&
  typeof value.id === "string" &&
  typeof value.type === "string" &&
  isObject(value.data);

/** An empty list is not one: an empty value has no key. */
export const isBlockList = (value: unknown): value is Block[] =>
  Array.isArray(value) && value.length > 0 && value.every(isBlock);

const none: Block[] = [];

export const asBlocks = (value: unknown): Block[] => (isBlockList(value) ? value : none);

/** The value of a list. An empty list is no value. */
export const listValue = (blocks: Block[]): Block[] | null => (blocks.length > 0 ? blocks : null);

export const byId = (blocks: Block[]) => new Map(blocks.map((block) => [block.id, block]));

/** The blocks of the data of a block, one list for each blocks field. */
export const innerLists = (block: Block): Block[][] =>
  Object.values(block.data).filter(isBlockList);

/** All blocks on all levels, in the order of the page. */
export function allBlocks(value: unknown): Block[] {
  return asBlocks(value).flatMap((block) => [block, ...innerLists(block).flatMap(allBlocks)]);
}

/** The blocks from the list of the value down to the block. */
export function findBlock(value: unknown, id: string): Block[] | undefined {
  for (const block of asBlocks(value)) {
    if (block.id === id) {
      return [block];
    }
    for (const inner of innerLists(block)) {
      const found = findBlock(inner, id);
      if (found) {
        return [block, ...found];
      }
    }
  }
  return undefined;
}

/** Changes one block, on any level. */
export function updateBlock(blocks: Block[], id: string, change: (block: Block) => Block): Block[] {
  let changed = false;
  const next = blocks.map((block) => {
    let result = block;
    if (block.id === id) {
      result = change(block);
    } else {
      for (const [field, value] of Object.entries(block.data)) {
        if (isBlockList(value)) {
          const inner = updateBlock(value, id, change);
          if (inner !== value) {
            result = setData(result, field, listValue(inner));
          }
        }
      }
    }
    changed ||= result !== block;
    return result;
  });
  return changed ? next : blocks;
}

export function setData(block: Block, field: string, value: JsonValue | undefined): Block {
  const { [field]: old, ...rest } = block.data;
  if (value === old) {
    return block;
  }
  const data = value === null || value === undefined ? rest : { ...block.data, [field]: value };
  return { ...block, data };
}

export const insertBlock = (blocks: Block[], index: number, block: Block) =>
  blocks.toSpliced(index, 0, block);

export const removeBlock = (blocks: Block[], id: string) =>
  blocks.filter((block) => block.id !== id);

/** Puts a block at an index of the list without it. */
export function moveBlock(blocks: Block[], id: string, to: number): Block[] {
  const from = blocks.findIndex((block) => block.id === id);
  const moved = blocks[from];
  if (!moved || from === to || to < 0 || to >= blocks.length) {
    return blocks;
  }
  return blocks.toSpliced(from, 1).toSpliced(to, 0, moved);
}

export const newBlock = (type: string): Block => ({ id: uuidv7(), type, data: {} });

/** A copy with new IDs on all levels. */
export const copyBlock = (block: Block): Block => ({
  id: uuidv7(),
  type: block.type,
  data: Object.fromEntries(
    Object.entries(block.data).map(([field, value]) => [
      field,
      isBlockList(value) ? value.map(copyBlock) : value,
    ]),
  ),
});

/**
 * True if the server can have values of the block that the form does not show:
 * the type of the block is hidden, or it has hidden fields.
 */
export function hidesValues(block: Block, types: ContentType[]): boolean {
  const type = types.find((item) => item.id === block.type);
  return type !== undefined && (type.hidden || type.fields.some((field) => field.hidden));
}

/**
 * The blocks that a copy can have, on all levels: a new block cannot be of a
 * hidden type.
 */
export const copyable = (blocks: Block[], types: ContentType[]): Block[] =>
  blocks
    .filter((block) => !types.find((type) => type.id === block.type)?.hidden)
    .map((block) => ({
      ...block,
      data: Object.fromEntries(
        Object.entries(block.data).flatMap(([field, value]) => {
          const next = isBlockList(value) ? listValue(copyable(value, types)) : value;
          return next === null ? [] : [[field, next]];
        }),
      ),
    }));

/** True if the block has a value that is lost when the block goes away. */
export const hasContent = (block: Block) => Object.keys(block.data).length > 0;

function shareBlock(old: Block | undefined, next: Block): Block {
  if (!old) {
    return next;
  }
  if (equal(old, next)) {
    return old;
  }
  const data = Object.fromEntries(
    Object.entries(next.data).map(([field, value]) => [field, share(old.data[field], value)!]),
  );
  return { ...next, data };
}

/** The next value, with the objects of the previous value where they are equal. */
export function share(
  previous: JsonValue | undefined,
  next: JsonValue | undefined,
): JsonValue | undefined {
  if (next === undefined || next === null) {
    return next;
  }
  if (equal(previous, next)) {
    return previous;
  }
  if (isBlockList(previous) && isBlockList(next)) {
    const old = byId(previous);
    return next.map((block) => shareBlock(old.get(block.id), block));
  }
  return next;
}

/** The IDs of the types and of their fields. */
export const typeIds = (types: ContentType[]) =>
  types.flatMap((type) => [type.id, ...type.fields.map((field) => field.id)]);

/** The IDs of the types and fields that the blocks of a value name. */
export const blockIds = (value: unknown) =>
  allBlocks(value).flatMap((block) => [block.type, ...Object.keys(block.data)]);

/**
 * A value as the server takes it. A value that the block of the base has, and
 * that the block does not have now, is null: the user removed it. Without a key,
 * the server refuses to remove a stored value, because a client with old types
 * does not know all values.
 */
export function withRemovals(value: Block[], base: unknown): Block[] {
  const old = byId(allBlocks(base));
  const mark = (block: Block): Block => {
    const data: Block["data"] = {};
    for (const [field, inner] of Object.entries(block.data)) {
      data[field] = isBlockList(inner) ? inner.map(mark) : inner;
    }
    const before = old.get(block.id);
    for (const field of before?.type === block.type ? Object.keys(before.data) : []) {
      if (!(field in data)) {
        data[field] = null;
      }
    }
    return { ...block, data };
  };
  return value.map(mark);
}

/**
 * Makes blocks fit the block types. A block of a hidden type has no data. Values
 * of hidden fields are left out. "gone" has the IDs of deleted types and fields:
 * their blocks and values are left out too. Unknown ones stay: they can be new.
 */
export function pruneBlocks(
  blocks: Block[],
  types: ContentType[],
  gone: ReadonlySet<string> = new Set(),
): Block[] {
  let changed = false;
  const next = blocks.flatMap((block) => {
    if (gone.has(block.type)) {
      changed = true;
      return [];
    }
    const type = types.find((item) => item.id === block.type);
    if (!type) {
      return [block];
    }
    let result = block;
    for (const [id, value] of Object.entries(block.data)) {
      const field = type.fields.find((item) => item.id === id);
      if (type.hidden || field?.hidden || gone.has(id)) {
        result = setData(result, id, undefined);
      } else if (isBlockList(value)) {
        const inner = pruneBlocks(value, types, gone);
        if (inner !== value) {
          result = setData(result, id, listValue(inner) ?? undefined);
        }
      }
    }
    changed ||= result !== block;
    return [result];
  });
  return changed ? next : blocks;
}

/** The value of the title field of a block. Empty if there is none. */
export function blockTitle(block: Block, type: ContentType | undefined): string {
  const field = type?.fields.find((item) => !item.hidden && item.name === type.titleField);
  const value = field && block.data[field.id];
  return typeof value === "string" ? value : "";
}

/** The keys "block ID/field ID" of the values that differ between two lists. */
export function changedBlockValues(before: unknown, after: unknown): string[] {
  const old = byId(allBlocks(before));
  return allBlocks(after).flatMap((block) => {
    const previous = old.get(block.id);
    if (!previous || previous === block) {
      return [];
    }
    return Object.keys({ ...previous.data, ...block.data })
      .filter((field) => !equal(previous.data[field], block.data[field]))
      .map((field) => `${block.id}/${field}`);
  });
}

/** Names one value, also a value inside a block. */
export const valueKey = (locale: string, field: string, block?: string, inner?: string) =>
  block ? `${locale}/${field}/${block}/${inner ?? ""}` : `${locale}/${field}`;

/** The field of the entry that has the value of an error. */
export const errorTop = (error: FieldError) =>
  error.blockId ? error.blocksFieldId || error.fieldId : error.fieldId;

export const errorKey = (error: FieldError) =>
  valueKey(error.locale, errorTop(error), error.blockId, error.fieldId);

/**
 * The value to save while the server refuses a value in a block: the old value of
 * the field stays. Without a field, the server refuses the block itself, so a new
 * block is left out.
 */
export function withoutRefused(
  value: Block[],
  base: unknown,
  blockId: string,
  field: string | undefined,
): Block[] {
  const old = findBlock(base, blockId)?.at(-1);
  if (field !== undefined) {
    return updateBlock(value, blockId, (block) => setData(block, field, old?.data[field]));
  }
  if (old) {
    return value;
  }
  const drop = (blocks: Block[]): Block[] =>
    removeBlock(blocks, blockId).map((block) => {
      let result = block;
      for (const [id, inner] of Object.entries(block.data)) {
        if (isBlockList(inner) && findBlock(inner, blockId)) {
          result = setData(result, id, listValue(drop(inner)));
        }
      }
      return result;
    });
  return drop(value);
}

/**
 * Brings two changes of one value together. A blocks value is merged block by
 * block and field by field, on all levels. Two users who change different parts
 * get both changes. If both changed the same part, or one removed a block that
 * the other changed, the result has the part of this user and says "conflict".
 * This file has no React code.
 */
import type { JsonValue } from "@bufbuild/protobuf";
import { asBlocks, type Block, byId, equal, isBlockList, listValue, share } from "./blocks";

export interface Sides {
  /** The server value before. */
  server: JsonValue | undefined;
  /** What the inputs were last equal to. */
  base: JsonValue | undefined;
  mine: JsonValue | undefined;
  /** The server value now. */
  theirs: JsonValue | undefined;
  /**
   * The values of saves whose answer was lost, the oldest first. The server can
   * have them, so they are not changes of the other user.
   */
  lost?: (JsonValue | undefined)[];
  /** The user changed it, also if it is the base again. */
  edited?: boolean;
}

export interface MergedValue {
  value: JsonValue | undefined;
  base: JsonValue | undefined;
  conflict: boolean;
}

export function mergeValue(sides: Sides): MergedValue {
  const { server, base, mine, theirs, lost = [], edited = false } = sides;
  const mineChanged = edited || !equal(base, mine) || lost.some((sent) => !equal(sent, base));
  const theirsChanged = !equal(server, theirs);
  if (!mineChanged) {
    if (!theirsChanged) {
      return { value: mine, base, conflict: false };
    }
    const value = share(mine, theirs);
    return { value, base: value, conflict: false };
  }
  if (!theirsChanged) {
    return { value: mine, base: theirs, conflict: false };
  }
  const values = [server, base, mine, theirs];
  if (values.some(isBlockList) && values.every((v) => v === undefined || isBlockList(v))) {
    const merged = mergeList(
      asBlocks(server),
      asBlocks(base),
      asBlocks(mine),
      asBlocks(theirs),
      lost.map(asBlocks),
    );
    return {
      value: share(mine, listValue(merged.value) ?? undefined),
      base: listValue(merged.base) ?? undefined,
      conflict: merged.conflict,
    };
  }
  return { value: mine, base: theirs, conflict: !equal(mine, theirs) };
}

/** The IDs of the list that are also in the set. */
const order = (blocks: Block[], ids: { has: (id: string) => boolean }) =>
  blocks.filter((block) => ids.has(block.id)).map((block) => block.id);

/** True if the blocks that both lists have are in another order. */
function reordered(a: Block[], b: Block[]): boolean {
  const first = order(a, byId(b));
  const second = order(b, byId(a));
  return first.some((id, i) => id !== second[i]);
}

/** Puts a block after the block that is before it in another list. */
function insertAs(blocks: Block[], block: Block, list: Block[]): Block[] {
  const at = list.findIndex((item) => item.id === block.id);
  for (let i = at - 1; i >= 0; i--) {
    const index = blocks.findIndex((item) => item.id === list[i]!.id);
    if (index >= 0) {
      return blocks.toSpliced(index + 1, 0, block);
    }
  }
  return [block, ...blocks];
}

/**
 * A change of a lost save that the new server value has is a save of this user:
 * it goes into the server value before and into the base.
 */
function absorb(server: Block[], base: Block[], theirs: Block[], lost: Block[][]) {
  const now = byId(theirs);
  for (const sent of lost) {
    const had = byId(base);
    const added = sent.filter((block) => !had.has(block.id) && now.has(block.id));
    const gone = new Set(
      base.filter((b) => !byId(sent).has(b.id) && !now.has(b.id)).map((b) => b.id),
    );
    server = server.filter((block) => !gone.has(block.id));
    base = base.filter((block) => !gone.has(block.id));
    for (const block of added) {
      server = byId(server).has(block.id) ? server : insertAs(server, block, sent);
      base = insertAs(base, block, sent);
    }

    const sentById = byId(sent);
    const arrived = (old: Block, known: Block) => {
      const out = sentById.get(old.id);
      const current = now.get(old.id);
      if (!out || !current) {
        return old;
      }
      let data = old.data;
      for (const field of Object.keys({ ...out.data, ...known.data })) {
        const value = out.data[field];
        if (!equal(value, known.data[field]) && equal(value, current.data[field])) {
          const { [field]: _old, ...rest } = data;
          data = value === undefined ? rest : { ...rest, [field]: value };
        }
      }
      return data === old.data ? old : { ...old, data };
    };
    const known = byId(base);
    server = server.map((block) => arrived(block, known.get(block.id) ?? block));
    base = base.map((block) => arrived(block, block));

    if (!reordered(sent, theirs) && reordered(sent, base)) {
      const sorted = (blocks: Block[]) => {
        const items = byId(blocks);
        const next = order(sent, items).map((id) => items.get(id)!);
        return blocks.map((block) => (sentById.has(block.id) ? next.shift()! : block));
      };
      server = sorted(server);
      base = sorted(base);
    }
  }
  return { server, base };
}

interface MergedBlock {
  value: Block;
  base: Block;
  conflict: boolean;
}

function mergeBlock(
  server: Block | undefined,
  base: Block | undefined,
  mine: Block,
  theirs: Block,
  lost: Block[],
): MergedBlock {
  if (mine.type !== theirs.type) {
    return { value: mine, base: theirs, conflict: true };
  }
  const value: Block["data"] = {};
  const next: Block["data"] = {};
  let conflict = false;
  const fields = Object.keys({ ...server?.data, ...base?.data, ...mine.data, ...theirs.data });
  for (const field of fields) {
    const merged = mergeValue({
      server: server?.data[field],
      base: base?.data[field],
      mine: mine.data[field],
      theirs: theirs.data[field],
      lost: lost.map((block) => block.data[field]),
    });
    conflict ||= merged.conflict;
    if (merged.value !== undefined) {
      value[field] = merged.value;
    }
    if (merged.base !== undefined) {
      next[field] = merged.base;
    }
  }
  return {
    value: { id: mine.id, type: mine.type, data: value },
    base: { id: mine.id, type: mine.type, data: next },
    conflict,
  };
}

/**
 * The order of the result. The order of the side that moved blocks wins. New
 * blocks stay after the block that they follow. New blocks of both sides at one
 * place are in the order of their IDs, so that both users get the same list.
 */
function place(mine: Block[], theirs: Block[], skeleton: string[], ids: ReadonlySet<string>) {
  const anchors = new Set(skeleton);
  const after = new Map<string, string[][]>();
  for (const [side, other] of [
    [mine, byId(theirs)],
    [theirs, byId(mine)],
  ] as const) {
    let anchor = "";
    let run: string[] | undefined;
    for (const { id } of side) {
      if (anchors.has(id)) {
        anchor = id;
        run = undefined;
      } else if (ids.has(id) && !other.has(id)) {
        if (!run) {
          run = [];
          after.set(anchor, [...(after.get(anchor) ?? []), run]);
        }
        run.push(id);
      }
    }
  }
  return ["", ...skeleton].flatMap((anchor) => {
    const runs = (after.get(anchor) ?? []).toSorted((a, b) => (a[0]! < b[0]! ? -1 : 1));
    return anchor ? [anchor, ...runs.flat()] : runs.flat();
  });
}

function mergeList(
  server: Block[],
  base: Block[],
  mine: Block[],
  theirs: Block[],
  lost: Block[][],
) {
  ({ server, base } = absorb(server, base, theirs, lost));
  const [s, b, m, t] = [byId(server), byId(base), byId(mine), byId(theirs)];
  const sent = lost.map(byId);
  const values = new Map<string, Block>();
  const bases = new Map<string, Block>();
  let conflict = false;

  for (const id of new Set([...m.keys(), ...t.keys()])) {
    const [inServer, inBase, inMine, inTheirs] = [s.get(id), b.get(id), m.get(id), t.get(id)];
    const inLost = sent.flatMap((list) => list.get(id) ?? []);
    if (inMine && inTheirs) {
      const merged = mergeBlock(inServer, inBase, inMine, inTheirs, inLost);
      conflict ||= merged.conflict;
      values.set(id, merged.value);
      bases.set(id, merged.base);
    } else if (inMine) {
      if (!inServer || !inBase) {
        values.set(id, inMine);
      } else if (!equal(inBase, inMine) || inLost.some((block) => !equal(block, inBase))) {
        // The other user removed a block that this user changed.
        conflict = true;
        values.set(id, inMine);
      }
    } else if (!inBase) {
      values.set(id, inTheirs!);
    } else if (!inServer || !equal(inServer, inTheirs)) {
      // This user removed a block that the other user changed. It stays removed
      // until the user decides.
      conflict = true;
    }
  }

  const anchors = new Set([...values.keys()].filter((id) => m.has(id) && t.has(id)));
  const only = (blocks: Block[]) => blocks.filter((block) => anchors.has(block.id));
  const mineMoved = [mine, ...lost].some((list) => reordered(only(base), only(list)));
  const theirsMoved = reordered(only(server), only(theirs));
  let skeleton = order(mine, anchors);
  if (reordered(only(mine), only(theirs))) {
    if (mineMoved && theirsMoved) {
      conflict = true;
    } else if (theirsMoved) {
      skeleton = order(theirs, anchors);
    }
  }
  return {
    value: place(mine, theirs, skeleton, new Set(values.keys())).map((id) => values.get(id)!),
    base: theirs.map((block) => bases.get(block.id) ?? block),
    conflict,
  };
}

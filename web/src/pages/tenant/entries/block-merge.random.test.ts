/**
 * Two users change one blocks value at random, on both levels. Each seed gives
 * the same run again. The rules:
 *
 * 1. Without a question, each change of both users is in the result.
 * 2. No two blocks have the same ID.
 * 3. Both users get the same result, and the same answer to "is there a question".
 *
 * Set ENTRY_SEEDS for a longer run.
 */
import { expect, test } from "vitest";
import { mergeValue } from "./block-merge";
import {
  allBlocks,
  asBlocks,
  type Block,
  equal,
  findBlock,
  insertBlock,
  listValue,
  moveBlock,
  removeBlock,
  setData,
  updateBlock,
} from "./blocks";

const seeds = Number(process.env.ENTRY_SEEDS ?? 3000);

/** A small random generator (mulberry32). */
function generator(seed: number) {
  let state = seed;
  const next = () => {
    state = (state + 0x6d2b79f5) | 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  return {
    below: (count: number) => Math.floor(next() * count),
    pick: <T>(items: readonly T[]) => items[Math.floor(next() * items.length)]!,
  };
}

type Random = ReturnType<typeof generator>;

function start(random: Random): Block[] {
  return Array.from({ length: random.below(5) }, (_, i) => {
    const cards = Array.from({ length: random.below(3) }, (_card, j) => ({
      id: `${i}.${j}`,
      type: "card",
      data: { text: "a" },
    }));
    const data: Block["data"] = { title: "a" };
    if (cards.length > 0) {
      data.cards = cards;
    }
    return { id: `${i}`, type: "section", data };
  });
}

/** A change of the list of the value, or of the list inside one block. */
function inList(value: Block[], parent: string, change: (list: Block[]) => Block[]): Block[] {
  if (!parent) {
    return change(value);
  }
  return updateBlock(value, parent, (block) =>
    setData(block, "cards", listValue(change(asBlocks(block.data.cards))) ?? undefined),
  );
}

/** Some changes of one user. New blocks have IDs with the name of the user. */
function edit(random: Random, value: Block[], user: string): Block[] {
  let added = 0;
  for (let step = random.below(4) + 1; step > 0; step--) {
    const parent = value.length > 0 && random.below(2) ? random.pick(value).id : "";
    const list = parent ? asBlocks(findBlock(value, parent)!.at(-1)!.data.cards) : value;
    const action = random.pick(["set", "set", "add", "remove", "move"]);
    const block = list.length > 0 ? random.pick(list) : undefined;
    if (action === "add" || !block) {
      const id = `${user}${++added}`;
      const type = parent ? "card" : "section";
      const data: Block["data"] = parent ? { text: id } : { title: id };
      value = inList(value, parent, (now) =>
        insertBlock(now, random.below(now.length + 1), { id, type, data }),
      );
    } else if (action === "set") {
      const field = parent ? "text" : random.pick(["title", "note"]);
      const text = random.pick(["b", "c", "d"]);
      value = updateBlock(value, block.id, (item) => setData(item, field, text));
    } else if (action === "remove") {
      value = inList(value, parent, (now) => removeBlock(now, block.id));
    } else {
      value = inList(value, parent, (now) => moveBlock(now, block.id, random.below(now.length)));
    }
  }
  return value;
}

const get = (value: unknown, id: string) => findBlock(value, id)?.at(-1);
const scalars = (block: Block | undefined) =>
  Object.entries(block?.data ?? {}).filter(([field]) => field !== "cards");

/** The changes of "side" that the result does not have. */
function missing(base: Block[], side: Block[], result: unknown, conflict: boolean): string[] {
  const found: string[] = [];
  for (const block of allBlocks(side)) {
    const was = get(base, block.id);
    for (const [field, value] of scalars(block)) {
      // With a question, the result has the value of this user.
      if (value !== was?.data[field] && get(result, block.id)?.data[field] !== value) {
        found.push(`the value ${field} of ${block.id}`);
      }
    }
    if (!was && !get(result, block.id)) {
      found.push(`the new block ${block.id}`);
    }
  }
  for (const block of allBlocks(base)) {
    if (!conflict && !get(side, block.id) && get(result, block.id)) {
      found.push(`the removal of ${block.id}`);
    }
  }
  return found;
}

test(`merges the blocks of two users in ${seeds} random runs`, () => {
  let questions = 0;
  for (let seed = 1; seed <= seeds; seed++) {
    const random = generator(seed);
    const base = start(random);
    const a = edit(random, base, "a");
    const b = edit(random, base, "b");
    const value = listValue(base) ?? undefined;
    const merge = (mine: Block[], theirs: Block[]) =>
      mergeValue({
        server: value,
        base: value,
        mine: listValue(mine) ?? undefined,
        theirs: listValue(theirs) ?? undefined,
      });
    const one = merge(a, b);
    const other = merge(b, a);
    const broken: string[] = [];
    if (one.conflict !== other.conflict) {
      broken.push("only one user gets a question");
    }
    for (const result of [one, other]) {
      const all = allBlocks(result.value).map((block) => block.id);
      if (new Set(all).size !== all.length) {
        broken.push("two blocks have the same ID");
      }
    }
    broken.push(...missing(base, a, one.value, one.conflict));
    broken.push(...missing(base, b, other.value, other.conflict));
    if (!one.conflict && !equal(listValue(asBlocks(one.value)), listValue(asBlocks(other.value)))) {
      broken.push("the users get another result");
    }
    if (!one.conflict) {
      broken.push(...missing(base, b, one.value, false));
    }
    expect(broken, `seed ${seed}\n${JSON.stringify({ base, a, b, one, other })}`).toEqual([]);
    questions += one.conflict ? 1 : 0;
  }
  // Both cases are common.
  expect(questions).toBeGreaterThan(seeds / 20);
  expect(questions).toBeLessThan(seeds / 2);
});

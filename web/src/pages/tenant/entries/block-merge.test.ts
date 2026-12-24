import type { JsonValue } from "@bufbuild/protobuf";
import { expect, test } from "vitest";
import { mergeValue } from "./block-merge";
import {
  allBlocks,
  asBlocks,
  type Block,
  copyBlock,
  findBlock,
  insertBlock,
  maxBlockDepth,
  moveBlock,
  removeBlock,
  setData,
  updateBlock,
} from "./blocks";

const block = (id: string, data: Block["data"] = {}, type = "a"): Block => ({ id, type, data });
const card = (id: string, data: Block["data"] = {}) => block(id, data, "b");

const base = [
  block("1", { title: "one", cards: [card("11", { text: "x" })] }),
  block("2", { title: "two" }),
  block("3", { title: "three" }),
];

/** Both saw the base, and the other user saved first. */
const merge = (mine: Block[], theirs: Block[]) => mergeValue({ server: base, base, mine, theirs });

const set = (blocks: Block[], id: string, field: string, value: JsonValue | undefined) =>
  updateBlock(blocks, id, (item) => setData(item, field, value));
const ids = (value: unknown) => allBlocks(value).map((item) => item.id);

test("has one level of blocks inside a block", () => {
  expect(maxBlockDepth).toBe(1);
});

test("copies a block with new IDs on all levels", () => {
  const copy = copyBlock(base[0]!);
  expect(copy.id).not.toBe("1");
  expect(asBlocks(copy.data.cards)[0]!.id).not.toBe("11");
  expect(copy.data.title).toBe("one");
});

/** The fields that a side changed, and that the result does not have. */
const lost = (side: Block[], result: unknown) =>
  allBlocks(side).flatMap(({ id, data }) =>
    Object.entries(data)
      .filter(
        ([field, value]) =>
          field !== "cards" &&
          value !== findBlock(base, id)?.at(-1)?.data[field] &&
          findBlock(asBlocks(result), id)?.at(-1)?.data[field] !== value,
      )
      .map(([field]) => `${id}.${field}`),
  );

test.each([
  ["different blocks", set(base, "1", "title", "mine"), set(base, "2", "title", "theirs")],
  ["different fields", set(base, "2", "title", "mine"), set(base, "2", "text", "theirs")],
  ["an inner block", set(base, "11", "text", "mine"), set(base, "1", "title", "theirs")],
  ["a move and an edit", moveBlock(base, "3", 0), set(base, "3", "title", "theirs")],
  ["two new blocks", insertBlock(base, 1, block("m")), insertBlock(base, 1, block("t"))],
  ["a removal", removeBlock(base, "2"), set(base, "3", "title", "theirs")],
])("takes both changes of %s", (_, mine, theirs) => {
  const one = merge(mine, theirs);
  const other = merge(theirs, mine);
  expect(one.conflict).toBe(false);
  expect(one.value).toEqual(other.value);
  for (const side of [mine, theirs]) {
    expect(lost(side, one.value)).toEqual([]);
  }
});

test("keeps the order of the user who moved, and adds the block of the other", () => {
  const result = merge(moveBlock(base, "3", 0), insertBlock(base, 2, block("t")));
  expect(result.conflict).toBe(false);
  expect(ids(result.value)).toEqual(["3", "1", "11", "2", "t"]);
});

test.each([
  ["both changed one value", set(base, "11", "text", "mine"), set(base, "11", "text", "theirs")],
  ["one removed a changed block", removeBlock(base, "2"), set(base, "2", "title", "theirs")],
  ["the other removed it", set(base, "2", "title", "mine"), removeBlock(base, "2")],
  ["a removed inner block", set(base, "11", "text", "mine"), removeBlock(base, "1")],
  ["two orders", moveBlock(base, "3", 0), moveBlock(base, "1", 2)],
])("asks if %s", (_, mine, theirs) => {
  expect(merge(mine, theirs).conflict).toBe(true);
  expect(merge(theirs, mine).conflict).toBe(true);
});

test("asks about a value that is not blocks", () => {
  expect(mergeValue({ server: "a", base: "a", mine: "b", theirs: "c" }).conflict).toBe(true);
});

test("does not take a lost save as a change of the other user", () => {
  const sent = set(base, "2", "title", "sent");
  const mine = set(sent, "2", "title", "typed after");
  const result = mergeValue({ server: base, base, mine, theirs: sent, lost: [sent] });
  expect(result).toMatchObject({ conflict: false, value: mine });
});

test("keeps the objects of blocks that do not change", () => {
  const theirs = structuredClone(set(base, "2", "title", "theirs"));
  const result = mergeValue({ server: base, base, mine: base, theirs });
  expect(asBlocks(result.value)[0]).toBe(base[0]);
  expect(asBlocks(result.value)[2]).toBe(base[2]);
});

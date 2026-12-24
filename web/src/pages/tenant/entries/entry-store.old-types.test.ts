/**
 * Clients with old types and old entries: a value that no user removed is never
 * lost. The server of these tests has the rules of the contract.
 */
import { Code, ConnectError } from "@connectrpc/connect";
import { expect, test } from "vitest";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { blockServer, typesOf } from "@/test/block-server";
import { entryError } from "@/test/entries";
import {
  asBlocks,
  type Block,
  findBlock,
  listValue,
  removeBlock,
  setData,
  updateBlock,
} from "./blocks";
import { createEntryStore, type EntryApi, type EntryStore } from "./entry-store";

const section = (id: string, data: Block["data"] = {}): Block => ({ id, type: "section", data });
const card = (id: string, data: Block["data"] = {}): Block => ({ id, type: "card", data });

const start = () => [
  section("1", { title: "a", cards: [card("c", { text: "t" })] }),
  section("2", { title: "b" }),
];

type Server = ReturnType<typeof blockServer>;

function open(server: Server, more: Partial<EntryApi> = {}, context = server.context()) {
  const api: EntryApi = {
    create: () => Promise.reject(new Error("the entry exists")),
    save: async (_, revision, changes) => server.save(revision, changes),
    get: async () => server.answer(),
    context: async () => server.context(),
    ...more,
  };
  return createEntryStore({ api, context, entry: server.answer() });
}

const set = (store: EntryStore, id: string, field: string, value: string | undefined) =>
  store.updateValue("en", "page", (list) =>
    updateBlock(asBlocks(list), id, (block) => setData(block, field, value)),
  );

const value = (server: Server, id: string, field: string) =>
  findBlock(server.stored(), id)?.at(-1)?.data[field];

const shownIn = (store: EntryStore, id: string, field: string) =>
  findBlock(store.getState().values.locales.en?.page, id)?.at(-1)?.data[field];

test("a value of another user in a field that the form thinks hidden stays", async () => {
  const server = blockServer(start());
  server.hidden.note = true;
  server.hidden.extra = true;
  const mine = open(server);
  server.hidden.note = false;
  server.hidden.extra = false;
  const other = open(server);
  set(other, "1", "note", "note of the other");
  set(other, "c", "extra", "extra of the other");
  await other.flush();

  set(mine, "2", "title", "mine");
  expect(await mine.flush()).toBe(true);
  expect(value(server, "1", "note")).toBe("note of the other");
  expect(value(server, "c", "extra")).toBe("extra of the other");
  expect(value(server, "2", "title")).toBe("mine");
  // It comes into the form.
  expect(shownIn(mine, "1", "note")).toBe("note of the other");
  expect(shownIn(mine, "c", "extra")).toBe("extra of the other");
});

test("removes a value in a block with null", async () => {
  const server = blockServer(start());
  const store = open(server);
  set(store, "1", "title", undefined);
  set(store, "c", "text", undefined);
  expect(await store.flush()).toBe(true);
  expect(value(server, "1", "title")).toBeUndefined();
  expect(value(server, "c", "text")).toBeUndefined();

  // The last block of an inner list.
  store.updateValue("en", "page", (list) =>
    updateBlock(asBlocks(list), "1", (block) => setData(block, "cards", undefined)),
  );
  expect(await store.flush()).toBe(true);
  expect(value(server, "1", "cards")).toBeUndefined();
  // The values of the form have no null.
  expect(JSON.stringify(store.getState().values)).not.toContain("null");
});

test.each(["note", "extra", "card"] as const)(
  "a value that the form loaded while hidden (%s) comes back before a save",
  async (part) => {
    const server = blockServer([
      section("1", { title: "a", note: "n", cards: [card("c", { text: "t", extra: "x" })] }),
      section("2", { title: "b" }),
    ]);
    const before = JSON.stringify(server.stored()[0]);
    server.hidden[part] = true;
    const store = open(server);
    server.hidden[part] = false;
    set(store, "2", "title", "mine");
    expect(await store.flush()).toBe(true);
    expect(JSON.stringify(server.stored()[0])).toBe(before);
    expect(value(server, "2", "title")).toBe("mine");
  },
);

test("the next save is safe if the entry does not load after the types", async () => {
  const server = blockServer([section("1", { title: "a", note: "n" }), section("2")]);
  server.hidden.note = true;
  let fail = true;
  const store = open(server, {
    get: async () => {
      if (fail) {
        throw new ConnectError("lost", Code.Internal);
      }
      return server.answer();
    },
  });
  server.hidden.note = false;
  set(store, "1", "title", "mine");
  expect(await store.flush()).toBe(false);
  // The types of the form are new now, but its entry is old.
  expect(
    store.getState().context.types?.find((type) => type.id === "section")?.fields[1]?.hidden,
  ).toBe(false);
  set(store, "2", "title", "more");
  expect(await store.flush()).toBe(false);
  expect(value(server, "1", "note")).toBe("n");
  fail = false;
  expect(await store.flush()).toBe(true);
  expect(value(server, "1", "note")).toBe("n");
  expect(value(server, "1", "title")).toBe("mine");
  expect(value(server, "2", "title")).toBe("more");
});

test("a lost save does not remove a value that is shown again", async () => {
  const server = blockServer([section("1", { title: "a", note: "n" }), section("2")]);
  let saves = 0;
  const store = open(server, {
    save: async (_, revision, changes) => {
      // The first and the third request do not arrive.
      if (++saves === 1 || saves === 3) {
        throw new ConnectError("lost", Code.DeadlineExceeded);
      }
      return server.save(revision, changes);
    },
  });
  set(store, "1", "title", "mine");
  expect(await store.flush()).toBe(false);
  server.hidden.note = true;
  expect(await store.flush()).toBe(false);
  server.hidden.note = false;
  expect(await store.flush()).toBe(true);
  expect(value(server, "1", "note")).toBe("n");
  expect(value(server, "1", "title")).toBe("mine");
});

test("the removal of a block that another user changed in a shown field asks", async () => {
  const server = blockServer(start());
  server.hidden.note = true;
  const mine = open(server);
  server.hidden.note = false;
  const other = open(server);
  set(other, "1", "note", "note of the other");
  await other.flush();

  mine.updateValue("en", "page", (list) => listValue(removeBlock(asBlocks(list), "1")));
  expect(await mine.flush()).toBe(false);
  expect(mine.getState().conflicts).toHaveLength(1);
  expect(value(server, "1", "note")).toBe("note of the other");
});

test("does not send a refused request again", async () => {
  const server = blockServer(start());
  let saves = 0;
  const store = open(server, {
    save: async () => {
      if (++saves > 10) {
        throw new ConnectError("the test stops", Code.Internal);
      }
      // A problem of a block that did not change: leaving it out changes nothing.
      throw entryError(ErrorReason.ENTRY_INVALID, [
        { fieldId: "cards", blockId: "2", blocksFieldId: "page", locale: "en" },
      ]);
    },
  });
  store.updateValue("en", "page", (list) =>
    updateBlock(asBlocks(list), "1", (block) =>
      setData(block, "cards", [...asBlocks(block.data.cards), card("new")]),
    ),
  );
  expect(await store.flush()).toBe(false);
  expect(store.getState().save).toMatchObject({ kind: "failed", problem: "fields" });
  const sent = saves;
  expect(sent).toBeLessThanOrEqual(2);
  // Without an edit, the next try sends nothing.
  expect(await store.flush()).toBe(false);
  expect(saves).toBe(sent);
});

test.each(["extra", "card"] as const)(
  "saves restored edits after %s was deleted, and says what changed",
  async (gone) => {
    // A block type is only deleted if no entry has a block of it.
    const server = blockServer(gone === "card" ? [section("1"), section("2")] : start());
    const first = open(server);
    first.updateValue("en", "page", (list) =>
      updateBlock(asBlocks(list), "1", (block) =>
        setData(block, "cards", [
          ...asBlocks(block.data.cards),
          card("new", { text: "new card", extra: "x" }),
        ]),
      ),
    );
    first.pause();
    const unsaved = JSON.parse(JSON.stringify(first.unsaved()));
    server.deleted.add(gone);
    const again = open(server);
    expect(again.restore(unsaved)).toBe("schemaChanged");
    expect(await again.flush()).toBe(true);
    expect(again.getState().rejected).toEqual({});
    set(again, "2", "title", "later");
    expect(await again.flush()).toBe(true);
    expect(value(server, "2", "title")).toBe("later");
    expect(value(server, "new", "text")).toBe(gone === "card" ? undefined : "new card");
    again.pause();
  },
);

test("saves after a field of a block type is deleted while the form is open", async () => {
  const server = blockServer(start());
  const store = open(server);
  server.deleted.add("extra");
  set(store, "c", "extra", "x");
  set(store, "c", "text", "mine");
  expect(await store.flush()).toBe(true);
  expect(value(server, "c", "text")).toBe("mine");
});

test("opens edits that were kept without the known types", async () => {
  const server = blockServer(start());
  const first = open(server, {}, typesOf(server.hidden));
  set(first, "2", "title", "mine");
  first.pause();
  const { known: _known, ...unsaved } = JSON.parse(JSON.stringify(first.unsaved()));
  const again = open(server);
  expect(again.restore(unsaved)).toBe("restored");
  expect(await again.flush()).toBe(true);
  expect(value(server, "2", "title")).toBe("mine");
});

test("a copy from another language has no hidden blocks, and says so", () => {
  const server = blockServer(start());
  server.hidden.card = true;
  const told: string[] = [];
  const store = createEntryStore({
    api: {
      create: () => Promise.reject(new Error("the entry exists")),
      save: () => Promise.reject(new Error("no save")),
      get: async () => server.answer(),
      context: async () => server.context(),
    },
    context: server.context(),
    entry: server.answer(),
    notify: (notice) => told.push(notice),
  });
  store.updateValue("en", "page", (list) =>
    updateBlock(asBlocks(list), "1", (block) => setData(block, "cards", [card("hidden")])),
  );

  store.addLocale("sr", "en");

  const copy = asBlocks(store.getState().values.locales.sr?.page);
  expect(copy.map((block) => block.data)).toEqual([{ title: "a" }, { title: "b" }]);
  expect(told).toEqual(["hiddenNotCopied"]);
  store.pause();
});

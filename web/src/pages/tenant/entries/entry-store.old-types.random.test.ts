/**
 * Two users work on the blocks of one entry, each on own blocks, while an admin
 * hides and shows fields and a block type. Forms open with old types and old
 * entries, sessions end, and requests get lost. Each seed gives the same run
 * again. The rule: a value that no user removed is never lost.
 *
 * Set ENTRY_SEEDS for a longer run.
 */
import type { JsonValue } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { blockServer, type Hidden } from "@/test/block-server";
import { generator, lost, settle } from "@/test/random";
import {
  allBlocks,
  asBlocks,
  type Block,
  findBlock,
  listValue,
  removeBlock,
  setData,
  updateBlock,
} from "./blocks";
import { createEntryStore, type EntryApi, type EntryStore } from "./entry-store";
import { getValue } from "./values";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

const seeds = Number(process.env.ENTRY_SEEDS ?? 200);
const steps = 50;

interface User {
  name: string;
  store: EntryStore;
  /** The IDs of the blocks that only this user changes. */
  own: string[];
  /** Each value that the user wrote. */
  written: Set<string>;
  /** The values that the user removed, by "block ID/field". */
  cleared: Set<string>;
  removed: Set<string>;
  /** The last title of each block, by "block ID/field". A title is never hidden. */
  last: Map<string, string | undefined>;
}

/** The values of all blocks, by "block ID/field". */
const valuesOf = (list: Block[]) =>
  new Map(
    allBlocks(list).flatMap((block) =>
      Object.entries(block.data).map(([field, value]): [string, JsonValue] => [
        `${block.id}/${field}`,
        value,
      ]),
    ),
  );

async function run(seed: number) {
  const random = generator(seed);
  const log: string[] = [];
  const broken: string[] = [];
  const server = blockServer(
    ["1", "2", "3", "4"].map((id) => ({
      id,
      type: "section",
      data: {
        title: `title ${id}`,
        note: `note ${id}`,
        cards: [{ id: `c${id}`, type: "card", data: { text: `text ${id}`, extra: `extra ${id}` } }],
      },
    })),
  );
  let faults = true;
  let made = 0;
  const users: User[] = [];
  const sessions = [0, 0];
  /** What a form could have loaded before: the types and the entry. */
  const contexts = [server.context()];
  const answers = [server.answer()];

  const context = () => Promise.resolve(server.context());

  const api = (name: number, session = sessions[name]): EntryApi => ({
    create: () => Promise.reject(new Error("the entry exists")),
    save: async (_id, revision, changes) => {
      const user = users[name]!;
      // A session ends with the answer to the one request of a store.
      if (session !== sessions[name]) {
        throw new ConnectError("sign in", Code.Unauthenticated);
      }
      if (faults && random.chance(0.1)) {
        log.push(`${user.name}: the request is lost`);
        throw lost();
      }
      const before = server.stored();
      const answer = server.save(revision, changes);
      log.push(`${user.name} saved ${JSON.stringify(changes)}`);
      const after = valuesOf(server.stored());
      const ids = new Set(allBlocks(server.stored()).map((block) => block.id));
      for (const block of allBlocks(before)) {
        if (!ids.has(block.id) && !user.removed.has(block.id)) {
          broken.push(`the block ${block.id} is lost in a save of ${user.name}`);
        }
      }
      for (const [key, value] of valuesOf(before)) {
        const [id = "", field = ""] = key.split("/");
        const next = after.get(key);
        if (field === "cards" || !ids.has(id)) {
          continue;
        }
        if (next === undefined && !user.cleared.has(key)) {
          broken.push(`${JSON.stringify(value)} at ${key} is lost in a save of ${user.name}`);
        }
        if (
          next !== undefined &&
          next !== value &&
          !user.written.has(typeof next === "string" ? next : "")
        ) {
          broken.push(`${user.name} saved the old ${JSON.stringify(next)} at ${key}`);
        }
      }
      if (faults && random.chance(0.15)) {
        log.push(`${user.name}: the answer is lost`);
        throw lost();
      }
      return answer;
    },
    get: async () => {
      if (faults && random.chance(0.1)) {
        log.push(`${users[name]!.name}: the entry does not load`);
        throw new ConnectError("lost", Code.Internal);
      }
      return server.answer();
    },
    context: () => {
      if (faults && random.chance(0.1)) {
        log.push(`${users[name]!.name}: the types do not load`);
        return Promise.reject(new ConnectError("lost", Code.Internal));
      }
      return context();
    },
  });

  /** A form with types and an entry of now, or of an earlier time. */
  const open = (
    name: number,
    entry = random.chance(0.6) ? server.answer() : random.pick(answers),
  ) =>
    createEntryStore({
      api: api(name),
      context: random.chance(0.5) ? server.context() : random.pick(contexts),
      entry,
    });

  for (const [index, name] of ["anna", "boris"].entries()) {
    const own = index === 0 ? ["1", "c1", "2", "c2"] : ["3", "c3", "4", "c4"];
    users.push({
      name,
      store: createEntryStore({
        api: api(index),
        context: server.context(),
        entry: server.answer(),
      }),
      own,
      written: new Set(),
      cleared: new Set(),
      removed: new Set(),
      last: new Map(),
    });
  }

  const page = (user: User) => asBlocks(getValue(user.store.getState().values, "en", "page"));
  const change = (user: User, next: (list: Block[]) => Block[]) =>
    user.store.updateValue("en", "page", (value) => listValue(next(asBlocks(value))));

  /** Sets, removes or adds what the form of the user shows. */
  const edit = (user: User) => {
    const id = random.pick(user.own);
    const path = findBlock(page(user), id);
    const found = path?.at(-1);
    const type = user.store.getState().context.types?.find((item) => item.id === found?.type);
    if (!found || !type || type.hidden) {
      return;
    }
    const fields = type.fields.filter((field) => !field.hidden && field.id !== "cards");
    const field = random.pick(fields).id;
    const key = `${id}/${field}`;
    const action = random.pick(["set", "set", "set", "clear", "add", "remove"]);
    if (action === "set") {
      const value = `v${++made}`;
      log.push(`${user.name}: ${key} = ${value}`);
      user.written.add(value);
      if (field === "title") {
        user.last.set(key, value);
      }
      change(user, (list) => updateBlock(list, id, (block) => setData(block, field, value)));
    } else if (action === "clear" && found.data[field] !== undefined) {
      log.push(`${user.name} removes ${key}`);
      user.cleared.add(key);
      if (field === "title") {
        user.last.set(key, undefined);
      }
      change(user, (list) => updateBlock(list, id, (block) => setData(block, field, undefined)));
    } else if (action === "add" && found.type === "section") {
      const cards = user.store.getState().context.types?.find((item) => item.id === "card");
      if (cards?.hidden) {
        return;
      }
      const added = `${user.name}${++made}`;
      log.push(`${user.name} adds the card ${added} to ${id}`);
      user.own.push(added);
      user.written.add(`v${made}`);
      const card = { id: added, type: "card", data: { text: `v${made}` } };
      change(user, (list) =>
        updateBlock(list, id, (block) =>
          setData(block, "cards", [...asBlocks(block.data.cards), card]),
        ),
      );
    } else if (action === "remove" && found.type === "card") {
      log.push(`${user.name} removes the card ${id}`);
      user.removed.add(id);
      user.own = user.own.filter((item) => item !== id);
      const parent = path!.at(-2)!.id;
      change(user, (list) =>
        updateBlock(list, parent, (block) =>
          setData(
            block,
            "cards",
            listValue(removeBlock(asBlocks(block.data.cards), id)) ?? undefined,
          ),
        ),
      );
    }
  };

  /**
   * A question is possible, for example about a value that the user wrote into a
   * field whose value the form did not have. The user keeps the own version.
   */
  const answerQuestions = async (user: User) => {
    if (user.store.getState().conflicts.length > 0) {
      log.push(`${user.name} keeps the own version`);
      await settle(user.store.resolve([]).catch(() => {}));
    }
  };

  for (let step = 0; step < steps && broken.length === 0; step++) {
    const index = random.pick([0, 1]);
    const user = users[index]!;
    const action = random.pick([
      "edit",
      "edit",
      "edit",
      "edit",
      "save",
      "save",
      "toggle",
      "toggle",
      "end",
      "load",
    ]);
    if (action === "edit") {
      edit(user);
    } else if (action === "save") {
      log.push(`${user.name} saves now`);
      await settle(user.store.flush());
    } else if (action === "toggle") {
      const part = random.pick<keyof Hidden>(["note", "extra", "card"]);
      server.hidden[part] = !server.hidden[part];
      log.push(`${part} is ${server.hidden[part] ? "hidden" : "shown"}`);
      contexts.push(server.context());
      answers.push(server.answer());
    } else if (action === "end") {
      log.push(`${user.name}: the session ends`);
      user.store.pause();
      const unsaved = user.store.unsaved();
      sessions[index]!++;
      if (unsaved) {
        // Edits come back on an entry that was loaded again.
        user.store = open(index, server.answer());
        user.store.restore(JSON.parse(JSON.stringify(unsaved)));
      } else {
        user.store = open(index);
      }
    } else {
      log.push(`${user.name} loads again`);
      await settle(user.store.reload().catch(() => {}));
    }
    await answerQuestions(user);
  }

  faults = false;
  server.hidden.note = false;
  server.hidden.extra = false;
  server.hidden.card = false;
  for (const user of users) {
    for (let tries = 0; tries < 8 && user.store.dirty() && broken.length === 0; tries++) {
      await settle(user.store.flush());
      await answerQuestions(user);
      // A block that was new while its type was hidden stays refused.
      for (const { error } of Object.values(user.store.getState().rejected)) {
        log.push(`${user.name} removes the refused block ${error.blockId}`);
        user.removed.add(error.blockId);
        change(user, (list) =>
          list.map((block) => {
            const cards = removeBlock(asBlocks(block.data.cards), error.blockId);
            return setData(block, "cards", listValue(cards) ?? undefined);
          }),
        );
      }
    }
    if (user.store.dirty()) {
      const { save, values, rejected } = user.store.getState();
      broken.push(
        `${user.name} has edits that are never saved: ${JSON.stringify({ save: save.kind, values, rejected: Object.keys(rejected) })}`,
      );
    }
    user.store.pause();
  }

  const saved = valuesOf(server.stored());
  const ids = new Set(allBlocks(server.stored()).map((block) => block.id));
  for (const user of users) {
    for (const [key, value] of user.last) {
      const [id = ""] = key.split("/");
      if (!user.removed.has(id) && saved.get(key) !== value) {
        broken.push(`the server has ${JSON.stringify(saved.get(key))}, not ${value}, at ${key}`);
      }
    }
    for (const id of user.removed) {
      if (ids.has(id)) {
        broken.push(`the server has the block ${id}, which ${user.name} removed`);
      }
    }
  }
  return { broken, log };
}

test(`loses no value with old types in ${seeds} random runs`, { timeout: 600_000 }, async () => {
  for (let seed = 1; seed <= seeds; seed++) {
    const { broken, log } = await run(seed);
    expect(broken, `seed ${seed}\n${log.join("\n")}`).toEqual([]);
    vi.clearAllTimers();
  }
});

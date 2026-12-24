/**
 * Two users work on the blocks of one entry, each on own blocks, with lost
 * requests and answers and ended sessions. Each seed gives the same run again.
 * Both change the same blocks field, so each save meets the other one. The
 * rules: nobody gets a question, and at the end the server has all edits.
 *
 * Set ENTRY_SEEDS for a longer run.
 */
import { create, type JsonValue } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { ContentTypeKind, ContentTypeSchema } from "@/gen/cmsy/v1/schema_pb";
import { entryError, entryOf, locales, savedDraft } from "@/test/entries";
import { generator, lost, settle } from "@/test/random";
import {
  allBlocks,
  asBlocks,
  type Block,
  findBlock,
  insertBlock,
  listValue,
  moveBlock,
  removeBlock,
  setData,
  updateBlock,
} from "./blocks";
import { createEntryStore, type EntryApi, type EntryStore } from "./entry-store";
import { type Draft, getValue, toVersion } from "./values";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

const seeds = Number(process.env.ENTRY_SEEDS ?? 200);
const steps = 40;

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
const card = create(ContentTypeSchema, {
  id: "card",
  name: "card",
  kind: ContentTypeKind.BLOCK,
  fields: [text("text")],
});
const section = create(ContentTypeSchema, {
  id: "section",
  name: "section",
  kind: ContentTypeKind.BLOCK,
  fields: [text("title"), text("note"), blocks("cards", "card")],
});
const type = create(ContentTypeSchema, {
  fields: [{ ...blocks("page", "section"), translated: true }],
});
const context = { type, types: [type, section, card], locales };

interface User {
  name: string;
  store: EntryStore;
  /** The IDs of the blocks that only this user changes. */
  own: string[];
  /** What this user expects of the own blocks, by "block ID/field". */
  values: Map<string, string>;
  removed: Set<string>;
}

async function run(seed: number) {
  const random = generator(seed);
  const log: string[] = [];
  const broken: string[] = [];
  const start = ["1", "2", "3", "4"].map((id) => ({
    id,
    type: "section",
    data: { title: id },
  }));
  let draft: Draft = { shared: {}, locales: { en: { page: start } } };
  let revision = 1n;
  let faults = true;
  let made = 0;
  const users: User[] = [];
  const sessions = [0, 0];

  const current = () => entryOf({ revision, draft: toVersion(draft) });
  const page = (user: User) => asBlocks(getValue(user.store.getState().values, "en", "page"));
  const change = (user: User, next: (list: Block[]) => Block[]) =>
    user.store.updateValue("en", "page", (value) => listValue(next(asBlocks(value))));

  const edit = (index: number) => {
    const user = users[index]!;
    const id = random.pick(user.own.filter((item) => !user.removed.has(item)));
    const found = findBlock(page(user), id)?.at(-1);
    if (!found) {
      broken.push(`${user.name} does not have the block ${id}`);
      return;
    }
    const inner = found.type === "card";
    const value = `v${++made}`;
    // Only one user moves blocks: two orders are a question.
    const action = random.pick([
      "set",
      "set",
      "set",
      "add",
      "remove",
      index === 0 ? "move" : "set",
    ]);
    log.push(`${user.name}: ${action} ${id} ${value}`);
    if (action === "set" || (action === "remove" && ["1", "2", "3", "4"].includes(id))) {
      const field = inner ? "text" : random.pick(["title", "note"]);
      user.values.set(`${id}/${field}`, value);
      change(user, (list) => updateBlock(list, id, (block) => setData(block, field, value)));
    } else if (action === "add") {
      const added = `${user.name}${made}`;
      const isCard = !inner && random.chance(0.5);
      const block = { id: added, type: isCard ? "card" : "section", data: {} };
      user.own.push(added);
      user.values.set(`${added}/${isCard ? "text" : "title"}`, value);
      const filled = setData(block, isCard ? "text" : "title", value);
      if (isCard) {
        change(user, (list) =>
          updateBlock(list, id, (parent) =>
            setData(parent, "cards", [...asBlocks(parent.data.cards), filled]),
          ),
        );
      } else {
        change(user, (list) => insertBlock(list, random.below(list.length + 1), filled));
      }
    } else if (action === "remove") {
      for (const gone of allBlocks([found])) {
        user.removed.add(gone.id);
      }
      change(user, (list) =>
        inner
          ? list.map((block) => {
              const cards = asBlocks(block.data.cards);
              return cards.some((item) => item.id === id)
                ? setData(block, "cards", listValue(removeBlock(cards, id)) ?? undefined)
                : block;
            })
          : removeBlock(list, id),
      );
    } else if (!inner) {
      change(user, (list) => moveBlock(list, id, random.below(list.length)));
    }
  };

  const api = (name: number, session = sessions[name]): EntryApi => ({
    create: () => Promise.reject(new Error("the entry exists")),
    save: async (_id, sentRevision, changes) => {
      // A session ends with the answer to the one request of a store.
      if (session !== sessions[name]) {
        throw new ConnectError("sign in", Code.Unauthenticated);
      }
      if (faults && random.chance(0.1)) {
        log.push(`${users[name]!.name}: the request is lost`);
        throw lost();
      }
      if (sentRevision !== revision) {
        throw entryError(ErrorReason.ENTRY_CHANGED);
      }
      log.push(`${users[name]!.name} saves ${JSON.stringify(changes)}`);
      draft = savedDraft(draft, changes);
      revision++;
      const answer = current();
      if (faults && random.chance(0.2)) {
        edit(name);
      }
      if (faults && random.chance(0.2)) {
        log.push(`${users[name]!.name}: the answer is lost`);
        throw lost();
      }
      return answer;
    },
    get: async () => current(),
    context: async () => context,
  });

  const open = (name: number) =>
    createEntryStore({ api: api(name), context, entry: current(), notify: () => {} });

  for (const [index, name] of ["anna", "boris"].entries()) {
    const own = index === 0 ? ["1", "2"] : ["3", "4"];
    users.push({ name, store: open(index), own, values: new Map(), removed: new Set() });
  }

  const checkQuestions = () => {
    for (const user of users) {
      const { conflicts } = user.store.getState();
      if (conflicts.length > 0) {
        broken.push(`${user.name} got a question: ${JSON.stringify(conflicts)}`);
      }
    }
  };

  for (let step = 0; step < steps && broken.length === 0; step++) {
    const index = random.pick([0, 1]);
    const user = users[index]!;
    const action = random.pick(["edit", "edit", "edit", "save", "save", "end", "load"]);
    if (action === "edit") {
      edit(index);
    } else if (action === "save") {
      log.push(`${user.name} saves now`);
      await settle(user.store.flush());
    } else if (action === "end") {
      log.push(`${user.name}: the session ends`);
      user.store.pause();
      const unsaved = user.store.unsaved();
      sessions[index]!++;
      user.store = open(index);
      if (unsaved) {
        user.store.restore(JSON.parse(JSON.stringify(unsaved)));
      }
    } else {
      log.push(`${user.name} loads again`);
      await settle(user.store.reload().catch(() => {}));
    }
    checkQuestions();
  }

  faults = false;
  for (const user of users) {
    for (let tries = 0; tries < 5 && user.store.dirty() && broken.length === 0; tries++) {
      await settle(user.store.flush());
      checkQuestions();
    }
    if (user.store.dirty()) {
      broken.push(`${user.name} has edits that are never saved`);
    }
    user.store.pause();
  }

  const saved: JsonValue = draft.locales.en?.page ?? null;
  const all = allBlocks(saved).map((block) => block.id);
  if (new Set(all).size !== all.length) {
    broken.push("two blocks have the same ID");
  }
  for (const user of users) {
    for (const [key, value] of user.values) {
      const [id = "", field = ""] = key.split("/");
      if (!user.removed.has(id) && findBlock(saved, id)?.at(-1)?.data[field] !== value) {
        broken.push(`the server does not have ${value} of ${user.name} at ${key}`);
      }
    }
    for (const id of user.removed) {
      if (all.includes(id)) {
        broken.push(`the server has the block ${id}, which ${user.name} removed`);
      }
    }
  }
  return { broken, log };
}

test(`keeps the blocks of two users in ${seeds} random runs`, { timeout: 600_000 }, async () => {
  for (let seed = 1; seed <= seeds; seed++) {
    const { broken, log } = await run(seed);
    expect(broken, `seed ${seed}\n${log.join("\n")}`).toEqual([]);
    vi.clearAllTimers();
  }
});

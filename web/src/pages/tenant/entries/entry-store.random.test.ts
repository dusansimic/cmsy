/**
 * Two users change one entry at random, with lost requests and answers, ended
 * sessions and conflicts. Each seed gives the same run again. Two rules hold:
 *
 * 1. A value of the other user is not replaced without a decision.
 * 2. An edit is not dropped without a message or a decision.
 *
 * A store cannot tell some cases apart, when a save got no answer:
 * - The request never arrived, and the other user then makes the same changes.
 *   The store takes them as its own save. A run stops there.
 * - The request arrived, and the other user then takes back what it did. The
 *   server is as before, and the check allows the next save of the user.
 *
 * Set ENTRY_SEEDS for a longer run.
 */
import { create, type JsonValue } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { ContentTypeSchema } from "@/gen/cmsy/v1/schema_pb";
import { entryError, entryOf, locales } from "@/test/entries";
import { createEntryStore, type EntryApi, type EntryStore, type Notice } from "./entry-store";
import {
  applyChanges,
  changedKeys,
  type Changes,
  type Draft,
  equal,
  fieldKey,
  getValue,
  hasValues,
  toVersion,
} from "./values";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

const seeds = Number(process.env.ENTRY_SEEDS ?? 200);
const steps = 40;

const text = (id: string, translated = false) => ({
  id,
  name: id,
  label: id,
  translated,
  settings: { case: "text" as const, value: {} },
});
const context = {
  type: create(ContentTypeSchema, {
    fields: [text("title", true), text("views"), text("code")],
  }),
  locales,
};
const codes = locales.map((locale) => locale.code);
const fields = [
  { locale: "", field: "views" },
  { locale: "", field: "code" },
  ...codes.map((locale) => ({ locale, field: "title" })),
];

/** An edit that the user made. The key "en/" is the full translation. */
interface Edit {
  /** For a translation: true if the user added it, false if removed it. */
  value: JsonValue | undefined;
  /** The saved value that the user replaces, as far as the user knows. */
  basedOn: JsonValue | undefined;
  /** The server has the value, or had it, so it is not lost. */
  saved: boolean;
}

interface User {
  name: string;
  store: EntryStore;
  edits: Map<string, Edit>;
  notices: (Notice | "restored")[];
  /** The value that the user saved last, by key. */
  own: Map<string, JsonValue | undefined>;
  /** The translations that a save without an answer added or removed. */
  unseen: Set<string>;
  /** The requests that never arrived, with their revision. */
  unsent: { changes: Changes; revision: bigint }[];
  /** The keys that the server saved without an answer. */
  unsure: Set<string>;
}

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
    chance: (part: number) => next() < part,
    pick: <T>(items: readonly T[]) => items[Math.floor(next() * items.length)]!,
  };
}

/** The parts of the key of an edit, for example "sr/title". */
function parts(key: string) {
  const [locale = "", field = ""] = key.split("/");
  return { locale, field };
}

/** The title of a translation. */
const titleOf = (translation: JsonValue | undefined) =>
  typeof translation === "object" && translation !== null && !Array.isArray(translation)
    ? translation.title
    : undefined;

/** The value of an edit in a draft. */
function valueOf(draft: Draft, key: string): JsonValue | undefined {
  const { locale, field } = parts(key);
  return field ? getValue(draft, locale, field) : locale in draft.locales;
}

/** Waits for a request, with the timers of its retries. */
async function settle(request: Promise<unknown>) {
  const state = { done: false };
  const ended = request.finally(() => {
    state.done = true;
  });
  while (!state.done) {
    await vi.advanceTimersByTimeAsync(1000);
  }
  await ended;
}

async function run(seed: number) {
  const random = generator(seed);
  const log: string[] = [];
  const broken: string[] = [];
  let draft: Draft = {
    shared: { views: "a", code: "a" },
    locales: { en: { title: "a" }, sr: { title: "a" } },
  };
  let revision = 1n;
  /** Who changed a value last. */
  const writer = new Map<string, User>();
  let faults = true;
  /** The other user made the changes of a request that never arrived. */
  let coincidence = false;
  let nested = false;
  const users: User[] = [];

  const current = () => entryOf({ revision, draft: toVersion(draft) });

  /** Rule 1, for a save that the server accepts. */
  const check = (user: User, next: Draft) => {
    const mayReplace = (key: string, was: JsonValue | undefined) => {
      const by = writer.get(key);
      const edit = user.edits.get(key);
      return (
        !by ||
        by === user ||
        (edit !== undefined && equal(edit.basedOn, was)) ||
        // The other user wrote the value that this user wrote before.
        (user.own.has(key) && equal(user.own.get(key), was))
      );
    };
    for (const { locale, field } of fields) {
      const key = fieldKey(locale, field);
      const was = getValue(draft, locale, field);
      const is = getValue(next, locale, field);
      const stays = !locale || (locale in draft.locales && locale in next.locales);
      if (stays && !equal(was, is) && !mayReplace(key, was)) {
        broken.push(
          `${user.name} replaced ${key}: ${JSON.stringify(was)} with ${JSON.stringify(is)}`,
        );
      }
    }
    for (const code of codes) {
      const key = fieldKey(code, "");
      const was = draft.locales[code];
      const is = next.locales[code];
      const edit = user.edits.get(key);
      if (was && !is) {
        // The user removes a translation that they saw, and no unseen value.
        const seen = edit?.basedOn;
        const title = writer.get(fieldKey(code, "title"));
        const by = writer.get(key);
        const known = !by || by === user || seen !== undefined;
        if (!known || (title && title !== user && !equal(titleOf(seen), was.title))) {
          broken.push(`${user.name} removed the translation ${code}`);
        }
      }
      if (!was && is) {
        const by = writer.get(key);
        // The case of the taken back change, for a full translation.
        const unseen = user.unseen.has(code);
        if (by && by !== user && !(edit && edit.basedOn === undefined) && !unseen) {
          broken.push(`${user.name} added the removed translation ${code} again`);
        }
      }
    }
  };

  const accept = (user: User, changes: Changes) => {
    const next = applyChanges(draft, changes);
    // The server refuses an entry without a translation.
    if (Object.keys(next.locales).length === 0) {
      broken.push(`${user.name} removed all translations`);
    }
    check(user, next);
    for (const { locale, field } of fields) {
      if (!equal(getValue(draft, locale, field), getValue(next, locale, field))) {
        writer.set(fieldKey(locale, field), user);
        user.own.set(fieldKey(locale, field), getValue(next, locale, field));
      }
    }
    for (const code of codes) {
      // The values of a translation come and go with it.
      if (code in draft.locales !== code in next.locales) {
        writer.set(fieldKey(code, ""), user);
        writer.set(fieldKey(code, "title"), user);
      }
    }
    draft = next;
    revision++;
    coincidence ||= users.some(
      (other) => other !== user && other.unsent.some((sent) => hasValues(draft, sent.changes)),
    );
    // An edit also counts as saved if the other user saved the same value.
    for (const one of users) {
      for (const [key, edit] of one.edits) {
        edit.saved ||= equal(valueOf(draft, key), edit.value);
      }
    }
  };

  /** Keeps what the user wants, and then changes the form. */
  const change = (user: User, key: string, value: JsonValue | undefined, apply: () => void) => {
    const { values, server, conflicts } = user.store.getState();
    const { locale, field } = parts(key);
    const old = user.edits.get(key);
    const known = field ? getValue(server, locale, field) : server.locales[locale];
    // The store can know a value that the user saved without an answer.
    const fromUser = user.own.has(key) && equal(user.own.get(key), known);
    const basedOn = old && !old.saved && !fromUser ? old.basedOn : known;
    const back = equal(value, basedOn) || (value === false && basedOn === undefined);
    if (!user.unsure.has(key) && back) {
      // The user took the change back before the server could get it.
      user.edits.delete(key);
    } else if (!equal(valueOf(values, key), value)) {
      user.edits.set(key, { value, basedOn, saved: false });
    }
    apply();
    const translation = user.edits.get(fieldKey(locale, ""));
    const now = user.store.getState().values.locales[locale];
    if (
      translation?.value === true &&
      !user.unsure.has(fieldKey(locale, "")) &&
      equal(now, translation.basedOn)
    ) {
      // The translation is as before its removal, so nothing changed.
      user.edits.delete(fieldKey(locale, ""));
    }
    // To type the saved value of an open question is a decision.
    const asked = conflicts.some(
      (item) => item.locale === locale && (item.field === field || item.field === ""),
    );
    if (asked && field && equal(value, known)) {
      user.edits.delete(key);
    }
  };

  const edit = (user: User) => {
    const { values } = user.store.getState();
    const { locale, field } = random.pick(fields);
    if (locale && !(locale in values.locales)) {
      return;
    }
    const value = random.pick(["a", "b", "c", "d", "e", "f", null]);
    log.push(`${user.name} sets ${locale}/${field} to ${value}`);
    change(user, fieldKey(locale, field), value ?? undefined, () =>
      user.store.change(locale, field, value),
    );
  };

  const toggle = (user: User) => {
    const { values } = user.store.getState();
    const code = random.pick(codes);
    if (code in values.locales) {
      // The form does not remove the last translation.
      if (Object.keys(values.locales).length > 1) {
        log.push(`${user.name} removes ${code}`);
        user.edits.delete(fieldKey(code, "title"));
        change(user, fieldKey(code, ""), false, () => user.store.removeLocale(code));
      }
      return;
    }
    const from = random.chance(0.5) ? random.pick(Object.keys(values.locales)) : undefined;
    log.push(`${user.name} adds ${code} from ${from}`);
    // The new translation also decides its values.
    const title = from ? values.locales[from]?.title : undefined;
    const basedOn = getValue(user.store.getState().server, code, "title");
    change(user, fieldKey(code, ""), true, () => user.store.addLocale(code, from));
    if (!equal(title, basedOn)) {
      user.edits.set(fieldKey(code, "title"), { value: title, basedOn, saved: false });
    }
  };

  const decide = (user: User) => {
    const theirs = user.store.getState().conflicts.filter(() => random.chance(0.5));
    for (const conflict of user.store.getState().conflicts) {
      const { locale, field } = conflict;
      const key = fieldKey(locale, field);
      const taken = theirs.includes(conflict);
      log.push(
        `${user.name} takes ${taken ? "saved" : "mine"} for ${key} ` +
          `(mine ${JSON.stringify(conflict.mine)}, saved ${JSON.stringify(conflict.theirs)})`,
      );
      if (taken) {
        user.unsure.delete(key);
        user.edits.delete(key);
        if (!field) {
          user.edits.delete(fieldKey(locale, "title"));
        }
      } else if (field) {
        const saved = equal(valueOf(draft, key), conflict.mine);
        user.edits.set(key, { value: conflict.mine, basedOn: conflict.theirs, saved });
      } else {
        const { mine, theirs: other } = conflict;
        // The server can have removed the translation already.
        const gone = mine === undefined && !(locale in draft.locales);
        user.edits.set(key, { value: mine !== undefined, basedOn: other, saved: gone });
        user.edits.delete(fieldKey(locale, "title"));
        if (mine) {
          // An empty field of a translation is no content that can be lost.
          const own = titleOf(mine);
          const saved = own === undefined || equal(draft.locales[locale]?.title, own);
          const title = { value: own, basedOn: titleOf(other), saved };
          user.edits.set(fieldKey(locale, "title"), title);
        }
      }
    }
    return user.store.resolve(theirs);
  };

  /** How many sessions of a user ended. */
  const sessions = [0, 0];

  const api = (name: number, session = sessions[name]): EntryApi => ({
    create: () => Promise.reject(new Error("the entry exists")),
    save: async (_id, sentRevision, changes) => {
      const user = users[name]!;
      if (faults && !nested && random.chance(0.15)) {
        // The other user saves first.
        nested = true;
        log.push(`(${users[1 - name]!.name} saves first)`);
        await users[1 - name]!.store.flush();
        nested = false;
      }
      // A session ends with the answer to the one request of a store, so no
      // request of an ended session arrives later.
      if (session !== sessions[name]) {
        throw new ConnectError("sign in", Code.Unauthenticated);
      }
      const lost = () =>
        new ConnectError("lost", random.pick([Code.Unknown, Code.DeadlineExceeded]));
      if (faults && random.chance(0.1)) {
        log.push(`${user.name}: the request is lost`);
        user.unsent.push({ changes, revision: sentRevision });
        coincidence ||= hasValues(draft, changes);
        throw lost();
      }
      if (sentRevision !== revision) {
        throw entryError(ErrorReason.ENTRY_CHANGED);
      }
      log.push(`${user.name} saves ${JSON.stringify(changes)}`);
      const added = Object.keys(changes.locales).filter((code) => !(code in draft.locales));
      const touched = [...added, ...changes.removed];
      accept(user, changes);
      const answer = current();
      if (faults && random.chance(0.1)) {
        edit(user);
      }
      if (faults && random.chance(0.15)) {
        log.push(`${user.name}: the answer is lost`);
        touched.forEach((code) => user.unseen.add(code));
        changedKeys(changes).forEach((key) => user.unsure.add(key));
        throw lost();
      }
      user.unsure.clear();
      user.unseen.clear();
      return answer;
    },
    get: async () => {
      if (faults && random.chance(0.05)) {
        throw new ConnectError("lost", Code.DeadlineExceeded);
      }
      return current();
    },
    context: async () => context,
  });

  const open = (name: number, notices: User["notices"]) =>
    createEntryStore({
      api: api(name),
      context,
      entry: current(),
      notify: (notice) => notices.push(notice),
    });

  for (const [index, name] of ["anna", "boris"].entries()) {
    const notices: User["notices"] = [];
    const store = open(index, notices);
    users.push({
      name,
      store,
      edits: new Map(),
      notices,
      own: new Map(),
      unsent: [],
      unsure: new Set(),
      unseen: new Set(),
    });
  }

  /** Rule 2: an edit that is not saved is in the form. */
  const checkEdits = () => {
    for (const user of users) {
      const { values, entry } = user.store.getState();
      // The store has the newest version, so it knows about its saves.
      if (entry?.revision === revision) {
        user.unsure.clear();
      }
      for (const key of user.unsure) {
        const { locale, field } = parts(key);
        const { server } = user.store.getState();
        if (field && equal(getValue(server, locale, field), user.own.get(key))) {
          user.unsure.delete(key);
        }
      }
      // A newer version ends the doubt about an older save.
      user.unsent = user.unsent.filter((sent) => sent.revision >= entry!.revision);
      const told = user.notices.includes("languagesRestored");
      for (const [key, made] of user.edits) {
        made.saved ||= equal(valueOf(draft, key), made.value);
        if (!made.saved && !equal(valueOf(values, key), made.value)) {
          if (told && !key.startsWith("/")) {
            user.edits.delete(key);
          } else {
            broken.push(`${user.name} lost the edit ${key}: ${JSON.stringify(made.value)}`);
          }
        }
      }
      user.notices.length = 0;
    }
  };

  const endSession = (index: number) => {
    const user = users[index]!;
    user.store.pause();
    const unsaved = user.store.unsaved();
    log.push(`${user.name}: the session ends`);
    sessions[index]!++;
    user.store = open(index, user.notices);
    if (unsaved) {
      user.notices.push(user.store.restore(JSON.parse(JSON.stringify(unsaved))));
    }
  };

  for (let step = 0; step < steps && broken.length === 0; step++) {
    if (coincidence) {
      break;
    }
    const index = random.pick([0, 1]);
    const user = users[index]!;
    const action = random.pick(["edit", "edit", "edit", "toggle", "save", "save", "end", "load"]);
    if (user.store.getState().conflicts.length > 0 && random.chance(0.3)) {
      await settle(decide(user));
    } else if (action === "edit") {
      edit(user);
    } else if (action === "toggle") {
      toggle(user);
    } else if (action === "save") {
      log.push(`${user.name} saves now`);
      await settle(user.store.flush());
    } else if (action === "end") {
      endSession(index);
    } else {
      log.push(`${user.name} loads again`);
      await settle(user.store.reload().catch(() => {}));
    }
    checkEdits();
  }

  // The network works again, and each user saves and decides all questions.
  faults = false;
  for (const user of coincidence ? [] : users) {
    for (let tries = 0; tries < 5 && user.store.dirty() && broken.length === 0; tries++) {
      await settle(user.store.getState().conflicts.length > 0 ? decide(user) : user.store.flush());
      checkEdits();
    }
    if (user.store.dirty()) {
      broken.push(`${user.name} has edits that are never saved`);
    }
    for (const [key, made] of user.edits) {
      if (!made.saved) {
        broken.push(`${user.name} never saved the edit ${key}`);
      }
    }
    user.store.pause();
  }
  return { broken: coincidence ? [] : broken, log, coincidence };
}

test(`keeps the values of two users in ${seeds} random runs`, { timeout: 600_000 }, async () => {
  let stopped = 0;
  for (let seed = 1; seed <= seeds; seed++) {
    const { broken, log, coincidence } = await run(seed);
    expect(broken, `seed ${seed}\n${log.join("\n")}`).toEqual([]);
    stopped += coincidence ? 1 : 0;
    vi.clearAllTimers();
  }
  // Most runs go to their end.
  expect(stopped).toBeLessThan(seeds / 4);
});

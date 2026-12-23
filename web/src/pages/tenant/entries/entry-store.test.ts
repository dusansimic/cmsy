import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { type Entry, FieldErrorKind } from "@/gen/cmsy/v1/entries_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { AssetKind, AssetSchema } from "@/gen/cmsy/v1/media_pb";
import { ContentTypeSchema } from "@/gen/cmsy/v1/schema_pb";
import { article, type EntryInit, entryError, entryOf, ids, locales } from "@/test/entries";
import { createEntryStore, type EntryApi, type Notice, saveDelayMs } from "./entry-store";
import { applyChanges, type Changes, type Draft, toDraft, toVersion } from "./values";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

const context = { type: article, locales };

/** A server that keeps one entry and checks the revision. */
function server(start: Entry | undefined) {
  let current = start;
  const store = (draft: Draft, revision: bigint, extra: EntryInit = {}) => {
    current = entryOf({ ...extra, revision, draft: toVersion(draft) });
    return current;
  };
  const api = {
    create: vi.fn<EntryApi["create"]>(async (_id, values) => store(values, 1n)),
    save: vi.fn<EntryApi["save"]>(async (_id, revision, changes) => {
      if (revision !== current!.revision) {
        throw entryError(ErrorReason.ENTRY_CHANGED);
      }
      return store(applyChanges(toDraft(current!.draft), changes), revision + 1n);
    }),
    get: vi.fn<EntryApi["get"]>(async () => current!),
    context: vi.fn<EntryApi["context"]>(async () => context),
  };
  /** Another user saves. */
  const other = (changes: Partial<Changes>) =>
    store(
      applyChanges(toDraft(current!.draft), {
        shared: {},
        locales: {},
        removed: [],
        ...changes,
      }),
      current!.revision + 1n,
    );
  return { api, other, current: () => current };
}

/** null is a new entry. */
function open(start: Entry | null = entryOf()) {
  const entry = start ?? undefined;
  const memory = server(entry);
  const notify = vi.fn<(notice: Notice) => void>();
  const store = createEntryStore({ api: memory.api, context, entry, notify });
  return { ...memory, store, notify };
}

const wait = () => vi.advanceTimersByTimeAsync(saveDelayMs);
const sent = (api: ReturnType<typeof server>["api"], call = 0) => api.save.mock.calls[call]![2];

/** The server makes the entry, but the answer of the first request is lost. */
function loseFirstAnswer(memory: ReturnType<typeof server>, after?: () => void) {
  const original = memory.api.create.getMockImplementation()!;
  memory.api.create.mockImplementation(async (id, values) => {
    // The second request gives the entry as it is now.
    if (memory.current()) {
      return memory.current()!;
    }
    await original(id, values);
    after?.();
    throw new ConnectError("lost", Code.Unavailable);
  });
}

describe("automatic save", () => {
  test("sends only the changed values, after a pause", async () => {
    const { store, api } = open();

    store.change("", "views", "8");
    await vi.advanceTimersByTimeAsync(saveDelayMs - 1);
    store.change("", "views", "9");
    await vi.advanceTimersByTimeAsync(saveDelayMs - 1);
    expect(api.save).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);

    expect(api.save).toHaveBeenCalledExactlyOnceWith(ids.entry, 1n, {
      shared: { views: "9" },
      locales: {},
      removed: [],
    });
    expect(store.getState().save.kind).toBe("saved");
    expect(store.dirty()).toBe(false);
  });

  test("runs one request at a time and saves the edits made meanwhile", async () => {
    const { store, api } = open();
    const save = api.save.getMockImplementation()!;
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    api.save.mockImplementationOnce(async (...args) => {
      await gate;
      return save(...args);
    });

    store.change("", "views", "8");
    await wait();
    store.change("", "code", "x");
    await wait();
    expect(api.save).toHaveBeenCalledTimes(1);
    release();
    await vi.advanceTimersByTimeAsync(0);

    expect(api.save).toHaveBeenCalledTimes(2);
    expect(api.save.mock.calls[1]![1]).toBe(2n);
    expect(sent(api, 1).shared).toEqual({ code: "x" });
    expect(store.getState().values.shared).toEqual({ views: "8", code: "x" });
  });

  test("keeps the text of the user if the server writes a value in another form", async () => {
    const { store, api } = open();
    api.save.mockImplementationOnce(async () =>
      entryOf({ revision: 2n, draft: { shared: { views: "7", code: "a" }, locales: [] } }),
    );

    store.change("", "views", "007");
    store.change("", "code", "a ");
    await wait();
    await wait();

    expect(store.getState().values.shared).toEqual({ views: "007", code: "a " });
    expect(api.save).toHaveBeenCalledTimes(1);
  });

  test("creates a new entry with the first save and then saves changes", async () => {
    const { store, api } = open(null);

    await store.flush();
    expect(api.create).not.toHaveBeenCalled();
    store.change("en", "title", "Rye bread");
    await wait();

    expect(api.create).toHaveBeenCalledExactlyOnceWith(expect.any(String), {
      shared: {},
      locales: { en: { title: "Rye bread", slug: "rye-bread" } },
    });
    store.change("", "views", "1");
    await wait();
    expect(sent(api).shared).toEqual({ views: "1" });
  });

  test("sends the same ID again if the answer of the creation is lost", async () => {
    const memory = open(null);
    const { store, api } = memory;
    loseFirstAnswer(memory);

    store.change("", "code", "a");
    await wait();
    // The user types on while the store tries again.
    store.change("", "views", "5");
    await wait();
    await wait();

    expect(api.create).toHaveBeenCalledTimes(2);
    expect(api.create.mock.calls[1]![0]).toBe(api.create.mock.calls[0]![0]);
    // The server gives the entry as it made it, so the newer value is saved.
    expect(api.save).toHaveBeenCalledExactlyOnceWith(ids.entry, 1n, {
      shared: { views: "5" },
      locales: {},
      removed: [],
    });
    expect(store.getState().values.shared).toEqual({ code: "a", views: "5" });
    expect(store.dirty()).toBe(false);
  });

  test("compares all values if somebody saved the entry whose answer was lost", async () => {
    const memory = open(null);
    const { store, api, other } = memory;
    loseFirstAnswer(memory, () => other({ shared: { code: "theirs" } }));

    store.change("", "code", "mine");
    store.change("", "views", "5");
    await wait();
    await vi.advanceTimersByTimeAsync(1000);

    expect(store.getState().conflicts).toEqual([
      { locale: "", field: "code", mine: "mine", theirs: "theirs" },
    ]);
    expect(store.getState().values.shared).toMatchObject({ code: "mine", views: "5" });
    expect(api.save).not.toHaveBeenCalled();
  });

  test("keeps the ID of a new entry with the edits that are not saved", async () => {
    const first = open(null);
    first.api.create.mockRejectedValue(new ConnectError("offline", Code.Unauthenticated));
    first.store.change("", "code", "a");
    await wait();
    const unsaved = JSON.parse(JSON.stringify(first.store.unsaved()));

    const { store, api } = open(null);
    store.restore(unsaved);
    await wait();

    expect(api.create.mock.calls[0]![0]).toBe(first.api.create.mock.calls[0]![0]);
  });

  test("does not send a refused value again, but saves the others", async () => {
    const { store, api } = open();
    api.save.mockRejectedValueOnce(
      entryError(ErrorReason.ENTRY_INVALID, [{ fieldId: "views", kind: FieldErrorKind.INVALID }]),
    );

    store.change("", "views", "many");
    store.change("", "code", "x");
    await wait();

    expect(sent(api, 1).shared).toEqual({ code: "x" });
    const state = store.getState();
    expect(state.save).toMatchObject({ kind: "failed", problem: "fields" });
    expect(state.rejected["/views"]?.error.kind).toBe(FieldErrorKind.INVALID);
    expect(state.values.shared.views).toBe("many");
    expect(store.dirty()).toBe(true);

    store.change("", "views", "3");
    await wait();
    expect(sent(api, 2).shared).toEqual({ views: "3" });
    expect(store.getState().rejected).toEqual({});
    expect(store.dirty()).toBe(false);
  });

  test("creates an entry without the refused value", async () => {
    const { store, api } = open(null);
    api.create.mockRejectedValueOnce(
      entryError(ErrorReason.ENTRY_INVALID, [{ fieldId: "views", kind: FieldErrorKind.INVALID }]),
    );

    store.change("", "views", "many");
    store.change("", "code", "x");
    await wait();

    expect(api.create.mock.calls[1]![1].shared).toEqual({ code: "x" });
    expect(store.getState().values.shared.views).toBe("many");
  });

  test.each([ErrorReason.TENANT_BUSY, ErrorReason.SERVER_BUSY])(
    "tries again if the server is busy (%s)",
    async (reason) => {
      const { store, api } = open();
      api.save.mockRejectedValueOnce(entryError(reason));

      store.change("", "views", "8");
      await wait();
      await vi.advanceTimersByTimeAsync(1000);

      expect(api.save).toHaveBeenCalledTimes(2);
      expect(store.getState().save.kind).toBe("saved");
    },
  );

  test("keeps the edits after network errors, and saves them on the next try", async () => {
    const { store, api } = open();
    const save = api.save.getMockImplementation()!;
    api.save.mockRejectedValue(new ConnectError("offline", Code.Unavailable));

    store.change("", "views", "8");
    await wait();
    await vi.advanceTimersByTimeAsync(10_000);

    expect(api.save).toHaveBeenCalledTimes(4);
    expect(store.getState().save).toMatchObject({ kind: "failed", problem: "error" });
    expect(store.getState().values.shared.views).toBe("8");

    api.save.mockImplementation(save);
    await expect(store.flush()).resolves.toBe(true);
    expect(store.dirty()).toBe(false);
  });

  test("says that the entry is gone", async () => {
    const { store, api } = open();
    api.save.mockRejectedValueOnce(new ConnectError("no entry", Code.NotFound));

    store.change("", "views", "8");
    await wait();

    expect(store.getState().save).toMatchObject({ kind: "failed", problem: "gone" });
    expect(store.getState().values.shared.views).toBe("8");
  });
});

describe("two users", () => {
  test("merges without a question if they changed other values", async () => {
    const { store, api, other, notify, current } = open();
    other({ shared: { code: "theirs" } });

    store.change("", "views", "8");
    await wait();

    expect(store.getState().conflicts).toEqual([]);
    expect(sent(api, 1)).toMatchObject({ shared: { views: "8" } });
    expect(toDraft(current()!.draft).shared).toEqual({ views: "8", code: "theirs" });
    expect(store.getState().values.shared).toEqual({ views: "8", code: "theirs" });
    expect(store.getState().versions).toEqual({ "/code": 1 });
    expect(notify).toHaveBeenCalledExactlyOnceWith("merged");
  });

  test("stops the save on a conflict and saves the choice", async () => {
    const { store, api, other, current } = open();
    other({ shared: { views: "100", code: "theirs" } });

    store.change("", "views", "8");
    await wait();

    expect(store.getState().conflicts).toEqual([
      { locale: "", field: "views", mine: "8", theirs: "100" },
    ]);
    store.change("en", "title", "New");
    await wait();
    expect(api.save).toHaveBeenCalledTimes(1);
    await expect(store.flush()).resolves.toBe(false);

    await store.resolve([]);

    expect(toDraft(current()!.draft).shared).toEqual({ views: "8", code: "theirs" });
    expect(toDraft(current()!.draft).locales.en?.title).toBe("New");
    expect(store.dirty()).toBe(false);
  });

  test("takes the saved version if the user wants it", async () => {
    const { store, api, other } = open();
    other({ shared: { views: "100" } });
    store.change("", "views", "8");
    await wait();

    await store.resolve(store.getState().conflicts);

    expect(store.getState().values.shared.views).toBe("100");
    expect(api.save).toHaveBeenCalledTimes(1);
    expect(store.dirty()).toBe(false);
  });

  test("does not ask after the answer of an own save was lost", async () => {
    const { store, api, notify } = open();
    const save = api.save.getMockImplementation()!;
    api.save.mockImplementationOnce(async (...args) => {
      await save(...args);
      throw new ConnectError("offline", Code.Unavailable);
    });

    store.change("", "views", "8");
    await wait();
    await vi.advanceTimersByTimeAsync(1000);

    expect(store.getState().conflicts).toEqual([]);
    expect(store.getState().save.kind).toBe("saved");
    expect(notify).not.toHaveBeenCalled();
  });
});

test("loads a changed type and keeps the edits of the fields that stay", async () => {
  const { store, api, notify } = open();
  const type = create(ContentTypeSchema, {
    ...article,
    fields: article.fields.filter((field) => field.id !== "views"),
  });
  api.context.mockResolvedValue({ type, locales });
  api.save.mockRejectedValueOnce(entryError(ErrorReason.SCHEMA_CHANGED));

  store.change("", "views", "8");
  store.change("", "code", "x");
  await wait();

  expect(sent(api, 1).shared).toEqual({ code: "x" });
  expect(store.getState().context.type.fields).toHaveLength(3);
  expect(store.getState().values.shared).toEqual({ code: "x" });
  expect(notify).toHaveBeenCalledWith("schemaChanged");
});

describe("slugs", () => {
  test("follow the source until the user edits them", () => {
    const { store } = open(null);
    const slug = () => store.getState().values.locales.en?.slug;

    store.change("en", "title", "Rye bread");
    expect(slug()).toBe("rye-bread");
    store.change("en", "slug", "bread");
    store.change("en", "title", "Wheat bread");
    expect(slug()).toBe("bread");

    store.remakeSlug("en", "slug");
    expect(slug()).toBe("wheat-bread");
    store.change("en", "title", "Corn bread");
    expect(slug()).toBe("corn-bread");
  });

  test("do not change after the first publishing", () => {
    const { store } = open(entryOf({ firstPublishedAt: { seconds: 1n } }));

    store.change("en", "title", "Wheat bread");

    expect(store.getState().values.locales.en?.slug).toBe("rye-bread");
  });
});

describe("languages", () => {
  test("adds an empty translation and a copy", async () => {
    const { store, api } = open();

    store.addLocale("sr", "en");
    await wait();

    expect(sent(api).locales).toEqual({ sr: { title: "Rye bread", slug: "rye-bread" } });
    store.removeLocale("sr");
    await wait();
    expect(sent(api, 1)).toEqual({ shared: {}, locales: {}, removed: ["sr"] });
    store.addLocale("sr");
    await wait();
    expect(sent(api, 2).locales).toEqual({ sr: {} });
  });

  test("brings back a removed translation that is published now", async () => {
    const { store, api, notify } = open();
    store.addLocale("sr");
    await wait();
    api.save.mockRejectedValueOnce(entryError(ErrorReason.LOCALE_PUBLISHED));

    store.removeLocale("sr");
    await wait();

    expect(store.getState().values.locales.sr).toEqual({});
    expect(notify).toHaveBeenCalledWith("localePublished");
  });
});

describe("actions", () => {
  test("save before the action", async () => {
    const { store, api } = open();
    const action = vi.fn<(entry: Entry) => Promise<Entry>>(async (entry) => entry);
    store.change("", "views", "8");

    await expect(store.act(action)).resolves.toBe("done");

    expect(api.save).toHaveBeenCalledTimes(1);
    expect(action.mock.calls[0]![0].revision).toBe(2n);
  });

  test("do not run if the edits are not saved", async () => {
    const { store, api } = open();
    api.save.mockRejectedValue(new ConnectError("no", Code.PermissionDenied));
    const action = vi.fn<(entry: Entry) => Promise<Entry>>(async (entry) => entry);
    store.change("", "views", "8");

    await expect(store.act(action)).resolves.toBe("unsaved");
    expect(action).not.toHaveBeenCalled();
  });
});

test("tells a writer that the ready mark is gone", async () => {
  const { store, notify } = open(entryOf({ ready: true }));

  store.change("", "views", "8");
  await wait();

  expect(notify).toHaveBeenCalledExactlyOnceWith("markRemoved");
});

test("brings kept edits back on top of the new version", async () => {
  const first = open();
  first.store.change("", "views", "8");
  const unsaved = JSON.parse(JSON.stringify(first.store.unsaved()));
  first.store.pause();
  const later = entryOf({
    revision: 4n,
    draft: { shared: { views: "7", code: "theirs" }, locales: [] },
  });
  const { store, api } = open(later);

  store.restore(unsaved);

  expect(store.getState().values.shared).toEqual({ views: "8", code: "theirs" });
  expect(store.getState().conflicts).toEqual([]);
  await wait();
  expect(api.save.mock.calls[0]![1]).toBe(4n);
});

/** This user typed "mine" where another one saved "theirs". */
async function conflicted() {
  const memory = open();
  memory.other({ shared: { code: "theirs" } });
  memory.store.change("", "code", "mine");
  await wait();
  expect(memory.store.getState().conflicts).toHaveLength(1);
  return memory;
}
const savedShared = (memory: ReturnType<typeof server>) => toDraft(memory.current()!.draft).shared;
const keptForLater = (store: ReturnType<typeof open>["store"]) =>
  JSON.parse(JSON.stringify(store.unsaved()));

describe("an open conflict", () => {
  test("stays through a new version, with the newest saved value", async () => {
    const memory = await conflicted();
    const { store, other } = memory;

    other({ shared: { views: "99" } });
    await store.reload();
    await store.flush();
    other({ shared: { code: "newer" } });
    await store.reload();

    expect(store.getState().conflicts).toEqual([
      { locale: "", field: "code", mine: "mine", theirs: "newer" },
    ]);
    await expect(store.flush()).resolves.toBe(false);
    await expect(store.act(async (entry) => entry)).resolves.toBe("unsaved");
    expect(savedShared(memory).code).toBe("newer");

    await store.resolve([]);
    expect(savedShared(memory)).toEqual({ views: "99", code: "mine" });
  });

  test("stays after the session ended", async () => {
    const memory = await conflicted();
    const unsaved = keptForLater(memory.store);

    const store = createEntryStore({ api: memory.api, context, entry: memory.current() });
    store.restore(unsaved);
    await wait();
    await store.flush();

    expect(store.getState().conflicts).toEqual([
      { locale: "", field: "code", mine: "mine", theirs: "theirs" },
    ]);
    expect(savedShared(memory).code).toBe("theirs");
  });

  test("ends if both values are equal", async () => {
    const memory = await conflicted();

    memory.store.change("", "code", "theirs");

    expect(memory.store.getState().conflicts).toEqual([]);
    await wait();
    expect(memory.store.dirty()).toBe(false);
  });

  test("shows the newest value of the user, and saves only the decision", async () => {
    const memory = await conflicted();
    const { store, api } = memory;

    store.change("", "code", "mine, longer");

    expect(store.getState().conflicts[0]).toMatchObject({ mine: "mine, longer" });
    await wait();
    expect(api.save).toHaveBeenCalledTimes(1);
    await store.resolve([]);
    expect(sent(api, 1).shared).toEqual({ code: "mine, longer" });
  });

  test("asks about the whole translation if the user removes it", async () => {
    const memory = open();
    const { store, api, other } = memory;
    store.addLocale("sr");
    await wait();
    other({ locales: { sr: { title: "their title" } } });
    store.change("sr", "title", "my title");
    await wait();
    const saves = api.save.mock.calls.length;

    store.removeLocale("sr");
    await wait();

    expect(store.getState().conflicts).toEqual([
      { locale: "sr", field: "", mine: undefined, theirs: { title: "their title" } },
    ]);
    expect(api.save).toHaveBeenCalledTimes(saves);
    await store.resolve(store.getState().conflicts);
    expect(toDraft(memory.current()!.draft).locales.sr).toEqual({ title: "their title" });
    expect(store.getState().values.locales.sr).toEqual({ title: "their title" });
  });

  test("stays if the field is translated now", async () => {
    const memory = await conflicted();
    const unsaved = keptForLater(memory.store);
    const type = create(ContentTypeSchema, {
      ...article,
      fields: article.fields.map((field) =>
        field.id === "code" ? { ...field, translated: true } : field,
      ),
    });
    memory.other({ shared: { code: null }, locales: { en: { code: "theirs" } } });

    const store = createEntryStore({
      api: memory.api,
      context: { type, locales },
      entry: memory.current(),
    });
    store.restore(unsaved);
    await wait();

    expect(store.getState().conflicts).toEqual([
      { locale: "en", field: "code", mine: "mine", theirs: "theirs" },
    ]);
    expect(toDraft(memory.current()!.draft).locales.en?.code).toBe("theirs");
  });
});

/** The server does the next save, but the answer does not arrive. */
function loseAnswer(api: ReturnType<typeof server>["api"]) {
  const save = api.save.getMockImplementation()!;
  api.save.mockImplementationOnce(async (...args) => {
    await save(...args);
    throw new ConnectError("Failed to fetch", Code.Unknown);
  });
}
/** Long enough for each new try. */
const afterTries = () => vi.advanceTimersByTimeAsync(10_000);

describe("a lost answer", () => {
  test("is no conflict with the own value", async () => {
    const { store, api, notify, current } = open();
    loseAnswer(api);

    store.change("", "code", "abc");
    await wait();
    store.change("", "code", "abcd");
    await afterTries();

    expect(store.getState().conflicts).toEqual([]);
    expect(toDraft(current()!.draft).shared.code).toBe("abcd");
    expect(notify).not.toHaveBeenCalled();
  });

  test("is no conflict after the session ended", async () => {
    const memory = open();
    const { api, current } = memory;
    const save = api.save.getMockImplementation()!;
    api.save.mockImplementationOnce(async (...args) => {
      await save(...args);
      // Nothing more arrives, so the user leaves.
      api.save.mockRejectedValue(new ConnectError("sign in", Code.Unauthenticated));
      throw new ConnectError("Failed to fetch", Code.Unknown);
    });
    memory.store.change("", "code", "abc");
    await wait();
    memory.store.change("", "code", "abcd");
    await afterTries();
    const unsaved = JSON.parse(JSON.stringify(memory.store.unsaved()));
    api.save.mockImplementation(save);

    const store = createEntryStore({ api, context, entry: current() });
    store.restore(unsaved);
    await afterTries();

    expect(store.getState().conflicts).toEqual([]);
    expect(toDraft(current()!.draft).shared.code).toBe("abcd");
  });

  test("does not hide that the user took the value back", async () => {
    const { store, api, current } = open();
    api.save.mockRejectedValue(new ConnectError("Failed to fetch", Code.Unknown));
    api.save.mockImplementationOnce(async (_id, revision, changes) => {
      const next = applyChanges(toDraft(current()!.draft), changes);
      api.get.mockResolvedValue(entryOf({ revision: revision + 1n, draft: toVersion(next) }));
      throw new ConnectError("Failed to fetch", Code.Unknown);
    });
    store.change("", "code", "abc");
    await wait();
    await afterTries();

    store.change("", "code", "");
    store.change("", "code", null);
    expect(store.dirty()).toBe(true);
    await afterTries();

    expect(api.save).toHaveBeenLastCalledWith(ids.entry, 2n, {
      shared: { code: null },
      locales: {},
      removed: [],
    });
  });
});

describe("a value that the user took back after a lost answer", () => {
  test("is a question if another user changed the entry in the meantime", async () => {
    const { store, api, other, current } = open();
    const save = api.save.getMockImplementation()!;
    api.save.mockImplementationOnce(async (...args) => {
      await save(...args);
      other({ shared: { code: "theirs" } });
      throw new ConnectError("Failed to fetch", Code.Unknown);
    });

    store.change("", "views", "8");
    store.change("", "code", "mine");
    await wait();
    store.change("", "views", "7");
    await vi.advanceTimersByTimeAsync(10_000);

    expect(store.getState().conflicts).toEqual([
      { locale: "", field: "views", mine: "7", theirs: "8" },
      { locale: "", field: "code", mine: "mine", theirs: "theirs" },
    ]);
    expect(toDraft(current()!.draft).shared).toEqual({ views: "8", code: "theirs" });
  });

  test("is a question for a translation that the user added again", async () => {
    const { store, api, other } = open(
      entryOf({ draft: { shared: {}, locales: [{ locale: "en" }, { locale: "sr" }] } }),
    );
    const save = api.save.getMockImplementation()!;
    api.save.mockImplementationOnce(async (...args) => {
      await save(...args);
      other({ shared: { code: "theirs" } });
      throw new ConnectError("Failed to fetch", Code.Unknown);
    });

    store.removeLocale("sr");
    store.change("", "code", "mine");
    await wait();
    store.addLocale("sr");
    await vi.advanceTimersByTimeAsync(10_000);

    expect(store.getState().conflicts).toEqual([
      { locale: "", field: "code", mine: "mine", theirs: "theirs" },
      { locale: "sr", field: "", mine: {}, theirs: undefined },
    ]);
  });
});

test("puts a translation back if two users removed all of them", async () => {
  const { store, other, notify, current } = open(
    entryOf({
      draft: {
        shared: {},
        locales: [
          { locale: "en", values: { title: "E" } },
          { locale: "sr", values: { title: "S" } },
        ],
      },
    }),
  );
  other({ removed: ["sr"] });

  store.removeLocale("en");
  await wait();

  expect(store.getState().values.locales).toEqual({ en: { title: "E" } });
  expect(store.getState().conflicts).toEqual([]);
  expect(store.dirty()).toBe(false);
  expect(toDraft(current()!.draft).locales).toEqual({ en: { title: "E" } });
  expect(notify).toHaveBeenLastCalledWith("languagesRestored");
});

test("stops the slug when the entry is published", async () => {
  const { store } = open();

  await store.act(async () => entryOf({ firstPublishedAt: { seconds: 1n } }));
  store.change("en", "title", "Wheat bread");

  expect(store.getState().values.locales.en?.slug).toBe("rye-bread");
});

const publishAction = () => vi.fn<(entry: Entry) => Promise<Entry>>(async (entry) => entry);

describe("changes of another user before an action", () => {
  test("stop the action once", async () => {
    const { store, other } = open();
    const publish = publishAction();
    other({ shared: { code: "theirs" } });
    store.change("", "views", "8");

    await expect(store.act(publish)).resolves.toBe("changed");
    expect(publish).not.toHaveBeenCalled();

    await expect(store.act(publish)).resolves.toBe("done");
  });

  test("are seen if the save ran when the user left the field", async () => {
    const { store, other } = open();
    other({ shared: { code: "theirs" } });
    store.change("", "views", "8");

    store.leaveField();
    await vi.advanceTimersByTimeAsync(0);
    await store.flush();

    expect(store.unseen()).toBe(true);
    expect(store.unseen()).toBe(false);
  });

  test("are known if the user was in the form after them", async () => {
    const { store, other } = open();
    other({ shared: { code: "theirs" } });
    store.change("", "views", "8");
    await wait();

    store.leaveField();

    expect(store.unseen()).toBe(false);
  });
});

/** The context after a change of the field "cover". */
const gallery = (kinds: AssetKind[], fields = true) => ({
  type: create(ContentTypeSchema, {
    id: article.id,
    name: "article",
    fields: fields
      ? [{ id: "cover", name: "cover", settings: { case: "media", value: { kinds } } }]
      : [],
  }),
  locales,
});

describe("uploads of a media field", () => {
  const picture = create(AssetSchema, { id: "asset-1", kind: AssetKind.IMAGE });
  test.each([
    { name: "kind limit", next: gallery([AssetKind.VIDEO]), reason: "kind" },
    { name: "field removed", next: gallery([], false), reason: "changed" },
  ])("does not take the file after a change: $name", async ({ next, reason }) => {
    const memory = server(entryOf());
    const before = gallery([]);
    const store = createEntryStore({ api: memory.api, context: before, entry: entryOf() });
    store.expectUploads("", "cover", [{ id: 7, name: "a.jpg" }]);
    memory.api.context.mockResolvedValue(next);
    memory.api.save.mockRejectedValueOnce(entryError(ErrorReason.SCHEMA_CHANGED));
    store.change("", "cover", "old");
    await wait();

    store.takeUpload(7, picture);

    expect(store.getState().notTaken).toEqual([{ id: 7, name: "a.jpg", reason }]);
    expect(store.getState().uploads).toEqual([]);
  });
});

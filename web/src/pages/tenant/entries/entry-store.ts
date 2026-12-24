/**
 * The state of one open entry: the server version, the edits of the user and the
 * automatic save. This file has no React code.
 *
 * One request runs at a time. A save sends only the changed values. A value of
 * another user is never replaced, and an edit of this user is never dropped,
 * without a message or a decision of the user.
 */
import type { JsonValue } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { createStore } from "zustand/vanilla";
import { errorDetail, isNotFound } from "@/api/errors";
import {
  type Entry,
  type EntrySummary,
  type FieldError,
  FieldErrorKind,
} from "@/gen/cmsy/v1/entries_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import type { Locale } from "@/gen/cmsy/v1/locales_pb";
import { type Asset, AssetKind } from "@/gen/cmsy/v1/media_pb";
import type { ContentType } from "@/gen/cmsy/v1/schema_pb";
import { uuidv7 } from "@/lib/uuid";
import { accepts } from "../media/asset-kinds";
import {
  allBlocks,
  asBlocks,
  blockIds,
  changedBlockValues,
  copyable,
  errorKey,
  errorTop,
  findBlock,
  hidesValues,
  isBlockList,
  isObject,
  listValue,
  pruneBlocks,
  setData,
  typeIds,
  updateBlock,
  valueKey,
  withoutRefused,
} from "./blocks";
import {
  followingSlugs,
  isTranslatedType,
  makeSlug,
  slugPairs,
  sourceLocale,
  visibleFields,
} from "./model";
import {
  applyChanges,
  blockLists,
  changedKeys,
  type Changes,
  type Conflict,
  diff,
  type Draft,
  emptyDraft,
  equal,
  fieldKey,
  forServer,
  getValue,
  hasChanges,
  hasValues,
  merge,
  openConflicts,
  pruneChanges,
  pruneDraft,
  setValue,
  takeTheirs,
  toDraft,
  without,
} from "./values";

export const saveDelayMs = 1500;
const retries = 3;
const lostLimit = 20;

export interface EntryContext {
  type: ContentType;
  /** The visible languages, the default first. */
  locales: Locale[];
  /** All content types, for the block types of blocks fields. */
  types?: ContentType[];
}

export interface EntryApi {
  /** With an ID that is used already, gives that entry and changes nothing. */
  create: (id: string, values: Draft) => Promise<Entry>;
  save: (id: string, revision: bigint, changes: Changes) => Promise<Entry>;
  /** Without an ID, gives the entry of a single type. */
  get: (id: string | undefined) => Promise<Entry>;
  /** The type and the languages now. Undefined if the type is gone. */
  context: () => Promise<EntryContext | undefined>;
}

export type SaveState =
  | { kind: "idle" | "edited" | "saving" }
  | { kind: "saved"; at: Date }
  /** "fields" means that some values have an error. */
  | { kind: "failed"; problem: "fields" | "gone" | "error"; error?: unknown };

export type Notice =
  | "merged"
  | "schemaChanged"
  | "markRemoved"
  | "localePublished"
  | "languagesRestored"
  | "hiddenNotCopied";

/** A value that the server refused. It is not sent again until it changes. */
export interface Rejected {
  error: FieldError;
  value: JsonValue | undefined;
}

/** An upload that a media field waits for. */
export interface FieldUpload {
  /** The ID in the list of uploads. */
  id: number;
  locale: string;
  fieldId: string;
  name: string;
  /** The value of a field with one file when the upload started. */
  before: JsonValue | undefined;
  /** For a field of a block: the block, and the field of its block type. */
  block?: string;
  inner?: string;
}

/** A field inside a block. */
export interface Inner {
  block: string;
  field: string;
}

/** Puts an uploaded picture into the text of an editor that is open. */
export type InsertPicture = (asset: Asset, upload: number) => void;

/**
 * An uploaded file that stays only in the library. "kind" means that the field
 * does not accept it, "changed" that the field or the language changed.
 */
export interface NotTaken {
  id: number;
  name: string;
  reason: "kind" | "changed";
}

/**
 * The result of an action: done, not done because edits are not saved, or not
 * done because changes of another user came into the form.
 */
export type Acted = "done" | "unsaved" | "changed";

/** The edits that stay if the page closes before a save. */
export interface Unsaved {
  values: Draft;
  base: Draft;
  server: Draft;
  conflicts: Conflict[];
  /** The values of saves whose answer was lost. */
  lost: Changes[];
  /** The ID of a new entry, so that it is not made two times. */
  createId?: string;
  /**
   * The IDs of the types and fields that the form knew, to tell which of them
   * were deleted since. Edits that were kept before do not have it.
   */
  known?: string[];
}

export interface EntryState {
  context: EntryContext;
  /** Undefined until the first save. */
  entry: Entry | undefined;
  server: Draft;
  base: Draft;
  values: Draft;
  rejected: Record<string, Rejected>;
  conflicts: Conflict[];
  save: SaveState;
  /** The linked entries, by ID. */
  related: Record<string, EntrySummary>;
  /** The assets of the values, by ID. */
  assets: Record<string, Asset>;
  /** Goes up when a value is replaced, so that its input starts again. */
  versions: Record<string, number>;
  uploads: FieldUpload[];
  notTaken: NotTaken[];
}

interface Options {
  api: EntryApi;
  context: EntryContext;
  entry: Entry | undefined;
  notify?: (notice: Notice) => void;
}

const defaultLocale = (context: EntryContext) => context.locales[0]?.code ?? "";

const fieldsOf = (context: EntryContext) => visibleFields(context.type);

const shape = (context: EntryContext) => ({
  fields: context.type.fields,
  types: context.types,
  defaultLocale: defaultLocale(context),
  locales: context.locales.map((locale) => locale.code),
});

/** The known types and fields that the context does not have. */
function goneIds(known: string[], context: EntryContext): Set<string> {
  if (!context.types) {
    return new Set();
  }
  const now = new Set(typeIds(context.types));
  return new Set(known.filter((id) => !now.has(id)));
}

/** Names the blocks of a draft and their values. */
const blockPlaces = (draft: Draft) =>
  blockLists(draft).flatMap((list) =>
    allBlocks(list).flatMap((block) => [
      block.id,
      ...Object.keys(block.data).map((field) => `${block.id}/${field}`),
    ]),
  );

/**
 * What a refused value is now. An error shows, and its value is not sent, only
 * while this stays the same.
 */
export function errorValue(values: Draft, error: FieldError): JsonValue | undefined {
  const value = getValue(values, error.locale, errorTop(error));
  if (!error.blockId) {
    return value;
  }
  const block = findBlock(value, error.blockId)?.at(-1);
  return block ? [block.type, block.data[error.fieldId] ?? null] : [];
}

/** True if the server refuses the block, not one of its values. */
export function isBlockError(error: FieldError, types: ContentType[], values: Draft): boolean {
  const value = getValue(values, error.locale, errorTop(error));
  const block = findBlock(value, error.blockId)?.at(-1);
  const type = types.find((item) => item.id === block?.type);
  return (
    error.kind === FieldErrorKind.BLOCK_TYPE ||
    !type?.fields.some((field) => field.id === error.fieldId)
  );
}

/** The key of the value that an upload is for. */
const uploadKey = (item: Pick<FieldUpload, "locale" | "fieldId" | "block" | "inner">) =>
  valueKey(item.locale, item.fieldId, item.block, item.inner);

/** The request can have reached the server, although no answer arrived. */
const unanswered = new Set([Code.Unknown, Code.Unavailable, Code.DeadlineExceeded, Code.Canceled]);

/**
 * Keeps the values of a save without an answer. The first ones stay: the server
 * most likely did one of them.
 */
function keepLost(lost: Changes[], changes: Changes) {
  if (JSON.stringify(lost.at(-1)) !== JSON.stringify(changes)) {
    lost.push(changes);
  }
  if (lost.length > lostLimit) {
    lost.splice(lostLimit / 2, 1);
  }
}

const byId = <T extends { id: string }>(items: T[]) =>
  Object.fromEntries(items.map((item) => [item.id, item]));

const bump = (versions: Record<string, number>, keys: string[]) => {
  const next = { ...versions };
  for (const key of keys) {
    next[key] = (next[key] ?? 0) + 1;
  }
  return next;
};

/**
 * The inputs of the replaced values start again. In a blocks value, only the
 * inputs of the values that differ.
 */
function replacedVersions(
  versions: Record<string, number>,
  keys: string[],
  before: Draft,
  after: Draft,
) {
  const inner = keys.flatMap((key) => {
    const [locale = "", field = ""] = key.split("/");
    return changedBlockValues(getValue(before, locale, field), getValue(after, locale, field)).map(
      (value) => `${key}/${value}`,
    );
  });
  return bump(versions, [...keys, ...inner]);
}

/** The server is there, but it cannot do the request now. */
function isBusy(error: unknown): boolean {
  const reason = errorDetail(error)?.reason;
  if (reason === ErrorReason.TENANT_BUSY || reason === ErrorReason.SERVER_BUSY) {
    return true;
  }
  const { code } = ConnectError.from(error);
  return reason === undefined && (code === Code.Unavailable || code === Code.Unknown);
}

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

export function createEntryStore({ api, context, entry, notify = () => {} }: Options) {
  const initial = (): Pick<EntryState, "server" | "base" | "values"> => {
    if (entry) {
      const server = pruneDraft(toDraft(entry.draft), shape(context));
      return { server, base: server, values: server };
    }
    // A new entry of a translated type starts in the default language.
    const base: Draft = isTranslatedType(context.type)
      ? { shared: {}, locales: { [defaultLocale(context)]: {} } }
      : emptyDraft();
    return { server: emptyDraft(), base, values: base };
  };

  const store = createStore<EntryState>()(() => ({
    context,
    entry,
    ...initial(),
    rejected: {},
    conflicts: [],
    save: { kind: "idle" },
    related: byId(entry?.related ?? []),
    assets: byId(entry?.relatedAssets ?? []),
    versions: {},
    uploads: [],
    notTaken: [],
  }));
  const get = store.getState;
  const set = store.setState;

  let following = followingSlugs(
    context.type,
    get().values,
    defaultLocale(context),
    entry?.firstPublishedAt !== undefined,
  );
  // One ID for each new form. Each try to create the entry sends it.
  let createId = entry ? "" : uuidv7();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let queue: Promise<unknown> = Promise.resolve();
  let lost: Changes[] = [];
  // The last request that the server refused. It gets the same answer again.
  let refusedRequest = "";
  const editors = new Map<string, InsertPicture>();
  // How often changes of another user came into the form, and how often that
  // had happened when the user last saw the form.
  let merges = 0;
  let seen = 0;
  let told: Notice | undefined;

  const tell = (notice: Notice) => {
    told = notice;
    notify(notice);
  };

  /** Runs one task with requests after the other. */
  const exclusive = <T>(task: () => Promise<T>): Promise<T> => {
    const result = queue.then(task);
    queue = result.catch(() => {});
    return result;
  };

  const stopTimer = () => {
    clearTimeout(timer);
    timer = undefined;
  };

  const schedule = () => {
    stopTimer();
    timer = setTimeout(() => {
      timer = undefined;
      void exclusive(() => run(false));
    }, saveDelayMs);
  };

  const dirty = () => {
    const { base, values, conflicts } = get();
    // With a lost answer, the server can have values that the user took back.
    return conflicts.length > 0 || lost.length > 0 || hasChanges(diff(base, values));
  };

  /** The refused values that did not change. */
  const refused = () => {
    const { rejected, values } = get();
    return Object.entries(rejected).filter(([, { error, value }]) =>
      equal(value, errorValue(values, error)),
    );
  };

  /**
   * The keys of the refused fields. A refused value in a block does not hold the
   * other blocks of its field, see "sendable".
   */
  const held = () =>
    new Set(
      refused()
        .filter(([, { error }]) => !error.blockId)
        .map(([key]) => key),
    );

  /** The changes without the refused values. */
  const sendable = (): Changes => {
    const { base, values, context: now } = get();
    const changes = without(diff(base, values), held(), base);
    for (const [, { error }] of refused()) {
      const { locale, blockId, fieldId } = error;
      const top = errorTop(error);
      const given = locale ? changes.locales[locale] : changes.shared;
      if (!blockId || !given || !(top in given)) {
        continue;
      }
      const field = isBlockError(error, now.types ?? [], values) ? undefined : fieldId;
      const old = getValue(base, locale, top);
      const next = listValue(withoutRefused(asBlocks(given[top]), old, blockId, field));
      const { [top]: _value, ...rest } = given;
      const kept = equal(old, next ?? undefined) ? rest : { ...rest, [top]: next };
      if (!locale) {
        changes.shared = kept;
      } else if (Object.keys(kept).length > 0 || !(locale in base.locales)) {
        changes.locales = { ...changes.locales, [locale]: kept };
      } else {
        const { [locale]: _empty, ...locales } = changes.locales;
        changes.locales = locales;
      }
    }
    return changes;
  };

  const edited = (values: Draft) => {
    const { save, conflicts, server, context: now } = get();
    refusedRequest = "";
    set({
      values,
      conflicts: openConflicts(conflicts, values, server, fieldsOf(now)),
      save: save.kind === "failed" ? save : { kind: "edited" },
    });
    schedule();
  };

  /**
   * An entry keeps one translation. If none is left, for example because two
   * users removed different ones, the saved ones come back into the form.
   */
  const keepLanguage = (values: Draft, base: Draft, server: Draft) => {
    const codes = Object.keys(server.locales);
    if (Object.keys(values.locales).length > 0 || codes.length === 0) {
      return undefined;
    }
    tell("languagesRestored");
    return {
      values: { ...values, locales: server.locales },
      base: { ...base, locales: server.locales },
      keys: codes.map((code) => fieldKey(code, "")),
    };
  };

  /** Takes a new version of the entry from the server, and keeps the edits. */
  const receive = (next: Entry) => {
    const state = get();
    // An older answer can arrive late.
    if (state.entry && next.id === state.entry.id && next.revision < state.entry.revision) {
      return;
    }
    const theirs = pruneDraft(toDraft(next.draft), shape(state.context));
    let { server, base } = state;
    let touched: Set<string> | undefined;
    let unknown: Changes[] = [];
    if (hasChanges(diff(server, theirs))) {
      // A save whose answer was lost can be in the new version. Its values are
      // then not the values of somebody else.
      const applied = lost.findLast((changes) => hasValues(theirs, changes));
      if (applied) {
        server = applyChanges(server, applied);
        base = applyChanges(base, applied);
      } else {
        // The user can have taken a sent value back. It is still an edit.
        touched = new Set(lost.flatMap(changedKeys));
        unknown = lost;
      }
      lost = [];
    }
    const merged = merge({
      server,
      base,
      mine: state.values,
      theirs,
      edited: touched,
      lost: unknown,
    });
    const kept = keepLanguage(merged.values, merged.base, theirs);
    const values = kept?.values ?? merged.values;
    const replaced = [...merged.replaced, ...(kept?.keys ?? [])];
    for (const key of replaced) {
      following.delete(key);
    }
    if (replaced.length > 0) {
      merges++;
    }
    // An open conflict stays until the user decides.
    const conflicts = openConflicts(
      [...state.conflicts, ...merged.conflicts],
      values,
      theirs,
      fieldsOf(state.context),
    );
    set({
      entry: next,
      server: theirs,
      base: kept?.base ?? merged.base,
      values,
      conflicts,
      versions: replacedVersions(state.versions, replaced, state.values, values),
      related: { ...state.related, ...byId(next.related) },
      assets: { ...state.assets, ...byId(next.relatedAssets) },
    });
    if (conflicts.length === 0 && merged.replaced.length > 0 && !kept) {
      tell("merged");
    }
  };

  const saved = (next: Entry, sent: Draft, changes: Changes) => {
    lost = [];
    const state = get();
    const server = pruneDraft(toDraft(next.draft), shape(state.context));
    // What the server changed itself, apart from the values that were sent.
    const other = without(diff(state.server, server), new Set(changedKeys(changes)), sent);
    for (const code of Object.keys(changes.locales)) {
      if (!(code in state.base.locales)) {
        delete other.locales[code];
      }
    }
    other.removed = [];
    const merged = merge({
      server: sent,
      base: sent,
      mine: state.values,
      theirs: applyChanges(sent, other),
    });
    set({
      entry: next,
      server,
      base: merged.base,
      values: merged.values,
      versions: replacedVersions(state.versions, merged.replaced, state.values, merged.values),
      related: { ...state.related, ...byId(next.related) },
      assets: { ...state.assets, ...byId(next.relatedAssets) },
      save: hasChanges(diff(merged.base, merged.values))
        ? { kind: "edited" }
        : { kind: "saved", at: new Date() },
    });
    if (state.entry?.ready && !next.ready) {
      tell("markRemoved");
    }
  };

  /**
   * The first answer about a new entry. It can be older than the form: the
   * server made the entry for a request whose answer was lost, and gives it as
   * it is.
   */
  const created = (next: Entry) => {
    if (next.revision > 1n) {
      // Somebody saved it in the meantime, so all values are compared.
      set({ server: emptyDraft(), base: emptyDraft() });
      receive(next);
      return;
    }
    lost = [];
    const state = get();
    const server = pruneDraft(toDraft(next.draft), shape(state.context));
    set({
      entry: next,
      server,
      // What the server does not have is saved next.
      base: server,
      related: { ...state.related, ...byId(next.related) },
      assets: { ...state.assets, ...byId(next.relatedAssets) },
      save: hasChanges(diff(server, state.values))
        ? { kind: "edited" }
        : { kind: "saved", at: new Date() },
    });
  };

  /** Keeps the errors. Gives true if a value that was sent got one. */
  const reject = (errors: FieldError[], sent: Draft, changes: Changes) => {
    const rejected = { ...get().rejected };
    let found = false;
    for (const error of errors) {
      const values = error.locale ? changes.locales[error.locale] : changes.shared;
      if (values && errorTop(error) in values) {
        found = true;
      }
      rejected[errorKey(error)] = { error, value: errorValue(sent, error) };
    }
    set({ rejected });
    return found;
  };

  /** Loads the type again. Gives false if the type is gone. */
  const reloadSchema = async () => {
    const next = await api.context();
    if (!next) {
      return false;
    }
    const state = get();
    // The new types are current, so all that they do not have is deleted.
    const gone = goneIds(
      [
        ...typeIds(state.context.types ?? []),
        ...[state.values, state.base, state.server].flatMap(blockLists).flatMap(blockIds),
      ],
      next,
    );
    refusedRequest = "";
    const fit = (draft: Draft) => pruneDraft(draft, { ...shape(next), gone });
    const server = fit(state.server);
    let values = fit(state.values);
    let base = fit(state.base);
    lost = lost.map((changes) => pruneChanges(changes, { ...shape(next), gone }));
    // For example, the language of the only translation in the form is hidden.
    const kept = keepLanguage(values, base, server);
    if (kept) {
      ({ values, base } = kept);
    } else if (isTranslatedType(next.type) && Object.keys(values.locales).length === 0) {
      values.locales = { [defaultLocale(next)]: {} };
      base.locales = state.entry ? base.locales : { [defaultLocale(next)]: {} };
    }
    const conflicts = openConflicts(state.conflicts, values, server, fieldsOf(next));
    set({ context: next, values, base, server, conflicts, rejected: {} });
    following = followingSlugs(
      next.type,
      values,
      defaultLocale(next),
      state.entry?.firstPublishedAt !== undefined,
    );
    if (state.entry) {
      receive(await api.get(state.entry.id));
    }
    if (!kept) {
      tell("schemaChanged");
    }
    return true;
  };

  /**
   * Takes an answer with changes of other users. An answer has no hidden values.
   * If it has a value that the types of the form hide, the types are old: they
   * are loaded first, so that the value is not left out. Gives false if the type
   * is gone.
   */
  const take = async (next: Entry) => {
    const { entry: current, context: now } = get();
    const old = blockLists(toDraft(next.draft)).some(
      (list) => pruneBlocks(list, now.types ?? []) !== list,
    );
    if (current && old) {
      return reloadSchema();
    }
    receive(next);
    return true;
  };

  const fail = (problem: "fields" | "gone" | "error", error?: unknown) => {
    set({ save: { kind: "failed", problem, error } });
    return false;
  };

  const restoreLocales = (codes: string[], base: Draft) => {
    const { values, versions } = get();
    const locales = { ...values.locales };
    for (const code of codes) {
      locales[code] = base.locales[code]!;
    }
    set({
      values: { ...values, locales },
      versions: bump(
        versions,
        codes.map((code) => fieldKey(code, "")),
      ),
    });
  };

  /**
   * Saves until nothing is left. Gives true if all edits are saved. A run of the
   * timer stops if the user types again, because the next timer saves that.
   */
  const run = async (all: boolean): Promise<boolean> => {
    let busy = 0;
    let changed = 0;
    for (;;) {
      const state = get();
      if (state.conflicts.length > 0) {
        set({ save: { kind: "edited" } });
        return false;
      }
      const changes = sendable();
      // After a lost answer, the server can have values that the user took back.
      const unsure = !hasChanges(changes) && lost.length > 0;
      if (!hasChanges(changes) && !unsure) {
        if (dirty()) {
          return fail("fields");
        }
        if (state.save.kind !== "idle" && state.save.kind !== "saved") {
          set({ save: state.entry ? { kind: "saved", at: new Date() } : { kind: "idle" } });
        }
        return true;
      }
      const sent = applyChanges(state.base, changes);
      const request = JSON.stringify([String(state.entry?.revision), changes]);
      if (!unsure && request === refusedRequest) {
        return fail("fields");
      }
      set({ save: { kind: "saving" } });
      try {
        if (!state.entry) {
          created(await api.create(createId, sent));
        } else if (unsure) {
          receive(await api.get(state.entry.id));
          lost = [];
        } else {
          const given = forServer(changes, state.base);
          saved(await api.save(state.entry.id, state.entry.revision, given), sent, changes);
        }
        busy = 0;
      } catch (error) {
        const detail = errorDetail(error);
        if (!detail && !unsure && unanswered.has(ConnectError.from(error).code)) {
          keepLost(lost, state.entry ? changes : diff(emptyDraft(), sent));
        }
        try {
          const reason = detail?.reason;
          if (reason === ErrorReason.ENTRY_CHANGED || reason === ErrorReason.ENTRY_EXISTS) {
            if (changed++ >= retries) {
              return fail("error", error);
            }
            if (!(await take(await api.get(state.entry?.id)))) {
              return fail("gone");
            }
          } else if (reason === ErrorReason.ENTRY_INVALID) {
            if (!reject(detail!.fieldErrors, sent, changes)) {
              return fail("error", error);
            }
            refusedRequest = request;
          } else if (reason === ErrorReason.SCHEMA_CHANGED) {
            if (changed++ >= retries) {
              return fail("error", error);
            }
            if (!(await reloadSchema())) {
              return fail("gone");
            }
          } else if (reason === ErrorReason.LOCALE_PUBLISHED) {
            // Somebody published a language that the user removed.
            restoreLocales(changes.removed, state.base);
            tell("localePublished");
            if (!state.entry || changed++ >= retries) {
              return fail("error", error);
            }
            receive(await api.get(state.entry.id));
          } else if (isBusy(error) && busy < retries) {
            await wait(1000 * 2 ** busy++);
          } else {
            return isNotFound(error) ? fail("gone") : fail("error", error);
          }
        } catch (next) {
          // The request to load the new version failed.
          return isNotFound(next) ? fail("gone") : fail("error", next);
        }
      }
      if (!all && timer !== undefined) {
        return true;
      }
    }
  };

  const flush = () => {
    stopTimer();
    return exclusive(() => run(true));
  };

  const change = (locale: string, field: string, value: JsonValue | null) => {
    const state = get();
    let values = setValue(state.values, locale, field, value);
    const key = fieldKey(locale, field);
    following.delete(key);
    const main = defaultLocale(state.context);
    // After the first publishing, the website has the address.
    const published = state.entry?.firstPublishedAt !== undefined;
    for (const { slug, source } of slugPairs(state.context.type)) {
      if (published || source.id !== field) {
        continue;
      }
      for (const target of slug.translated ? Object.keys(values.locales) : [""]) {
        if (
          sourceLocale(slug, source, target, main) === locale &&
          following.has(fieldKey(target, slug.id))
        ) {
          values = setValue(values, target, slug.id, makeSlug(value ?? undefined) || null);
        }
      }
    }
    if (key in state.rejected) {
      const { [key]: _old, ...rejected } = state.rejected;
      set({ rejected });
    }
    edited(values);
  };

  /** Changes a value with a function of the value of now. */
  const updateValue = (
    locale: string,
    field: string,
    next: (value: JsonValue | undefined) => JsonValue | null,
  ) => {
    const { values } = get();
    if (locale && !(locale in values.locales)) {
      return;
    }
    const before = getValue(values, locale, field);
    const after = next(before);
    if (!equal(before, after ?? undefined)) {
      change(locale, field, after);
    }
  };

  const dropUpload = (id: number) =>
    set({ uploads: get().uploads.filter((upload) => upload.id !== id) });

  /**
   * The field of the value of a key, and the value. Undefined if the field, its
   * block or its language is gone.
   */
  const target = (locale: string, fieldId: string, block?: string, inner?: string) => {
    const state = get();
    let field = fieldsOf(state.context).find((item) => item.id === fieldId);
    const languageGone =
      locale !== "" &&
      (!(locale in state.values.locales) ||
        !state.context.locales.some((item) => item.code === locale));
    if (!field || field.translated !== (locale !== "") || languageGone) {
      return undefined;
    }
    let value = getValue(state.values, locale, fieldId);
    if (block !== undefined) {
      const found = findBlock(value, block)?.at(-1);
      const type = state.context.types?.find((item) => item.id === found?.type && !item.hidden);
      field = type?.fields.find((item) => item.id === inner && !item.hidden);
      value = field && found!.data[field.id];
    }
    return field && { field, value };
  };

  /** Puts the file of an upload into its field, if the field still takes it. */
  const takeUpload = (id: number, asset: Asset) => {
    const upload = get().uploads.find((item) => item.id === id);
    if (!upload) {
      return;
    }
    dropUpload(id);
    const { locale, fieldId, block, inner, before, name } = upload;
    const refuse = (reason: NotTaken["reason"]) =>
      set({ notTaken: [...get().notTaken, { id, name, reason }] });
    const write = (value: JsonValue) => {
      set({ assets: { ...get().assets, [asset.id]: asset } });
      if (block === undefined) {
        change(locale, fieldId, value);
        return;
      }
      updateValue(locale, fieldId, (list) =>
        updateBlock(asBlocks(list), block, (item) => setData(item, inner!, value)),
      );
    };

    const found = target(locale, fieldId, block, inner);
    const settings = found?.field.settings;
    if (settings?.case === "richText") {
      if (asset.kind !== AssetKind.IMAGE) {
        refuse("kind");
        return;
      }
      const editor = editors.get(valueKey(locale, fieldId, block, inner));
      if (editor) {
        set({ assets: { ...get().assets, [asset.id]: asset } });
        editor(asset, id);
        return;
      }
      const doc = isObject(found!.value) ? found!.value : { type: "doc" };
      const content = Array.isArray(doc.content) ? doc.content : [];
      const picture = { type: "image", attrs: { asset: asset.id } };
      write({ ...doc, content: [...content, picture] });
      return;
    }
    if (settings?.case !== "media") {
      refuse("changed");
      return;
    }
    const { multiple, kinds } = settings.value;
    if (!accepts(kinds, asset.kind)) {
      refuse("kind");
      return;
    }
    const value = found!.value;
    // Another file that the user or somebody else chose stays.
    if (!multiple && !equal(value, before)) {
      refuse("changed");
      return;
    }
    const list = Array.isArray(value) ? value.filter((item) => item !== asset.id) : [];
    write(multiple ? [...list, asset.id] : asset.id);
  };

  const unseen = () => {
    const result = merges !== seen;
    seen = merges;
    return result;
  };

  return {
    subscribe: store.subscribe,
    getState: get,
    getInitialState: store.getInitialState,
    dirty,
    flush,
    receive,
    change,
    updateValue,

    /** An open editor takes the pictures of its uploads itself. */
    registerEditor(key: string, insert: InsertPicture) {
      editors.set(key, insert);
      return () => {
        if (editors.get(key) === insert) {
          editors.delete(key);
        }
      };
    },

    /** Makes the slug from its source again, and lets it follow. */
    remakeSlug(locale: string, field: string) {
      const state = get();
      const pair = slugPairs(state.context.type).find(({ slug }) => slug.id === field);
      if (!pair) {
        return;
      }
      const from = getValue(
        state.values,
        sourceLocale(pair.slug, pair.source, locale, defaultLocale(state.context)),
        pair.source.id,
      );
      change(locale, field, makeSlug(from) || null);
      following.add(fieldKey(locale, field));
    },

    /** Adds a translation, empty or as a copy of another one. */
    addLocale(code: string, from?: string) {
      const { values, context: now, entry: current } = get();
      const source = from ? (values.locales[from] ?? {}) : {};
      const types = now.types ?? [];
      const copy = Object.fromEntries(
        Object.entries(source).flatMap(([field, value]) => {
          const kept = isBlockList(value) ? listValue(copyable(value, types)) : value;
          return kept === null ? [] : [[field, kept]];
        }),
      );
      const hidden = Object.values(source).some((value) =>
        allBlocks(value).some((block) => hidesValues(block, types)),
      );
      if (hidden) {
        tell("hiddenNotCopied");
      }
      const next = { ...values, locales: { ...values.locales, [code]: copy } };
      const slugs = followingSlugs(
        now.type,
        next,
        defaultLocale(now),
        current?.firstPublishedAt !== undefined,
      );
      following = new Set([
        ...following,
        ...[...slugs].filter((key) => key.startsWith(`${code}/`)),
      ]);
      edited(next);
    },

    removeLocale(code: string) {
      const { values, rejected } = get();
      const { [code]: _old, ...locales } = values.locales;
      set({
        rejected: Object.fromEntries(
          Object.entries(rejected).filter(([, { error }]) => error.locale !== code),
        ),
      });
      edited({ ...values, locales });
    },

    /** Ends the conflicts and saves. The conflicts in the list take the saved value. */
    resolve(theirs: Conflict[]) {
      const { values, base, server, conflicts, versions } = get();
      const chosen = new Set(theirs.map(({ locale, field }) => fieldKey(locale, field)));
      const taken = conflicts.filter(({ locale, field }) => chosen.has(fieldKey(locale, field)));
      let next = takeTheirs(values, taken);
      // The saved version is the base, so that exactly the choices are sent.
      let nextBase = takeTheirs(base, conflicts);
      const kept = keepLanguage(next, nextBase, server);
      if (kept) {
        ({ values: next, base: nextBase } = kept);
      }
      const keys = [...chosen, ...(kept?.keys ?? [])];
      for (const key of keys) {
        following.delete(key);
      }
      set({
        values: next,
        base: nextBase,
        conflicts: [],
        versions: replacedVersions(versions, keys, values, next),
        save: { kind: "edited" },
      });
      return flush();
    },

    /**
     * Saves, then runs an action on the saved entry. The action does not run if
     * the edits are not saved, or if changes of another user came into the form
     * that the user did not see. The errors of the action are thrown.
     */
    act(call: (entry: Entry) => Promise<Entry | undefined>): Promise<Acted> {
      stopTimer();
      return exclusive(async () => {
        const clean = await run(true);
        const current = get().entry;
        if (!clean || !current) {
          return "unsaved";
        }
        if (unseen()) {
          return "changed";
        }
        const next = await call(current);
        if (next) {
          receive(next);
        }
        return "done";
      });
    },

    /** The user leaves a field of the form. What the form shows now is seen. */
    leaveField() {
      seen = merges;
      if (dirty()) {
        void flush();
      }
    },

    /** Tells once that the form has changes of another user that the user did not see. */
    unseen,

    /**
     * Runs a call that does not need saved edits, such as the deletion. No save
     * runs at the same time. If the call fails, the save goes on.
     */
    async alone(call: (entry: Entry) => Promise<unknown>) {
      stopTimer();
      try {
        await exclusive(async () => {
          const current = get().entry;
          if (current) {
            await call(current);
          }
        });
      } catch (error) {
        if (dirty()) {
          schedule();
        }
        throw error;
      }
    },

    /** Loads the entry again, and keeps the edits. The caller tells the user. */
    reload() {
      return exclusive(async () => {
        const current = get().entry;
        if (current) {
          await take(await api.get(current.id));
          seen = merges;
        }
      });
    },

    addRelated(summary: EntrySummary) {
      set({ related: { ...get().related, [summary.id]: summary } });
    },

    addAsset(asset: Asset) {
      set({ assets: { ...get().assets, [asset.id]: asset } });
    },

    /** Remembers for which field the uploads are. */
    expectUploads(
      locale: string,
      fieldId: string,
      added: { id: number; name: string }[],
      inner?: Inner,
    ) {
      const state = get();
      const found = target(locale, fieldId, inner?.block, inner?.field);
      const settings = found?.field.settings;
      const one = settings?.case === "media" && !settings.value.multiple;
      const before = one ? found?.value : undefined;
      const place = { locale, fieldId, block: inner?.block, inner: inner?.field };
      // A field with one file waits only for the newest upload.
      const others = state.uploads.filter(
        (upload) => !one || uploadKey(upload) !== uploadKey(place),
      );
      set({
        uploads: [...others, ...added.map((item) => ({ ...item, ...place, before }))],
      });
    },
    takeUpload,
    /** The upload was canceled. */
    dropUpload,
    clearNotTaken() {
      set({ notTaken: [] });
    },

    /** Stops the timer, when the page closes. */
    pause: stopTimer,
    resume() {
      if (dirty()) {
        schedule();
      }
    },

    unsaved(): Unsaved | undefined {
      const { values, base, server, conflicts, entry: current } = get();
      if (!dirty()) {
        return undefined;
      }
      const known = typeIds(get().context.types ?? []);
      const kept = { values, base, server, conflicts, lost, known };
      return current ? kept : { ...kept, createId };
    },

    /**
     * Brings back edits that were not saved, on top of the loaded entry. Gives
     * what to tell the user.
     */
    restore(unsaved: Unsaved): Notice | "restored" {
      const state = get();
      const gone = goneIds(unsaved.known ?? [], state.context);
      const fit = (draft: Draft) => pruneDraft(draft, { ...shape(state.context), gone });
      const current = state.entry;
      const fields = fieldsOf(state.context);
      createId = unsaved.createId ?? createId;
      lost = unsaved.lost.map((changes) =>
        pruneChanges(changes, { ...shape(state.context), gone }),
      );
      told = undefined;
      const values = fit(unsaved.values);
      const server = fit(unsaved.server);
      const conflicts = openConflicts(unsaved.conflicts, values, server, fields);
      set({ values, base: fit(unsaved.base), server, conflicts });
      if (current) {
        receive(current);
      }
      following = followingSlugs(
        state.context.type,
        get().values,
        defaultLocale(state.context),
        current?.firstPublishedAt !== undefined,
      );
      if (dirty()) {
        edited(get().values);
      }
      // Edits of fields or languages that are hidden or gone now are lost.
      const edits = diff(unsaved.base, unsaved.values);
      const places = new Set(blockPlaces(values));
      const dropped =
        blockPlaces(unsaved.values).some((place) => !places.has(place)) ||
        [edits.shared, ...Object.values(edits.locales)].some((changed) =>
          Object.keys(changed).some((id) => !fields.some((field) => field.id === id)),
        ) ||
        Object.keys(edits.locales).some(
          (code) => !state.context.locales.some((locale) => locale.code === code),
        );
      const notice = told as Notice | undefined;
      if (notice === "languagesRestored") {
        return notice;
      }
      return dropped ? "schemaChanged" : "restored";
    },
  };
}

export type EntryStore = ReturnType<typeof createEntryStore>;

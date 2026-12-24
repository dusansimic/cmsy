/**
 * The values of an entry, and how two changes of them come together. This file
 * has no React code.
 *
 * A "base" is what the inputs were last equal to. The "server" draft is the last
 * answer of the server. The two can differ in the form of a value, for example
 * "007" and "7".
 */
import type { JsonObject, JsonValue } from "@bufbuild/protobuf";
import type { ContentType, Field } from "@/gen/cmsy/v1/schema_pb";
import { mergeValue } from "./block-merge";
import { equal, isBlockList, isObject, listValue, pruneBlocks, withRemovals } from "./blocks";

export { equal };

/** The values by field ID. A field without a value has no key. */
export type Values = Record<string, JsonValue>;

export interface Draft {
  shared: Values;
  locales: Record<string, Values>;
}

/** The values of a version in the form of the messages. */
export interface VersionLike {
  shared?: JsonObject;
  locales: { locale: string; values?: JsonObject }[];
}

/** Only the changed values. null removes a value. */
export interface Changes {
  shared: JsonObject;
  locales: Record<string, JsonObject>;
  removed: string[];
}

export const emptyDraft = (): Draft => ({ shared: {}, locales: {} });

/** Names one value. The locale is empty for a field that is not translated. */
export const fieldKey = (locale: string, field: string) => `${locale}/${field}`;

const withoutNulls = (values: JsonObject | undefined): Values =>
  Object.fromEntries(
    Object.entries(values ?? {}).filter(
      (entry): entry is [string, JsonValue] => entry[1] !== null && entry[1] !== undefined,
    ),
  );

export function toDraft(version: VersionLike | undefined): Draft {
  return {
    shared: withoutNulls(version?.shared),
    locales: Object.fromEntries(
      (version?.locales ?? []).map(({ locale, values }) => [locale, withoutNulls(values)]),
    ),
  };
}

/** The message form of a draft or of changes. */
export const toVersion = (draft: { shared: JsonObject; locales: Record<string, JsonObject> }) => ({
  shared: draft.shared,
  locales: Object.entries(draft.locales).map(([locale, values]) => ({ locale, values })),
});

const equalLocale = (a: Values | undefined, b: Values | undefined) =>
  a === undefined || b === undefined ? a === b : equal(a, b);

export function getValue(draft: Draft, locale: string, field: string): JsonValue | undefined {
  return locale ? draft.locales[locale]?.[field] : draft.shared[field];
}

function withValue(values: Values, field: string, value: JsonValue | null | undefined): Values {
  const { [field]: _old, ...rest } = values;
  return value === null || value === undefined ? rest : { ...rest, [field]: value };
}

export function setValue(
  draft: Draft,
  locale: string,
  field: string,
  value: JsonValue | null | undefined,
): Draft {
  if (!locale) {
    return { ...draft, shared: withValue(draft.shared, field, value) };
  }
  const values = withValue(draft.locales[locale] ?? {}, field, value);
  return { ...draft, locales: { ...draft.locales, [locale]: values } };
}

const unionKeys = (...objects: (object | undefined)[]) => [
  ...new Set(objects.flatMap((object) => Object.keys(object ?? {}))),
];

function diffValues(base: Values, values: Values): JsonObject {
  return Object.fromEntries(
    unionKeys(base, values)
      .filter((key) => !equal(base[key], values[key]))
      .map((key) => [key, values[key] ?? null]),
  );
}

export function diff(base: Draft, values: Draft): Changes {
  const locales: Changes["locales"] = {};
  for (const [code, now] of Object.entries(values.locales)) {
    const old = base.locales[code];
    const changed = old === undefined ? { ...now } : diffValues(old, now);
    // A new language counts, also without values.
    if (old === undefined || Object.keys(changed).length > 0) {
      locales[code] = changed;
    }
  }
  return {
    shared: diffValues(base.shared, values.shared),
    locales,
    removed: Object.keys(base.locales).filter((code) => !(code in values.locales)),
  };
}

export const hasChanges = (changes: Changes) =>
  Object.keys(changes.shared).length > 0 ||
  Object.keys(changes.locales).length > 0 ||
  changes.removed.length > 0;

/** The changes without the values of these keys, such as values with an error. */
export function without(changes: Changes, keys: ReadonlySet<string>, base: Draft): Changes {
  const keep = (locale: string, values: JsonObject) =>
    Object.fromEntries(
      Object.entries(values).filter(([field]) => !keys.has(fieldKey(locale, field))),
    );
  return {
    shared: keep("", changes.shared),
    locales: Object.fromEntries(
      Object.entries(changes.locales)
        .map(([code, values]) => [code, keep(code, values)] as const)
        .filter(([code, values]) => !(code in base.locales) || Object.keys(values).length > 0),
    ),
    removed: changes.removed,
  };
}

/** The values of the blocks fields of a draft, in all languages. */
export const blockLists = (draft: Draft) =>
  [draft.shared, ...Object.values(draft.locales)].flatMap((values) =>
    Object.values(values).filter(isBlockList),
  );

/** The changes as the request has them, see withRemovals. */
export function forServer(changes: Changes, base: Draft): Changes {
  const values = (locale: string, given: JsonObject): JsonObject =>
    Object.fromEntries(
      Object.entries(given).map(([field, value]) => [
        field,
        isBlockList(value) ? withRemovals(value, getValue(base, locale, field)) : value,
      ]),
    );
  return {
    ...changes,
    shared: values("", changes.shared),
    locales: Object.fromEntries(
      Object.entries(changes.locales).map(([code, given]) => [code, values(code, given)]),
    ),
  };
}

/** The draft after the changes. */
export function applyChanges(base: Draft, changes: Changes): Draft {
  let draft: Draft = {
    shared: base.shared,
    locales: Object.fromEntries(
      Object.entries(base.locales).filter(([code]) => !changes.removed.includes(code)),
    ),
  };
  for (const [field, value] of Object.entries(changes.shared)) {
    draft = setValue(draft, "", field, value);
  }
  for (const [code, values] of Object.entries(changes.locales)) {
    draft.locales = { ...draft.locales, [code]: draft.locales[code] ?? {} };
    for (const [field, value] of Object.entries(values)) {
      draft = setValue(draft, code, field, value);
    }
  }
  return draft;
}

/** The server changed something that the user also changed. */
export interface Conflict {
  /** Empty for a field that is not translated. */
  locale: string;
  /** Empty if the full translation differs, because one side removed it. */
  field: string;
  /** Undefined means no value, or a removed translation. */
  mine: JsonValue | undefined;
  theirs: JsonValue | undefined;
}

export interface Merged {
  values: Draft;
  base: Draft;
  conflicts: Conflict[];
  /** The keys whose value of the user was replaced with the server value. */
  replaced: string[];
}

interface Sides {
  /** The server draft before. */
  server: Draft;
  base: Draft;
  mine: Draft;
  /** The server draft now. */
  theirs: Draft;
  /** Keys that the user changed, also if the value is the base again. */
  edited?: ReadonlySet<string>;
  /** The saves whose answer was lost, for the values of blocks. */
  lost?: Changes[];
}

/**
 * Brings a new server draft into the values of the user. A value that only one
 * side changed wins. A value that both changed is a conflict: the value of the
 * user stays, and the base has the server value.
 */
export function merge(sides: Sides): Merged {
  const { server, base, mine, theirs, edited = new Set(), lost = [] } = sides;
  const conflicts: Conflict[] = [];
  const replaced: string[] = [];

  const mergeValues = (locale: string, s: Values, b: Values, m: Values, t: Values) => {
    let values: Values = {};
    let next: Values = {};
    for (const field of unionKeys(s, b, m, t)) {
      const sent = lost.flatMap((changes) => {
        const given = locale ? changes.locales[locale] : changes.shared;
        return given && field in given ? [given[field] ?? undefined] : [];
      });
      const merged = mergeValue({
        server: s[field],
        base: b[field],
        mine: m[field],
        theirs: t[field],
        lost: sent,
        edited: edited.has(fieldKey(locale, field)),
      });
      if (!equal(m[field], merged.value)) {
        replaced.push(fieldKey(locale, field));
      }
      if (merged.conflict) {
        conflicts.push({ locale, field, mine: merged.value, theirs: t[field] });
      }
      values = withValue(values, field, merged.value);
      next = withValue(next, field, merged.base);
    }
    return { values, base: next };
  };

  const shared = mergeValues("", server.shared, base.shared, mine.shared, theirs.shared);
  const values: Draft = { shared: shared.values, locales: {} };
  const nextBase: Draft = { shared: shared.base, locales: {} };
  for (const code of unionKeys(server.locales, base.locales, mine.locales, theirs.locales)) {
    const s = server.locales[code];
    const b = base.locales[code];
    const m = mine.locales[code];
    const t = theirs.locales[code];
    const whole = { locale: code, field: "", mine: m, theirs: t };
    if (m && t) {
      const merged = mergeValues(code, s ?? {}, b ?? {}, m, t);
      values.locales[code] = merged.values;
      nextBase.locales[code] = merged.base;
    } else if (t) {
      nextBase.locales[code] = t;
      // Without a base, the user did not remove it: somebody else added it.
      if (b === undefined && !edited.has(fieldKey(code, ""))) {
        values.locales[code] = t;
        replaced.push(fieldKey(code, ""));
      } else if (!equalLocale(s, t)) {
        conflicts.push(whole);
      }
    } else if (m) {
      if (s === undefined) {
        values.locales[code] = m;
      } else if (!equalLocale(b, m) || edited.has(fieldKey(code, ""))) {
        values.locales[code] = m;
        conflicts.push(whole);
      } else {
        replaced.push(fieldKey(code, ""));
      }
    }
  }
  return { values, base: nextBase, conflicts, replaced };
}

/**
 * The conflicts that are still open, with the values of now: "mine" of the user
 * and "theirs" of the saved version. A conflict ends only when both are equal.
 * A change of the type can move a value between the shared fields and the
 * translations. A translation that one side removed is one question.
 */
export function openConflicts(
  conflicts: Conflict[],
  mine: Draft,
  theirs: Draft,
  fields: Field[],
): Conflict[] {
  const codes = unionKeys(mine.locales, theirs.locales);
  const translated = fields.some((field) => field.translated);
  const open = new Map<string, Conflict>();
  const addValue = (locale: string, field: string) => {
    const a = getValue(mine, locale, field);
    const b = getValue(theirs, locale, field);
    if (!equal(a, b)) {
      open.set(fieldKey(locale, field), { locale, field, mine: a, theirs: b });
    }
  };
  const addTranslation = (locale: string) => {
    const a = mine.locales[locale];
    const b = theirs.locales[locale];
    if (!equalLocale(a, b)) {
      open.set(fieldKey(locale, ""), { locale, field: "", mine: a, theirs: b });
    }
  };

  for (const { locale, field, mine: a, theirs: b } of conflicts) {
    const whole =
      locale !== "" &&
      translated &&
      (field === "" || !(locale in mine.locales) || !(locale in theirs.locales));
    if (whole) {
      addTranslation(locale);
    }
    const ids = field
      ? [field]
      : unionKeys(isObject(a) ? a : undefined, isObject(b) ? b : undefined);
    for (const id of ids) {
      const now = fields.find((item) => item.id === id);
      if (now && !now.translated) {
        addValue("", id);
      } else if (now && !locale) {
        codes.forEach((code) => addValue(code, id));
      } else if (now && !whole) {
        addValue(locale, id);
      }
    }
  }
  return [...open.values()].filter(
    ({ locale, field }) => !field || !open.has(fieldKey(locale, "")),
  );
}

/** The keys of the values and translations that the changes touch. */
export function changedKeys(changes: Changes): string[] {
  return [
    ...Object.keys(changes.shared).map((field) => fieldKey("", field)),
    ...Object.entries(changes.locales).flatMap(([code, values]) => [
      fieldKey(code, ""),
      ...Object.keys(values).map((field) => fieldKey(code, field)),
    ]),
    ...changes.removed.map((code) => fieldKey(code, "")),
  ];
}

const includesAll = (values: Values, sent: JsonObject) =>
  Object.entries(sent).every(([field, value]) => equal(values[field], value));

/** Tells if the draft has all values of the changes. */
export function hasValues(draft: Draft, changes: Changes): boolean {
  return (
    includesAll(draft.shared, changes.shared) &&
    Object.entries(changes.locales).every(([code, sent]) => {
      const values = draft.locales[code];
      return values !== undefined && includesAll(values, sent);
    }) &&
    changes.removed.every((code) => !(code in draft.locales))
  );
}

/** Takes the server value for the conflicts that the user gave up. */
export function takeTheirs(values: Draft, conflicts: Conflict[]): Draft {
  let next = values;
  for (const { locale, field, theirs } of conflicts) {
    if (field) {
      next = setValue(next, locale, field, theirs);
    } else {
      const { [locale]: _mine, ...rest } = next.locales;
      next = { ...next, locales: isObject(theirs) ? { ...rest, [locale]: theirs } : rest };
    }
  }
  return next;
}

const pick = (values: Values, ids: string[]) =>
  Object.fromEntries(Object.entries(values).filter(([id]) => ids.includes(id)));

const pickBlocks = (
  values: Values,
  ids: string[],
  types: ContentType[],
  gone: ReadonlySet<string> | undefined,
): Values =>
  Object.fromEntries(
    Object.entries(pick(values, ids)).flatMap(([id, value]) => {
      const next = isBlockList(value) ? listValue(pruneBlocks(value, types, gone)) : value;
      return next === null ? [] : [[id, next]];
    }),
  );

interface Shape {
  fields: Field[];
  /** All content types, for the values of blocks. */
  types?: ContentType[];
  /** Deleted block types and fields of block types. */
  gone?: ReadonlySet<string>;
  defaultLocale: string;
  /** The codes of the visible languages. */
  locales: string[];
}

/**
 * Leaves the hidden and gone parts out of changes that were sent. The form
 * forgets them, so an old request must not bring them back into the base: they
 * would then look removed.
 */
export function pruneChanges(changes: Changes, shape: Shape): Changes {
  const { fields, locales, types = [], gone } = shape;
  const ids = fields.filter((field) => !field.hidden).map((field) => field.id);
  const fit = (values: JsonObject): Values =>
    Object.fromEntries<JsonValue>(
      Object.entries(values)
        .filter(([id]) => ids.includes(id))
        .map(([id, value]) => [
          id,
          isBlockList(value) ? listValue(pruneBlocks(value, types, gone)) : value,
        ]),
    );
  return {
    ...changes,
    shared: fit(changes.shared),
    locales: Object.fromEntries(
      Object.entries(changes.locales)
        .filter(([code]) => locales.includes(code))
        .map(([code, values]) => [code, fit(values)]),
    ),
  };
}

/**
 * Makes a draft fit a changed content type. A value of a field that stays is
 * kept, also if the field is now translated or not translated.
 */
export function pruneDraft(draft: Draft, shape: Shape): Draft {
  const { fields, defaultLocale, locales, types = [], gone } = shape;
  const visible = fields.filter((field) => !field.hidden);
  const plain = visible.filter((field) => !field.translated).map((field) => field.id);
  const translated = visible.filter((field) => field.translated).map((field) => field.id);
  let shared = pickBlocks(draft.shared, plain, types, gone);
  const sources = [draft.locales[defaultLocale], ...Object.values(draft.locales)];
  for (const id of plain) {
    if (shared[id] === undefined) {
      shared = withValue(shared, id, sources.find((values) => values?.[id] !== undefined)?.[id]);
    }
  }
  if (translated.length === 0) {
    return { shared, locales: {} };
  }
  const next: Draft = {
    shared,
    locales: Object.fromEntries(
      Object.entries(draft.locales)
        .filter(([code]) => locales.includes(code))
        .map(([code, values]) => [code, pickBlocks(values, translated, types, gone)]),
    ),
  };
  for (const id of translated) {
    const value = draft.shared[id];
    if (value !== undefined && next.locales[defaultLocale]?.[id] === undefined) {
      next.locales[defaultLocale] = { ...next.locales[defaultLocale], [id]: value };
    }
  }
  return next;
}

import { describe, expect, test } from "vitest";
import { article } from "@/test/entries";
import {
  applyChanges,
  diff,
  type Draft,
  equal,
  hasChanges,
  merge,
  pruneDraft,
  takeTheirs,
  toDraft,
  without,
} from "./values";

const draft = (shared: Draft["shared"] = {}, locales: Draft["locales"] = {}): Draft => ({
  shared,
  locales,
});

const same = (base: Draft, mine: Draft, theirs: Draft) =>
  merge({ server: base, base, mine, theirs });

test("compares values without the order of the keys", () => {
  expect(equal({ a: 1, b: [{ c: 2 }] }, { b: [{ c: 2 }], a: 1 })).toBe(true);
  expect(equal(["a", "b"], ["b", "a"])).toBe(false);
  expect(equal(undefined, null)).toBe(true);
  expect(equal(false, null)).toBe(false);
  expect(equal("", undefined)).toBe(false);
});

test("reads a version without null values", () => {
  expect(
    toDraft({ shared: { a: null, b: "1" }, locales: [{ locale: "en", values: { c: false } }] }),
  ).toEqual(draft({ b: "1" }, { en: { c: false } }));
});

describe("changes", () => {
  const base = draft({ a: "1", b: "2" }, { en: { t: "x" }, sr: { t: "y" } });

  test("has only the changed values, and null for a removed value", () => {
    const now = draft({ a: "1", c: "3" }, { en: { t: "x" }, de: {} });

    expect(diff(base, now)).toEqual({
      shared: { b: null, c: "3" },
      // A new language is a change, also without values.
      locales: { de: {} },
      removed: ["sr"],
    });
    expect(applyChanges(base, diff(base, now))).toEqual(now);
  });

  test("has nothing without edits", () => {
    expect(hasChanges(diff(base, structuredClone(base)))).toBe(false);
  });

  test("leaves out the held values", () => {
    const changes = diff(base, draft({ a: "9", b: "2" }, { en: { t: "z" }, sr: { t: "y" } }));

    expect(without(changes, new Set(["/a", "en/t"]), base)).toEqual({
      shared: {},
      locales: {},
      removed: [],
    });
  });
});

describe("merge", () => {
  test("takes the values that only the other user changed", () => {
    const base = draft({ a: "1", b: "1" });
    const merged = same(base, draft({ a: "mine", b: "1" }), draft({ a: "1", b: "theirs" }));

    expect(merged.values.shared).toEqual({ a: "mine", b: "theirs" });
    expect(merged.conflicts).toEqual([]);
    expect(merged.replaced).toEqual(["/b"]);
    // Only the value of this user is left to save.
    expect(diff(merged.base, merged.values).shared).toEqual({ a: "mine" });
  });

  test("gives a conflict for a value that both changed", () => {
    const merged = same(draft({ a: "1" }), draft({ a: "2" }), draft({ a: "3" }));

    expect(merged.conflicts).toEqual([{ locale: "", field: "a", mine: "2", theirs: "3" }]);
    expect(merged.values.shared).toEqual({ a: "2" });
    expect(takeTheirs(merged.values, merged.conflicts).shared).toEqual({ a: "3" });
  });

  test("gives no conflict if both set the same value", () => {
    const merged = same(draft({ a: "1" }), draft({ a: "2" }), draft({ a: "2" }));

    expect(merged.conflicts).toEqual([]);
    expect(merged.replaced).toEqual([]);
    expect(hasChanges(diff(merged.base, merged.values))).toBe(false);
  });

  test("does not see another form of the same server value as a change", () => {
    // The user typed "007", and the server answers "7" each time.
    const merged = merge({
      server: draft({ n: "7" }),
      base: draft({ n: "007" }),
      mine: draft({ n: "0075" }),
      theirs: draft({ n: "7" }),
    });

    expect(merged.conflicts).toEqual([]);
    expect(merged.values.shared).toEqual({ n: "0075" });
  });

  test("keeps and takes new translations", () => {
    const base = draft({}, { en: { t: "1" } });
    const merged = same(
      base,
      draft({}, { en: { t: "1" }, sr: { t: "mine" } }),
      draft({}, { en: { t: "1" }, de: { t: "theirs" } }),
    );

    expect(merged.values.locales).toEqual({
      en: { t: "1" },
      sr: { t: "mine" },
      de: { t: "theirs" },
    });
    expect(Object.keys(diff(merged.base, merged.values).locales)).toEqual(["sr"]);
  });

  test("never removes a translation that the other user edited without a question", () => {
    const base = draft({}, { en: {}, sr: { t: "1" } });
    const merged = same(base, draft({}, { en: {} }), draft({}, { en: {}, sr: { t: "2" } }));

    expect(merged.conflicts).toEqual([
      { locale: "sr", field: "", mine: undefined, theirs: { t: "2" } },
    ]);
    expect(diff(merged.base, merged.values).removed).toEqual(["sr"]);
    expect(takeTheirs(merged.values, merged.conflicts).locales.sr).toEqual({ t: "2" });
  });

  test("never drops an edited translation that the other user removed", () => {
    const base = draft({}, { en: {}, sr: { t: "1" } });
    const merged = same(base, draft({}, { en: {}, sr: { t: "2" } }), draft({}, { en: {} }));

    expect(merged.conflicts).toHaveLength(1);
    expect(diff(merged.base, merged.values).locales).toEqual({ sr: { t: "2" } });
    expect(takeTheirs(merged.values, merged.conflicts).locales).toEqual({ en: {} });
  });

  test("removes a translation that the other user removed and this user did not touch", () => {
    const base = draft({}, { en: {}, sr: { t: "1" } });
    const merged = same(base, base, draft({}, { en: {} }));

    expect(merged.values.locales).toEqual({ en: {} });
    expect(merged.replaced).toEqual(["sr/"]);
  });
});

test("fits a draft to a changed type", () => {
  const fields = article.fields.map((field) =>
    // Title is not translated any more, views is translated now, code is gone.
    Object.assign(structuredClone(field), {
      translated: field.id === "slug" || field.id === "views",
      hidden: field.id === "code",
    }),
  );
  const before = draft(
    { views: "7", code: "x" },
    { en: { title: "Bread", slug: "bread" }, sr: { title: "Hleb", slug: "hleb" } },
  );

  expect(pruneDraft(before, { fields, defaultLocale: "en", locales: ["en", "sr"] })).toEqual(
    draft({ title: "Bread" }, { en: { slug: "bread", views: "7" }, sr: { slug: "hleb" } }),
  );
});

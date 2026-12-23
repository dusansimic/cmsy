/** Small rules of entries and their fields. This file has no React code. */
import type { JsonValue } from "@bufbuild/protobuf";
import { format } from "date-fns";
import { type Entry, EntryStatus } from "@/gen/cmsy/v1/entries_pb";
import { type ContentType, type Field, TextFormat } from "@/gen/cmsy/v1/schema_pb";
import { isWebAddress } from "@/lib/browser";
import { slugify } from "@/lib/slug";
import { type Draft, equal, fieldKey, getValue, toDraft } from "./values";

export const visibleFields = (type: ContentType) => type.fields.filter((field) => !field.hidden);

export const isTranslatedType = (type: ContentType) =>
  visibleFields(type).some((field) => field.translated);

/** The end of the ID. The start of a UUIDv7 is the time, so it is not unique. */
export const shortId = (id: string) => id.slice(-8);

const slugLength = 100;

export const makeSlug = (source: JsonValue | undefined) =>
  typeof source === "string" ? slugify(source, "-", slugLength) : "";

/** The fields of the kind slug that are made from a source field. */
export function slugPairs(type: ContentType) {
  return visibleFields(type).flatMap((slug) => {
    if (slug.settings.case !== "slug") {
      return [];
    }
    const name = slug.settings.value.sourceField;
    const source = visibleFields(type).find((field) => field.name === name);
    return source ? [{ slug, source }] : [];
  });
}

/** The locale of the source value for a slug in a locale. */
export function sourceLocale(slug: Field, source: Field, locale: string, defaultLocale: string) {
  if (!source.translated) {
    return "";
  }
  return slug.translated ? locale : defaultLocale;
}

/**
 * The slugs that follow their source: the slug is empty, or it is the slug of
 * the source. After the first publishing no slug follows, because the website
 * has the address.
 */
export function followingSlugs(
  type: ContentType,
  values: Draft,
  defaultLocale: string,
  published: boolean,
): Set<string> {
  const following = new Set<string>();
  if (published) {
    return following;
  }
  for (const { slug, source } of slugPairs(type)) {
    for (const locale of slug.translated ? Object.keys(values.locales) : [""]) {
      const value = getValue(values, locale, slug.id);
      const from = getValue(values, sourceLocale(slug, source, locale, defaultLocale), source.id);
      if (value === undefined || value === makeSlug(from)) {
        following.add(fieldKey(locale, slug.id));
      }
    }
  }
  return following;
}

/** The value of datetime-local: the local time of the browser. */
export function toLocalInput(value: JsonValue | undefined): string {
  const date = typeof value === "string" ? new Date(value) : undefined;
  if (!date || Number.isNaN(date.getTime())) {
    return "";
  }
  return format(date, date.getSeconds() ? "yyyy-MM-dd'T'HH:mm:ss" : "yyyy-MM-dd'T'HH:mm");
}

/** RFC 3339 in UTC, from the local time of datetime-local. */
export function fromLocalInput(local: string): string | null {
  const date = new Date(local);
  return local && !Number.isNaN(date.getTime()) ? date.toISOString().replace(".000Z", "Z") : null;
}

export type Hint =
  | { key: "integer" | "decimal" | "email" | "url" }
  | { key: "tooLong" | "tooSmall" | "tooLarge"; limit: string };

const integerPattern = /^-?\d+$/;
const decimalPattern = /^-?\d+(\.\d+)?$/;

/**
 * A problem that the browser sees while the user types. It is only a hint: the
 * server checks all values.
 */
export function hintFor(field: Field, value: JsonValue | undefined): Hint | undefined {
  if (typeof value !== "string" || value === "") {
    return undefined;
  }
  const { settings } = field;
  if (settings.case === "text" || settings.case === "longText") {
    const limit = settings.value.maxLength;
    // The server counts characters, not UTF-16 units.
    if (limit > 0 && Array.from(value).length > limit) {
      return { key: "tooLong", limit: String(limit) };
    }
  }
  if (settings.case === "text") {
    if (settings.value.format === TextFormat.EMAIL && !/^[^\s@]+@[^\s@]+$/.test(value)) {
      return { key: "email" };
    }
    if (settings.value.format === TextFormat.URL && !/^https?:\/\/\S+$/i.test(value)) {
      return { key: "url" };
    }
  }
  if (settings.case === "integer") {
    if (!integerPattern.test(value)) {
      return { key: "integer" };
    }
    const { min, max } = settings.value;
    if (min !== undefined && BigInt(value) < min) {
      return { key: "tooSmall", limit: String(min) };
    }
    if (max !== undefined && BigInt(value) > max) {
      return { key: "tooLarge", limit: String(max) };
    }
  }
  if (settings.case === "decimal") {
    if (!decimalPattern.test(value)) {
      return { key: "decimal" };
    }
    const { min, max } = settings.value;
    if (min && Number(value) < Number(min)) {
      return { key: "tooSmall", limit: min };
    }
    if (max && Number(value) > Number(max)) {
      return { key: "tooLarge", limit: max };
    }
  }
  return undefined;
}

export type LocaleState = "none" | "draft" | "published" | "changed";

/** The state of one language of an entry, with the edits of the user. */
export function localeState(entry: Entry | undefined, values: Draft, locale: string): LocaleState {
  const draft = values.locales[locale];
  const published = entry?.published && toDraft(entry.published).locales[locale];
  if (!published) {
    return draft ? "draft" : "none";
  }
  return draft && equal(draft, published) ? "published" : "changed";
}

export function publishedLocales(entry: Entry | undefined): string[] {
  return entry?.published?.locales.map(({ locale }) => locale) ?? [];
}

export const statusKey = (status: EntryStatus) =>
  status === EntryStatus.PUBLISHED
    ? "published"
    : status === EntryStatus.CHANGED
      ? "changed"
      : "draft";

export type Preview =
  | { url: string }
  | { missing: "slug" | "locale" | "entry" }
  // The type has no preview address.
  | undefined;

/** The address of an entry on the website, for the language on the screen. */
export function previewLink(
  type: ContentType,
  values: Draft,
  locale: string,
  id: string | undefined,
): Preview {
  const template = type.previewUrl;
  if (!template) {
    return undefined;
  }
  const slugField = visibleFields(type).find((field) => field.settings.case === "slug");
  const slug = slugField && getValue(values, slugField.translated ? locale : "", slugField.id);
  const parts = {
    locale: { value: locale, missing: "locale" },
    slug: { value: typeof slug === "string" ? slug : "", missing: "slug" },
    id: { value: id ?? "", missing: "entry" },
  } as const;
  for (const [name, part] of Object.entries(parts)) {
    if (template.includes(`{${name}}`) && !part.value) {
      return { missing: part.missing };
    }
  }
  const url = template.replace(/\{(locale|slug|id)\}/g, (_, name: keyof typeof parts) =>
    encodeURIComponent(parts[name].value),
  );
  return isWebAddress(url) ? { url } : undefined;
}

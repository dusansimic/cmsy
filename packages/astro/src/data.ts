/** The form of the data of an entry, the same for both loaders. */
import { isEntry, type ApiEntry } from "./api.js";
import { isObject } from "./error.js";

/** Changes each member of an object. */
function mapObject(object: Record<string, unknown>, change: (value: unknown) => unknown) {
  return Object.fromEntries(Object.entries(object).map(([key, item]) => [key, change(item)]));
}

/** A relation that `include` filled in gets the same flat form as an entry. */
function convert(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(convert);
  if (!isObject(value)) return value;
  if (isEntry(value)) return { id: value.id, type: value.type, ...entryData(value) };
  return mapObject(value, convert);
}

export function entryData(entry: ApiEntry): Record<string, unknown> {
  return {
    ...mapObject(entry.fields, convert),
    published_at: entry.published_at,
    updated_at: entry.updated_at,
    locale: entry.locale,
    ...(entry.status !== undefined && { status: entry.status }),
  };
}

// Astro, Vite and Rolldown replace these marks in the files of a build. A text of
// the CMS with such a mark could break the build, change the text or make Astro
// import a file. A match is the second character of a mark:
// "__ASTRO_", "__VITE_", "__astro_import_meta_env", "!~{", "$$server-islands"
// and "@@ASTRO".
const MARK =
  /(?<=_)_(?=ASTRO_|VITE_|astro_import_meta_env)|(?<=!)~(?=\{)|(?<=\$)\$(?=server-islands)|(?<=@)@(?=ASTRO)/g;

function defuse(value: unknown): unknown {
  // A word joiner cannot be seen.
  if (typeof value === "string") return value.replace(MARK, "\u2060$&");
  if (Array.isArray(value)) return value.map(defuse);
  return isObject(value) ? mapObject(value, defuse) : value;
}

/**
 * Makes the marks in all strings of the data harmless. The keys are names of
 * fields, which start with a letter and have only a-z, 0-9 and "_".
 */
export function defuseData(data: Record<string, unknown>): Record<string, unknown> {
  return mapObject(data, defuse);
}

export function defuseHtml(html: string): string {
  return html.replace(MARK, (character) => `&#${character.charCodeAt(0)};`);
}

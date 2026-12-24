/** The live loader: it reads the content API for each page. */
import type { LiveDataEntry } from "astro";
import type { LiveLoader } from "astro/loaders";
import {
  findType,
  readEntry,
  readSchema,
  type ApiEntry,
  type ApiSchema,
  type ApiType,
} from "./api.js";
import { get, LIVE_LIMITS } from "./client.js";
import {
  checkOptions,
  entryParams,
  NAME_PATTERN,
  UUID_PATTERN,
  type CmsyOptions,
  type Config,
} from "./config.js";
import { entryData } from "./data.js";
import { CmsyError, isObject } from "./error.js";
import { cacheHint, references, tooMany, type Refs } from "./hints.js";
import { tenantTag, typeTag } from "./tags.js";
import type { CmsyEntry } from "./types.js";

export interface CmsyLiveOptions extends CmsyOptions {
  /** Relations to give in full, for example `["author", "author.photo"]`. */
  include?: readonly string[] | undefined;
  /** `draft` reads the drafts. It needs a preview token. */
  status?: "published" | "draft" | undefined;
}

type Scalar = string | number | boolean;

export type CmsyCondition =
  | Scalar
  | {
      eq?: Scalar;
      ne?: Scalar;
      in?: readonly Scalar[];
      lt?: Scalar;
      lte?: Scalar;
      gt?: Scalar;
      gte?: Scalar;
      contains?: string;
      null?: boolean;
    };

type FieldName<TData> = (keyof TData & string) | "id" | "published_at" | "updated_at";

/** Filters by field. All of them must be true. A plain value means `eq`. */
export type CmsyWhere<TData = Record<string, unknown>> = {
  [name in FieldName<TData>]?: CmsyCondition;
};

export type CmsySort<TData = Record<string, unknown>> = FieldName<TData> | `-${FieldName<TData>}`;

export interface CmsyCollectionFilter<TData = Record<string, unknown>> {
  where?: CmsyWhere<TData>;
  /** `-` is descending. Without it: `-published_at`. */
  sort?: CmsySort<TData> | readonly CmsySort<TData>[];
  /** How many entries at most. Without it: 100. */
  limit?: number;
}

type Data = NonNullable<LiveDataEntry["data"]>;

const OPERATORS = new Set(["eq", "ne", "in", "lt", "lte", "gt", "gte", "contains", "null"]);
const DEFAULT_LIMIT = 100;
/** The largest page of the API. */
const PAGE = 100;
const SCHEMA_AGE = 60_000;
/** The names that all types have. */
const SYSTEM_NAMES = new Set(["id", "published_at", "updated_at"]);
/** The kinds of fields that the server can filter with "eq". */
const EQ_KINDS = new Set([
  "text",
  "long_text",
  "slug",
  "integer",
  "decimal",
  "date",
  "date_time",
  "boolean",
  "select",
  "relation",
  "media",
]);

const isScalar = (value: unknown): value is Scalar =>
  typeof value === "string" || typeof value === "number" || typeof value === "boolean";

/**
 * Adds the filters to the parameters. Values can come from a visitor:
 * URLSearchParams encodes them. It returns false if no entry can match.
 */
function addFilters(params: URLSearchParams, where: unknown): boolean {
  if (!isObject(where)) throw new CmsyError("The filter must be an object.");
  let possible = true;
  for (const [name, condition] of Object.entries(where)) {
    if (!NAME_PATTERN.test(name)) throw new CmsyError("A filter has a wrong field name.");
    const operations = isObject(condition)
      ? Object.entries(condition)
      : [["eq", condition] as const];
    // Without this, a filter would be lost and the answer would have all entries.
    if (operations.length === 0) throw new CmsyError(`The filter of "${name}" is empty.`);
    for (const [operator, value] of operations) {
      if (!OPERATORS.has(operator))
        throw new CmsyError(`The filter of "${name}" has a wrong operator.`);
      let text: string;
      if (operator === "in" && Array.isArray(value) && value.every(isScalar)) {
        if (value.length === 0) possible = false;
        text = value.map((item) => String(item).replace(/[\\,]/g, "\\$&")).join(",");
      } else if (operator !== "in" && isScalar(value)) {
        text = String(value);
      } else {
        throw new CmsyError(
          `The filter of "${name}" has a wrong value. To find entries without a value, use { null: true }.`,
        );
      }
      params.append(`filter[${name}][${operator}]`, text);
    }
  }
  return possible;
}

/** A filter that only one published entry can match, also later. */
function isUnique(where: Record<string, unknown>, config: Config, schema: ApiSchema): boolean {
  const [first, ...rest] = Object.entries(where);
  // With a fallback, another entry can get the same value in the language.
  if (!first || rest.length > 0 || config.fallback) return false;
  const [name, condition] = first;
  if (isObject(condition) && Object.keys(condition).join() !== "eq") return false;
  return (
    name === "id" ||
    schema.content_types.find((t) => t.name === config.type)?.fields.find((f) => f.name === name)
      ?.limits.unique === true
  );
}

function asError(error: unknown): CmsyError {
  if (error instanceof CmsyError) return error;
  return new CmsyError(error instanceof Error ? error.message : String(error));
}

/**
 * Says if the server refused the value of an "eq" filter on a field that the type
 * has. Then no entry has the value: it often comes from the address of a visitor.
 */
function isRefusedValue(error: unknown, type: ApiType): boolean {
  if (!(error instanceof CmsyError) || error.status !== 400) return false;
  const [, name = ""] = /^filter\[([a-z0-9_]+)\]\[eq\]$/.exec(error.parameter ?? "") ?? [];
  if (SYSTEM_NAMES.has(name)) return true;
  const field = type.fields.find((f) => f.name === name);
  return field !== undefined && !field.many && EQ_KINDS.has(field.kind);
}

/** A 404 of an entry means that there is no such entry. */
async function find(config: Config, path: string, params: URLSearchParams): Promise<unknown> {
  try {
    return await get(config, LIVE_LIMITS, path, params);
  } catch (error) {
    if (error instanceof CmsyError && error.status === 404) return undefined;
    throw error;
  }
}

/**
 * Loads entries of a content type for each request, with cache hints for the
 * route cache of Astro. Give the form of the data as the type parameter.
 *
 * ```ts
 * const articles = defineLiveCollection({
 *   loader: cmsyLiveLoader<Article>({ url, tenant: "bakery", token, type: "article" }),
 * });
 * ```
 */
export function cmsyLiveLoader<TData extends Data = CmsyEntry>(
  options: CmsyLiveOptions,
): LiveLoader<TData, CmsyWhere<TData>, CmsyCollectionFilter<TData>, CmsyError> {
  const config = checkOptions("cmsyLiveLoader", options);
  const draft = options.status === "draft";

  function parameters(): URLSearchParams {
    const params = entryParams(config);
    if (options.include?.length) params.set("include", options.include.join(","));
    if (draft) params.set("status", "draft");
    return params;
  }

  /** The schema and the type. A schema that does not fit is read again. */
  async function load() {
    const schema = await readSchema(config, LIVE_LIMITS, SCHEMA_AGE);
    try {
      return { schema, type: findType(schema, config) };
    } catch {
      const fresh = await readSchema(config, LIVE_LIMITS, 0);
      return { schema: fresh, type: findType(fresh, config) };
    }
  }

  async function referencesOf(schema: ApiSchema, entries: readonly ApiEntry[]): Promise<Refs[]> {
    // Drafts are not cached.
    if (draft) return [];
    const found = entries.map((entry) => references(schema, entry));
    if (!found.some((refs) => refs.stale)) return found;
    const fresh = await readSchema(config, LIVE_LIMITS, 0);
    return entries.map((entry) => references(fresh, entry));
  }

  /**
   * The targets of the relations in a filter. A publishing of one of their
   * entries can change which entries match, also if the answer does not show it.
   * A target that is null in the schema is never in an answer.
   */
  async function filterTargets(type: ApiType, where: unknown): Promise<string[]> {
    if (draft || !isObject(where)) return [];
    const names = Object.keys(where).filter((name) => !SYSTEM_NAMES.has(name));
    let { fields } = type;
    // A new field: the schema is old.
    if (names.some((name) => !fields.some((f) => f.name === name))) {
      fields = findType(await readSchema(config, LIVE_LIMITS, 0), config).fields;
    }
    return fields.flatMap((f) =>
      f.kind === "relation" && f.target !== null && names.includes(f.name) ? [f.target] : [],
    );
  }

  function liveEntry(
    entry: ApiEntry,
    id: string,
    refs: Refs | undefined,
    coarse: boolean,
  ): LiveDataEntry<TData> {
    const html = config.body === undefined ? undefined : entry.fields[config.body];
    return {
      id,
      // The user gives the form of the data. Without a schema, Astro does not check it.
      // oxlint-disable-next-line typescript/no-unsafe-type-assertion
      data: entryData(entry) as TData,
      ...(config.body !== undefined && {
        rendered: { html: typeof html === "string" ? html : "" },
      }),
      ...(refs && { cacheHint: cacheHint(config.tenant, refs, coarse) }),
    };
  }

  return {
    name: "cmsy-live-loader",

    async loadEntry({ filter }) {
      try {
        const { schema, type } = await load();
        const single = type.kind === "single";
        const where: unknown = filter;
        if (!isObject(where) || Object.keys(where).length === 0) {
          throw new CmsyError("getLiveEntry needs an ID or a filter.");
        }
        const params = parameters();
        const id = where["id"];
        const byId = typeof id === "string" && Object.keys(where).length === 1;
        let answer: unknown;
        // A filter that can match other entries later.
        let open = false;
        if (byId) {
          // The ID often comes from the address of a visitor.
          if (!UUID_PATTERN.test(id) && !(single && id === type.name)) return undefined;
          answer = await find(config, `/content/${type.name}${single ? "" : `/${id}`}`, params);
        } else {
          if (single) {
            throw new CmsyError(
              `"${type.name}" has one entry. Ask for it with the name of the type as the ID.`,
            );
          }
          if (!addFilters(params, where)) return undefined;
          params.set("limit", "1");
          let page: unknown;
          try {
            page = await find(config, `/content/${type.name}`, params);
          } catch (error) {
            if (isRefusedValue(error, type)) return undefined;
            throw error;
          }
          answer = isObject(page) && Array.isArray(page["data"]) ? page["data"][0] : undefined;
          open = !isUnique(where, config, schema);
        }
        if (answer === undefined) return undefined;
        const entry = readEntry(answer);
        if (single && byId && id !== type.name && id.toLowerCase() !== entry.id) return undefined;
        const [refs] = await referencesOf(schema, [entry]);
        if (refs && open) refs.types.add(type.name);
        if (refs) for (const target of await filterTargets(type, where)) refs.types.add(target);
        return liveEntry(
          entry,
          single ? type.name : entry.id,
          refs,
          refs ? tooMany([refs]) : false,
        );
      } catch (error) {
        return { error: asError(error) };
      }
    },

    async loadCollection({ filter }) {
      try {
        const { schema, type } = await load();
        const single = type.kind === "single";
        const { where, sort, limit = DEFAULT_LIMIT } = filter ?? {};
        if (!Number.isInteger(limit) || limit < 1) {
          throw new CmsyError("The limit must be a whole number above 0.");
        }
        const params = parameters();
        const possible = where === undefined || addFilters(params, where);
        if (sort !== undefined) params.set("sort", [sort].flat().join(","));

        const found = new Map<string, ApiEntry>();
        if (possible && single) {
          const answer = await find(config, `/content/${type.name}`, params);
          if (answer !== undefined) found.set(type.name, readEntry(answer));
        } else if (possible) {
          let cursor: string | undefined;
          do {
            params.set("limit", String(Math.min(PAGE, limit - found.size)));
            if (cursor !== undefined) params.set("cursor", cursor);
            const page = await get(config, LIVE_LIMITS, `/content/${type.name}`, params);
            if (!isObject(page) || !Array.isArray(page["data"])) {
              throw new CmsyError("cmsy sent a list with a wrong form.");
            }
            for (const item of page["data"]) {
              const entry = readEntry(item);
              found.set(entry.id, entry);
            }
            const next = page["next_cursor"];
            cursor = typeof next === "string" && next !== cursor ? next : undefined;
          } while (cursor !== undefined && found.size < limit);
        }

        const answers = [...found];
        const refs = await referencesOf(
          schema,
          answers.map(([, entry]) => entry),
        );
        // Astro puts the tags of the entries together, so the limit is for all of them.
        const coarse = tooMany(refs);
        const types = new Set([type.name, ...(await filterTargets(type, where))]);
        return {
          entries: answers.map(([id, entry], i) => liveEntry(entry, id, refs[i], coarse)),
          ...(!draft && {
            cacheHint: {
              tags: [
                tenantTag(config.tenant),
                ...[...types].map((name) => typeTag(config.tenant, name)),
              ],
            },
          }),
        };
      } catch (error) {
        return { error: asError(error) };
      }
    },
  };
}

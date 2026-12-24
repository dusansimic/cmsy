/** The loader of a build: it keeps a copy of the entries with /sync. */
import type { Loader, LoaderContext } from "astro/loaders";
import {
  BUILD_SCHEMA_AGE,
  findType,
  readEntry,
  readSchema,
  type ApiEntry,
  type ApiSchema,
  type ApiType,
} from "./api.js";
import { BUILD_LIMITS, get } from "./client.js";
import { checkOptions, entryParams, type CmsyOptions, type Config } from "./config.js";
import { defuseData, defuseHtml, entryData } from "./data.js";
import { CmsyError, isObject } from "./error.js";
import { model, shapeOf } from "./model.js";

/** Raise it if the loader stores the same answer in another form. */
const FORM = 1;
const PAGE = "500";

interface Changes {
  /** The entries by their cmsy ID. null is a deleted one. */
  entries: Map<string, ApiEntry | null>;
  next: string;
}

async function readChanges(config: Config, since: string | undefined): Promise<Changes> {
  const entries = new Map<string, ApiEntry | null>();
  // The last state of an entry wins, and it moves to the end.
  const put = (id: string, entry: ApiEntry | null) => {
    entries.delete(id);
    entries.set(id, entry);
  };
  let token = since;
  for (;;) {
    const params = entryParams(config);
    params.set("limit", PAGE);
    if (token !== undefined) params.set("since", token);
    const page = await get(config, BUILD_LIMITS, `/sync/${config.type}`, params);
    if (
      !isObject(page) ||
      !Array.isArray(page["data"]) ||
      !Array.isArray(page["deleted"]) ||
      typeof page["next"] !== "string"
    ) {
      throw new CmsyError("cmsy sent a list of changes with a wrong form.");
    }
    for (const id of page["deleted"]) put(String(id), null);
    for (const item of page["data"]) {
      const entry = readEntry(item);
      put(entry.id, entry);
    }
    if (page["more"] !== true) return { entries, next: page["next"] };
    if (page["next"] === token) throw new CmsyError("cmsy sent the same page of changes again.");
    token = page["next"];
  }
}

/** The server cannot continue from the token. */
function isExpired(error: unknown): boolean {
  return (
    error instanceof CmsyError &&
    (error.status === 410 || (error.status === 400 && error.parameter === "since"))
  );
}

/** The fields of the type that the loader reads. */
function wanted(type: ApiType, config: Config) {
  return config.fields ? type.fields.filter((f) => config.fields?.includes(f.name)) : type.fields;
}

async function readType(config: Config): Promise<{ schema: ApiSchema; type: ApiType }> {
  const schema = await readSchema(config, BUILD_LIMITS, BUILD_SCHEMA_AGE);
  return { schema, type: findType(schema, config) };
}

/** Says if the Zod schema dropped a field of an entry or a member of a block. */
function isDropped(fields: Record<string, unknown>, parsed: unknown): boolean {
  if (!isObject(parsed)) return false;
  return Object.entries(fields).some(([name, value]) => {
    if (!Object.hasOwn(parsed, name)) return true;
    const out = parsed[name];
    if (!Array.isArray(value) || !Array.isArray(out)) return false;
    return value.some((item: unknown, i) => {
      const other: unknown = out[i];
      return (
        isObject(item) &&
        isObject(item["data"]) &&
        isObject(other) &&
        isDropped(item["data"], other["data"])
      );
    });
  });
}

/** used is the shape of the schema that createSchema gave to Astro, if it did. */
async function load(config: Config, context: LoaderContext, used?: string): Promise<void> {
  const { store, meta, logger } = context;
  const { schema, type } = await readType(config);
  const single = type.kind === "single";
  // Astro does not call createSchema if the user gives an own schema.
  const shape = used ?? shapeOf(wanted(type, config), schema.block_types);

  // All that changes the stored data. The token is not a part of it.
  const hash = context.generateDigest(
    JSON.stringify([
      FORM,
      config.base,
      config.tenant,
      config.type,
      config.locale,
      config.fallback,
      config.fields,
      config.body,
      // A newer schema keeps values that the copy does not have.
      shape,
    ]),
  );
  let since = meta.get("hash") === hash ? meta.get("since") : undefined;
  let changes: Changes;
  try {
    changes = await readChanges(config, since);
  } catch (error) {
    if (!isExpired(error)) throw error;
    logger.info(`Collection "${context.collection}": cmsy asks to read all entries again.`);
    since = undefined;
    changes = await readChanges(config, since);
  }

  // The entries to store and to remove, by their ID in Astro.
  const updates = new Map<string, ApiEntry>();
  const removals = new Set<string>();
  // A single type has one entry, with the name of the type as its ID.
  let singleId = since === undefined ? undefined : meta.get("single");
  for (const [id, entry] of changes.entries) {
    if (entry) {
      updates.set(single ? type.name : id, entry);
      if (single) singleId = entry.id;
    } else if (!single) {
      removals.add(id);
    } else if (id === singleId) {
      updates.delete(type.name);
      removals.add(type.name);
    }
  }
  // After a full read, the server has no other entries.
  if (since === undefined) {
    for (const key of store.keys()) removals.add(key);
  }

  // Check all entries before the first change of the store.
  const parsed = [];
  let dropped = false;
  for (const [id, entry] of updates) {
    const data = defuseData(entryData(entry));
    const html = config.body === undefined ? undefined : entry.fields[config.body];
    try {
      const result = await context.parseData({ id, data });
      dropped ||= used !== undefined && isDropped(entry.fields, result);
      parsed.push({
        id,
        data: result,
        digest: context.generateDigest(JSON.stringify([hash, data])),
        ...(config.body !== undefined && {
          rendered: { html: typeof html === "string" ? defuseHtml(html) : "" },
        }),
      });
    } catch (error) {
      if (!config.token && error instanceof Error) {
        error.message +=
          '\nA cache can give an old schema to a request without a token. The option "token" avoids this.';
      }
      throw error;
    }
  }

  let deleted = 0;
  for (const key of removals) {
    if (!updates.has(key) && store.has(key)) {
      store.delete(key);
      deleted++;
    }
  }
  let changed = 0;
  for (const item of parsed) {
    if (store.set(item)) changed++;
  }
  if (dropped) {
    logger.warn(
      `Collection "${context.collection}": cmsy sent fields that the schema does not have, ` +
        "so they are not stored. The next build reads all entries again." +
        (config.token
          ? ""
          : ' A cache can give an old schema to a request without a token. The option "token" avoids this.'),
    );
  }
  // The token only after the data.
  meta.set("since", changes.next);
  meta.set("hash", hash);
  if (singleId) meta.set("single", singleId);
  logger.info(
    `Collection "${context.collection}": ${changed} changed, ${deleted} deleted ` +
      `(${since === undefined ? "full read" : "only changes"}).`,
  );
}

/**
 * Loads the entries of a content type at build time. Each build after the first
 * one reads only the changes.
 *
 * ```ts
 * const articles = defineCollection({
 *   loader: cmsyLoader({ url, tenant: "bakery", token, type: "article", body: "content" }),
 * });
 * ```
 */
export function cmsyLoader(options: CmsyOptions): Loader {
  const config = checkOptions("cmsyLoader", options);
  // Astro calls createSchema before each load, and parses with its result.
  let used: string | undefined;
  return {
    name: "cmsy-loader",
    load: (context) => load(config, context, used),
    createSchema: async () => {
      const { schema, type } = await readType(config);
      const fields = wanted(type, config);
      used = shapeOf(fields, schema.block_types);
      return model(fields, schema.block_types);
    },
  };
}

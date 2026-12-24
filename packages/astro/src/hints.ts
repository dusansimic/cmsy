/** Finds what an answer of entries depends on, and makes its cache tags from it. */
import { isEntry, type ApiEntry, type ApiField, type ApiSchema } from "./api.js";
import { isObject } from "./error.js";
import { assetsTag, assetTag, entryTag, tenantTag, typeTag } from "./tags.js";

// CDNs limit the number of tags of a page: Vercel has the lowest limit, 128.
export const MAX_PRECISE_TAGS = 50;

// The pictures in rich text that the server writes.
const RICH_PICTURE =
  /<img src="[^"]*\/media\/[^/"]+\/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\//g;

export interface Refs {
  /** The entries of the answer and the ones that they link to. */
  entries: Map<string, { type: string; id: string }>;
  assets: Set<string>;
  /**
   * The types of which a publishing can change the answer, but which entry is
   * not in it: an empty relation can have a target that is not published.
   */
  types: Set<string>;
  /** The answer has a name that the schema does not have: the schema is old. */
  stale: boolean;
}

export function references(schema: ApiSchema, entry: ApiEntry): Refs {
  const contentTypes = new Map(schema.content_types.map((t) => [t.name, t.fields]));
  const blockTypes = new Map(schema.block_types.map((t) => [t.name, t.fields]));
  const refs: Refs = {
    entries: new Map(),
    assets: new Set(),
    types: new Set(),
    stale: false,
  };
  const link = (type: string, id: string) => refs.entries.set(`${type}:${id}`, { type, id });

  function fields(values: Record<string, unknown>, known: readonly ApiField[] | undefined) {
    if (known) {
      for (const field of known) {
        // A list does not show which targets are missing in it.
        if (
          field.kind === "relation" &&
          field.target !== null &&
          Object.hasOwn(values, field.name) &&
          (field.many || values[field.name] === null)
        ) {
          refs.types.add(field.target);
        }
      }
      if (Object.keys(values).some((name) => !known.some((f) => f.name === name))) {
        refs.stale = true;
      }
    }
    Object.values(values).forEach(scan);
  }

  function walkEntry(item: ApiEntry) {
    link(item.type, item.id);
    const known = contentTypes.get(item.type);
    if (!known) refs.stale = true;
    fields(item.fields, known);
  }

  function scan(value: unknown): void {
    if (Array.isArray(value)) {
      value.forEach(scan);
    } else if (typeof value === "string") {
      for (const [, id] of value.matchAll(RICH_PICTURE)) if (id) refs.assets.add(id);
    } else if (isEntry(value)) {
      walkEntry(value);
    } else if (isObject(value)) {
      const { id, type, data, url } = value;
      if (typeof type === "string" && isObject(data)) {
        fields(data, blockTypes.get(type));
      } else if (typeof id === "string" && typeof url === "string") {
        refs.assets.add(id);
      } else if (typeof id === "string" && typeof type === "string") {
        link(type, id);
      } else {
        Object.values(value).forEach(scan);
      }
    }
  }

  walkEntry(entry);
  return refs;
}

/** Says if the precise tags of all the entries of an answer are too many. */
export function tooMany(all: readonly Refs[]): boolean {
  const precise = new Set(all.flatMap((r) => [...r.entries.keys(), ...r.assets]));
  return precise.size > MAX_PRECISE_TAGS;
}

/**
 * The cache hint of one entry. With coarse, tags of types stand for the precise
 * ones. It has no lastModified: the date of an entry does not change with its
 * author, a file or the schema, so a CDN could answer 304 for an old page.
 */
export function cacheHint(tenant: string, refs: Refs, coarse: boolean) {
  const tags = new Set([tenantTag(tenant)]);
  for (const { type, id } of refs.entries.values()) {
    tags.add(coarse ? typeTag(tenant, type) : entryTag(tenant, type, id));
  }
  for (const id of refs.assets) tags.add(coarse ? assetsTag(tenant) : assetTag(tenant, id));
  for (const type of refs.types) tags.add(typeTag(tenant, type));
  return { tags: [...tags] };
}

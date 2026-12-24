/** The answers of the content API, and the checks of their forms. */
import { get, type Limits } from "./client.js";
import type { Config } from "./config.js";
import { CmsyError, isObject } from "./error.js";

export interface ApiField {
  name: string;
  label: string;
  kind: string;
  nullable: boolean;
  many: boolean;
  options: { value: string }[];
  limits: { unique?: boolean };
  /** The type of a relation, or null if the request cannot see it. */
  target: string | null;
  block_types: string[];
}

export interface ApiType {
  name: string;
  kind: string;
  fields: ApiField[];
}

export interface ApiSchema {
  content_types: ApiType[];
  block_types: ApiType[];
}

export interface ApiEntry {
  id: string;
  type: string;
  status?: string;
  locale: string | null;
  published_at: string | null;
  updated_at: string;
  fields: Record<string, unknown>;
}

export function isEntry(value: unknown): value is Record<string, unknown> & ApiEntry {
  return (
    isObject(value) &&
    typeof value["id"] === "string" &&
    typeof value["type"] === "string" &&
    typeof value["updated_at"] === "string" &&
    isObject(value["fields"])
  );
}

/** Gives the value as an entry, or throws. */
export function readEntry(value: unknown): ApiEntry {
  if (!isEntry(value)) throw new CmsyError("cmsy sent an entry with a wrong form.");
  return value;
}

function isTypeList(value: unknown): boolean {
  return (
    Array.isArray(value) &&
    value.every(
      (type) =>
        isObject(type) &&
        typeof type["name"] === "string" &&
        Array.isArray(type["fields"]) &&
        type["fields"].every(
          (field) =>
            isObject(field) &&
            typeof field["name"] === "string" &&
            typeof field["kind"] === "string" &&
            Array.isArray(field["options"]) &&
            isObject(field["limits"]) &&
            Array.isArray(field["block_types"]),
        ),
    )
  );
}

function isSchema(value: unknown): value is ApiSchema {
  return isObject(value) && isTypeList(value["content_types"]) && isTypeList(value["block_types"]);
}

function readSchemaBody(value: unknown): ApiSchema {
  if (!isSchema(value)) throw new CmsyError("cmsy sent a schema with a wrong form.");
  return value;
}

interface Cached {
  schema: Promise<ApiSchema>;
  /** When the answer came. It is not set while the request runs. */
  at?: number;
}

const schemas = new Map<string, Cached>();

/**
 * Reads /schema. Calls that run at the same time share one request, and an answer
 * that is not older than maxAge milliseconds is used again.
 */
export function readSchema(config: Config, limits: Limits, maxAge: number): Promise<ApiSchema> {
  const key = JSON.stringify([config.base, config.tenant, config.token]);
  const found = schemas.get(key);
  if (found && (found.at === undefined || Date.now() - found.at < maxAge)) return found.schema;
  const entry: Cached = { schema: get(config, limits, "/schema").then(readSchemaBody) };
  schemas.set(key, entry);
  entry.schema.then(
    () => {
      entry.at = Date.now();
    },
    () => {
      if (schemas.get(key) === entry) schemas.delete(key);
    },
  );
  return entry.schema;
}

/** A build reads all collections at about the same time. */
export const BUILD_SCHEMA_AGE = 2000;

/** Finds the type of the options, and checks the options that need the schema. */
export function findType(schema: ApiSchema, config: Config): ApiType {
  const type = schema.content_types.find((t) => t.name === config.type);
  if (!type) {
    const names = schema.content_types.map((t) => t.name).join(", ");
    throw new CmsyError(
      `cmsy has no content type "${config.type}" that this request can read. It can read: ${names || "none"}.` +
        (config.token ? "" : ' Without the option "token", only public types can be read.'),
    );
  }
  const unknown = config.fields?.find((name) => !type.fields.some((f) => f.name === name));
  if (unknown !== undefined) {
    throw new CmsyError(`The content type "${type.name}" has no field "${unknown}".`);
  }
  if (
    config.body !== undefined &&
    !type.fields.some((f) => f.name === config.body && f.kind === "rich_text")
  ) {
    const names = type.fields.filter((f) => f.kind === "rich_text").map((f) => f.name);
    throw new CmsyError(
      `The option "body" must name a rich text field of "${type.name}". ` +
        `Rich text fields: ${names.join(", ") || "none"}.`,
    );
  }
  return type;
}

/** A small server with the parts of the content API that the tests use. */
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import type { ApiEntry, ApiField, ApiSchema, ApiType } from "../src/api.js";
import { isObject } from "../src/error.js";
import type { CmsyFile } from "../src/index.js";

export const TOKEN = "cmsy_pub_test-token-0000";
export const PREVIEW_TOKEN = "cmsy_pre_test-token-0000";

const ORDERED = "eq ne in lt lte gt gte null";
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function id(n: number): string {
  return `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
}

export function field(name: string, kind: string, more: Partial<ApiField> = {}): ApiField {
  return {
    name,
    label: name,
    kind,
    nullable: kind !== "blocks" && !more.many,
    many: false,
    options: [],
    limits: {},
    target: null,
    block_types: [],
    ...more,
  };
}

export function testSchema(): ApiSchema {
  const articleType: ApiType = {
    name: "article",
    kind: "collection",
    fields: [
      field("title", "text", { label: "Title" }),
      field("slug", "slug", { limits: { unique: true } }),
      field("views", "integer"),
      field("price", "decimal"),
      field("draft_note", "long_text"),
      field("day", "date"),
      field("at", "date_time"),
      field("featured", "boolean"),
      field("color", "select", { options: [{ value: "red" }, { value: 'gr"een' }] }),
      field("tags", "select", { many: true, options: [{ value: "a" }, { value: "b" }] }),
      field("author", "relation", { target: "author" }),
      field("related", "relation", { target: "article", many: true }),
      field("cover", "media"),
      field("gallery", "media", { many: true }),
      field("content", "rich_text"),
      field("sections", "blocks", { block_types: ["hero", "quote"] }),
    ],
  };
  return {
    content_types: [
      articleType,
      {
        name: "author",
        kind: "collection",
        fields: [field("name", "text"), field("photo", "media")],
      },
      { name: "settings", kind: "single", fields: [field("site_name", "text")] },
    ],
    block_types: [
      {
        name: "hero",
        kind: "block",
        fields: [
          field("heading", "text"),
          field("image", "media"),
          field("link", "relation", { target: "author" }),
          field("inner", "blocks", { block_types: ["quote"] }),
        ],
      },
      { name: "quote", kind: "block", fields: [field("text", "long_text")] },
    ],
  };
}

export function media(n: number, more: object = {}): CmsyFile {
  const file: CmsyFile = {
    id: id(n),
    url: `https://cms.example.com/media/abcdefghij/${id(n)}/1-00000000/a.jpg`,
    kind: "image",
    file_name: "a.jpg",
    mime_type: "image/jpeg",
    size: 10,
    width: 2000,
    height: 1000,
    resizable: true,
    placeholder: "",
    focus: { x: 0.5, y: 0.5 },
    alt: "A",
  };
  return Object.assign(file, more);
}

export function entry(
  n: number,
  type: string,
  fields: Record<string, unknown>,
  more: Partial<ApiEntry> = {},
): ApiEntry {
  return {
    id: id(n),
    type,
    locale: null,
    published_at: "2026-12-01T10:00:00Z",
    updated_at: "2026-12-20T08:30:00Z",
    fields,
    ...more,
  };
}

/** An article with all fields. */
export function article(n: number, fields: Record<string, unknown> = {}): ApiEntry {
  return entry(n, "article", {
    title: `Article ${n}`,
    slug: `article-${n}`,
    views: "12",
    price: "1.50",
    draft_note: null,
    day: "2026-12-24",
    at: null,
    featured: true,
    color: "red",
    tags: [],
    author: null,
    related: [],
    cover: null,
    gallery: [],
    content: "<p>Bread</p>",
    sections: [],
    ...fields,
  });
}

export interface Request {
  path: string;
  query: URLSearchParams;
  authorization: string | undefined;
}

export interface Answer {
  status: number;
  body?: unknown;
  headers?: Record<string, string>;
}

function problem(status: number, code: string, parameter?: string): Answer {
  return {
    status,
    body: { code, status, detail: `detail of ${code}`, ...(parameter && { parameter }) },
  };
}

/** The operators of a filter on a field, like the server has them. */
function operators(name: string, f: ApiField | undefined): string {
  if (name === "id") return "eq ne in";
  if (name === "published_at" || name === "updated_at") return ORDERED;
  switch (f?.kind) {
    case "text":
    case "slug":
      return "eq ne in contains null";
    case "long_text":
      return "eq ne contains null";
    case "integer":
    case "decimal":
    case "date":
    case "date_time":
      return ORDERED;
    case "boolean":
      return "eq ne null";
    case "select":
    case "relation":
    case "media":
      return f.many ? "contains null" : "eq ne in null";
    case "rich_text":
    case "blocks":
      return "null";
    case undefined:
    default:
      return "";
  }
}

/** A value of eq, ne or in that the server refuses. */
function refused(name: string, f: ApiField | undefined, value: string): boolean {
  if (value === "" || value.includes("\0")) return true;
  if (name === "id" || f?.kind === "relation" || f?.kind === "media") return !UUID.test(value);
  return f?.kind === "slug" && (value.length > 200 || !/^[a-z0-9]+(-[a-z0-9]+)*$/.test(value));
}

const textOf = (item: unknown) => String(isObject(item) ? item["id"] : item);

/** The filters of a list. It gives a problem for a wrong one. */
function filtered(known: ApiType, entries: ApiEntry[], query: URLSearchParams) {
  for (const [key, value] of query) {
    const filter = /^filter\[(\w+)\]\[(\w+)\]$/.exec(key);
    if (!filter) continue;
    const [, name = "", operator = ""] = filter;
    const found = known.fields.find((f) => f.name === name);
    if (!operators(name, found).split(" ").includes(operator)) {
      return problem(400, "invalid_parameter", key);
    }
    const values = operator === "in" ? value.split(/(?<!\\),/) : [value];
    if (["eq", "ne", "in"].includes(operator) && values.some((v) => refused(name, found, v))) {
      return problem(400, "invalid_parameter", key);
    }
    entries = entries.filter((e) => {
      const system: Record<string, unknown> = {
        id: e.id,
        published_at: e.published_at,
        updated_at: e.updated_at,
      };
      const actual: unknown = Object.hasOwn(system, name) ? system[name] : e.fields[name];
      const empty = actual === null || (Array.isArray(actual) && actual.length === 0);
      if (operator === "null") return empty === (value === "true");
      if (operator === "contains") {
        return Array.isArray(actual)
          ? actual.some((item) => textOf(item) === value)
          : String(actual).includes(value);
      }
      if (operator === "ne") return textOf(actual) !== value;
      // The comparisons are not made.
      return values.includes(textOf(actual));
    });
  }
  return entries;
}

/** A state of the website with a change feed, like the server has. */
export async function startServer() {
  // One row for each entry, like the change feed of the server.
  const changes: { seq: number; id: string; type: string; entry: ApiEntry | null }[] = [];
  let last = 0;
  const record = (type: string, entryId: string, item: ApiEntry | null) => {
    const at = changes.findIndex((change) => change.id === entryId);
    if (at >= 0) changes.splice(at, 1);
    changes.push({ seq: ++last, id: entryId, type, entry: item });
  };
  const state = {
    schema: testSchema(),
    /** If it is false, a request without a token sees no type. */
    publicTypes: true,
    requests: [] as Request[],
    /** Answers that go out before the normal ones. */
    queue: [] as Answer[],
    /** Gives another answer for a request. */
    override: undefined as ((request: Request) => Answer | undefined) | undefined,
  };

  const current = (type: string) => {
    return changes.flatMap((change) => (change.type === type && change.entry ? change.entry : []));
  };

  function sync(type: string, query: URLSearchParams): Answer {
    const since = query.get("since");
    const limit = Number(query.get("limit") ?? 100);
    let from = 0;
    let start = last;
    if (since !== null) {
      const match = /^(\d+)-(\d+)$/.exec(since);
      if (!match) return problem(400, "invalid_parameter", "since");
      from = Number(match[1]);
      start = Number(match[2]);
    }
    const found = changes.filter((change) => change.type === type && change.seq > from);
    const page = found.slice(0, limit);
    const more = found.length > page.length;
    return {
      status: 200,
      body: {
        data: page.flatMap((change) => change.entry ?? []),
        // A full read does not get what was gone when it started.
        deleted: page.filter((change) => !change.entry && change.seq > start).map((c) => c.id),
        next: `${more ? page.at(-1)!.seq : last}-${start}`,
        more,
      },
    };
  }

  /** Relations like the server gives them: only published targets, and include. */
  function visible(value: unknown, include: string[], name = ""): unknown {
    if (Array.isArray(value)) {
      return value.flatMap((item) => {
        const out = visible(item, include, name);
        return out === null ? [] : [out];
      });
    }
    if (!isObject(value)) return value;
    if (Object.keys(value).join() === "id,type") {
      const target = current(String(value["type"])).find((e) => e.id === value["id"]);
      if (!target) return null;
      if (!include.includes(name)) return value;
      const below = include.flatMap((p) =>
        p.startsWith(`${name}.`) ? p.slice(name.length + 1) : [],
      );
      return { ...target, fields: visibleFields(target.fields, below) };
    }
    return Object.fromEntries(
      Object.entries(value).map(([key, item]) => [
        key,
        // The names in a block are names of the path.
        key === "data" ? visible(item, include) : visible(item, include, key),
      ]),
    );
  }

  const visibleFields = (fields: Record<string, unknown>, include: string[]) =>
    Object.fromEntries(
      Object.entries(fields).map(([key, value]) => [key, visible(value, include, key)]),
    );

  function content(type: string, entryId: string | undefined, query: URLSearchParams): Answer {
    const known = state.schema.content_types.find((t) => t.name === type);
    if (!known) return problem(404, "not_found");
    const include = query.get("include")?.split(",") ?? [];
    let entries = current(type).map((e) => ({
      ...e,
      fields: visibleFields(e.fields, include),
    }));
    if (query.get("status") === "draft") {
      entries = entries.map((e) => ({ ...e, status: "draft", published_at: null }));
    }
    if (entryId !== undefined) {
      const found = entries.find((e) => e.id === entryId.toLowerCase());
      return found ? { status: 200, body: found } : problem(404, "not_found");
    }
    if (known.kind === "single") {
      return entries[0] ? { status: 200, body: entries[0] } : problem(404, "not_found");
    }
    const matches = filtered(known, entries, query);
    if (!Array.isArray(matches)) return matches;
    const fields = query.get("fields")?.split(",");
    entries = matches.map((e) =>
      fields
        ? {
            ...e,
            fields: Object.fromEntries(
              Object.entries(e.fields).filter(([name]) => fields.includes(name)),
            ),
          }
        : e,
    );
    const limit = Number(query.get("limit") ?? 20);
    const from = Number(query.get("cursor") ?? 0);
    const next = from + limit < entries.length ? String(from + limit) : null;
    return { status: 200, body: { data: entries.slice(from, from + limit), next_cursor: next } };
  }

  function answer(request: Request): Answer {
    const queued = state.queue.shift() ?? state.override?.(request);
    if (queued) return queued;
    const { authorization } = request;
    if (authorization && ![`Bearer ${TOKEN}`, `Bearer ${PREVIEW_TOKEN}`].includes(authorization)) {
      return problem(401, "invalid_token");
    }
    if (request.query.get("status") === "draft" && authorization !== `Bearer ${PREVIEW_TOKEN}`) {
      return problem(403, "preview_token_required");
    }
    const [, tenant, route, type = "", entryId] =
      /^\/api\/v1\/([^/]+)\/([^/]+)(?:\/([^/]+))?(?:\/([^/]+))?$/.exec(request.path) ?? [];
    if (tenant !== "bakery") return problem(404, "not_found");
    if (route === "schema") {
      // The real server does not give an empty schema to a request without a token.
      if (!authorization && !state.publicTypes) return problem(401, "token_required");
      return { status: 200, body: state.schema };
    }
    if (route === "sync") return sync(type, request.query);
    if (route === "content") return content(type, entryId, request.query);
    return problem(404, "not_found");
  }

  const server = createServer((req: IncomingMessage, res: ServerResponse) => {
    const url = new URL(req.url ?? "/", "http://localhost");
    const request = {
      path: url.pathname,
      query: url.searchParams,
      authorization: req.headers.authorization,
    };
    state.requests.push(request);
    const out = answer(request);
    res.writeHead(out.status, { "content-type": "application/json", ...out.headers });
    res.end(typeof out.body === "string" ? out.body : JSON.stringify(out.body));
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  if (typeof address !== "object" || !address) throw new Error("the server has no port");
  const url = `http://127.0.0.1:${address.port}`;

  return {
    url,
    state,
    publish(item: ApiEntry) {
      record(item.type, item.id, item);
    },
    remove(type: string, entryId: string) {
      record(type, entryId, null);
    },
    /** The number of requests of a path below the tenant. */
    count(path: string) {
      return state.requests.filter((r) => r.path === `/api/v1/bakery${path}`).length;
    },
    close: () =>
      new Promise<void>((resolve) => {
        server.closeAllConnections();
        server.close(() => resolve());
      }),
  };
}

export type FakeServer = Awaited<ReturnType<typeof startServer>>;

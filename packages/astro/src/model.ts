/**
 * Makes the Zod schema and the TypeScript types of a content type from /schema.
 * Both come from one walk over the fields, so that they describe the same data.
 *
 * All texts of /schema are untrusted here: they go into source code only as JSON
 * strings.
 */
import { z } from "astro/zod";
import type { ApiField, ApiType } from "./api.js";
import { NAME_PATTERN } from "./config.js";

interface Value {
  schema: z.ZodType;
  type: string;
}

interface BlockValue {
  schema: z.ZodObject;
  type: string;
}

// The server permits one level of blocks in a block. This stops a schema that
// would go on without an end.
const MAX_LEVELS = 5;

const relation = z.object({ id: z.string(), type: z.string() });

const file = z.object({
  id: z.string(),
  url: z.string(),
  kind: z.string(),
  file_name: z.string(),
  mime_type: z.string(),
  size: z.number(),
  width: z.number().nullable(),
  height: z.number().nullable(),
  resizable: z.boolean(),
  placeholder: z.string(),
  focus: z.object({ x: z.number(), y: z.number() }),
  alt: z.string(),
});

const anyData = z.record(z.string(), z.unknown());

/** The label of a field, if it cannot end the comment around it. */
function comment(label: string): string {
  // eslint-disable-next-line no-control-regex
  return !label || /\*\/|[\u0000-\u001f\u2028\u2029]/.test(label) ? "" : `  /** ${label} */\n`;
}

/**
 * The parts of the types that decide which values the Zod schema keeps of an
 * entry. A label or a help text is not one of them.
 */
export function shapeOf(fields: readonly ApiField[], blockTypes: readonly ApiType[]): string {
  const byName = new Map(blockTypes.map((t) => [t.name, t]));
  const reached = new Set<string>();
  const found: unknown[] = [];
  function shape(list: readonly ApiField[]): unknown[] {
    return list
      .toSorted((a, b) => a.name.localeCompare(b.name))
      .map((field) => {
        for (const name of field.block_types) {
          const type = byName.get(name);
          if (type && !reached.has(name)) {
            reached.add(name);
            found.push([name, shape(type.fields)]);
          }
        }
        return [field.name, field.kind, field.block_types.toSorted()];
      });
  }
  return JSON.stringify([shape(fields), found]);
}

export function model(fields: readonly ApiField[], blockTypes: readonly ApiType[]) {
  const byName = new Map(blockTypes.map((t) => [t.name, t]));
  const made = new Map<string, BlockValue>();
  const open = new Set<string>();
  const aliases: string[] = [];
  const imports = new Set<string>();

  function block(type: ApiType): BlockValue {
    const known = made.get(type.name);
    if (known) return known;
    imports.add("CmsyBlock");
    const literal = JSON.stringify(type.name);
    const shape = { id: z.string(), type: z.literal(type.name) };
    if (open.has(type.name) || open.size >= MAX_LEVELS) {
      return {
        schema: z.object({ ...shape, data: anyData }),
        type: `CmsyBlock<${literal}, Record<string, unknown>>`,
      };
    }
    open.add(type.name);
    // A member can be missing after a change of the block type.
    const data = members(type.fields, true);
    open.delete(type.name);
    const name = NAME_PATTERN.test(type.name) ? `Block_${type.name}` : `Block${aliases.length}`;
    aliases.push(`type ${name} = CmsyBlock<${literal}, {\n${data.text}}>;\n`);
    const result = { schema: z.object({ ...shape, data: z.object(data.shape) }), type: name };
    made.set(type.name, result);
    return result;
  }

  function blocks(field: ApiField): Value {
    const types = field.block_types.flatMap((name) => byName.get(name) ?? []);
    const values = types.map(block);
    const names = new Set(types.map((t) => t.name));
    // A published entry keeps a block whose type the field does not accept any
    // more. It must not stop the build. The types do not have it.
    const other = z.object({
      id: z.string(),
      type: z.string().refine((name) => !names.has(name)),
      data: anyData,
    });
    const [first, ...rest] = values.map((v) => v.schema);
    const known = first && z.discriminatedUnion("type", [first, ...rest]);
    return {
      schema: z.array(known ? z.union([known, other]) : other),
      type: values.length ? `(${values.map((v) => v.type).join(" | ")})[]` : "never[]",
    };
  }

  function single(field: ApiField): Value | undefined {
    switch (field.kind) {
      case "text":
      case "long_text":
      case "slug":
      case "integer":
      case "decimal":
      case "date":
      case "date_time":
      // The loaders ask for HTML.
      case "rich_text":
        return { schema: z.string(), type: "string" };
      case "boolean":
        return { schema: z.boolean(), type: "boolean" };
      case "select": {
        // An entry can keep a value that is not an option any more.
        const options = field.options.map((o) => JSON.stringify(o.value));
        return {
          schema: z.string(),
          type: options.length ? [...options, "(string & {})"].join(" | ") : "string",
        };
      }
      case "relation":
        imports.add("CmsyRelation");
        return { schema: relation, type: "CmsyRelation" };
      case "media":
        imports.add("CmsyFile");
        return { schema: file, type: "CmsyFile" };
      default:
        return undefined;
    }
  }

  function value(field: ApiField): Value {
    if (field.kind === "blocks") return blocks(field);
    const item = single(field);
    // A field of a newer server.
    if (!item) return { schema: z.unknown(), type: "unknown" };
    let { schema, type } = item;
    if (field.many) {
      schema = z.array(schema);
      type = type.includes(" ") ? `(${type})[]` : `${type}[]`;
    }
    if (field.nullable) {
      schema = schema.nullable();
      type = `${type} | null`;
    }
    return { schema, type };
  }

  function members(list: readonly ApiField[], optional: boolean) {
    const shape: Record<string, z.ZodType> = {};
    let text = "";
    for (const field of list) {
      if (field.name === "__proto__") continue;
      const { schema, type } = value(field);
      shape[field.name] = optional ? schema.optional() : schema;
      text += `${comment(field.label)}  ${JSON.stringify(field.name)}${optional ? "?" : ""}: ${type};\n`;
    }
    return { shape, text };
  }

  const data = members(fields, false);
  const schema = z.object({
    ...data.shape,
    published_at: z.string(),
    updated_at: z.string(),
    locale: z.string().nullable(),
  });
  const header = imports.size
    ? `import type { ${[...imports].toSorted().join(", ")} } from "@cmsy/astro";\n\n`
    : "";
  const entry =
    `export type Entry = {\n${data.text}` +
    `  "published_at": string;\n  "updated_at": string;\n  "locale": string | null;\n};\n`;
  return { schema, types: `${header}${aliases.join("\n")}${aliases.length ? "\n" : ""}${entry}` };
}

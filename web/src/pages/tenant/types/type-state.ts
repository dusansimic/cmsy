/**
 * The content type that the user edits. It stays in the browser until the user
 * reviews the changes. This file converts it from and to the messages.
 */
import { create, equals, type MessageInitShape } from "@bufbuild/protobuf";
import {
  type ContentType,
  ContentTypeKind,
  type Field,
  FieldSchema,
  TextFormat,
  TypeChangeSchema,
} from "@/gen/cmsy/v1/schema_pb";
import type { AssetKind } from "@/gen/cmsy/v1/media_pb";
import { apiName } from "@/lib/slug";
import { maxBlockDepth } from "../entries/blocks";

export type FieldKind = NonNullable<Field["settings"]["case"]>;

/** All kinds, in the order of the field dialog. */
export const fieldKinds: readonly FieldKind[] = [
  "text",
  "longText",
  "richText",
  "slug",
  "integer",
  "decimal",
  "boolean",
  "date",
  "dateTime",
  "select",
  "relation",
  "media",
  "blocks",
];

export interface Option {
  value: string;
  label: string;
}

/** The settings of all kinds. A field uses only the settings of its kind. */
export interface FieldState {
  /** Names the field in this page. It is the ID of a saved field. */
  key: string;
  /** Empty for a new field. */
  id: string;
  name: string;
  label: string;
  help: string;
  required: boolean;
  translated: boolean;
  hidden: boolean;
  /** Marked for permanent deletion. */
  deleted: boolean;
  kind: FieldKind;
  /** Numbers are text, as the user typed them. Empty means no limit. */
  maxLength: string;
  pattern: string;
  format: TextFormat;
  unique: boolean;
  /** The key of the field from which the form makes a slug. */
  source: string;
  min: string;
  max: string;
  options: Option[];
  multiple: boolean;
  /** The ID of the target type of a relation. */
  target: string;
  /** The kinds of files that a media field accepts. Empty means all. */
  accepts: AssetKind[];
  /** The IDs of the block types that a blocks field accepts. */
  blocks: string[];
}

export interface TypeState {
  id: string;
  name: string;
  /** False while the API name of a new type follows the label. */
  nameEdited: boolean;
  label: string;
  kind: ContentTypeKind;
  /** The key of the title field. */
  titleKey: string;
  previewUrl: string;
  public: boolean;
  hidden: boolean;
  revision: bigint;
  fields: FieldState[];
}

export function newField(key: string): FieldState {
  return {
    key,
    id: "",
    name: "",
    label: "",
    help: "",
    required: false,
    translated: false,
    hidden: false,
    deleted: false,
    kind: "text",
    maxLength: "",
    pattern: "",
    format: TextFormat.UNSPECIFIED,
    unique: false,
    source: "",
    min: "",
    max: "",
    options: [{ value: "", label: "" }],
    multiple: false,
    target: "",
    accepts: [],
    blocks: [],
  };
}

const limitText = (value: number) => (value === 0 ? "" : String(value));

function fromField(field: Field, keyOf: (name: string) => string): FieldState {
  const state: FieldState = {
    ...newField(field.id),
    id: field.id,
    name: field.name,
    label: field.label,
    help: field.help,
    required: field.required,
    translated: field.translated,
    hidden: field.hidden,
  };
  const { settings } = field;
  if (settings.case === undefined) {
    return state;
  }
  state.kind = settings.case;
  switch (settings.case) {
    case "text":
      state.maxLength = limitText(settings.value.maxLength);
      state.pattern = settings.value.pattern;
      state.format = settings.value.format;
      state.unique = settings.value.unique;
      break;
    case "longText":
      state.maxLength = limitText(settings.value.maxLength);
      break;
    case "slug":
      state.source = keyOf(settings.value.sourceField);
      break;
    case "integer":
      state.min = settings.value.min?.toString() ?? "";
      state.max = settings.value.max?.toString() ?? "";
      break;
    case "decimal":
      state.min = settings.value.min;
      state.max = settings.value.max;
      break;
    case "select":
      state.options = settings.value.options.map(({ value, label }) => ({ value, label }));
      state.multiple = settings.value.multiple;
      break;
    case "relation":
      state.target = settings.value.targetTypeId;
      state.multiple = settings.value.multiple;
      break;
    case "media":
      state.accepts = [...settings.value.kinds];
      state.multiple = settings.value.multiple;
      break;
    case "blocks":
      state.blocks = [...settings.value.blockTypeIds];
      break;
    case "richText":
    case "boolean":
    case "date":
    case "dateTime":
      break;
  }
  return state;
}

/** Without a type, gives the empty state of a new type of the kind. */
export function fromType(
  type?: ContentType,
  newKind: ContentTypeKind = ContentTypeKind.COLLECTION,
): TypeState {
  const keys = new Map(type?.fields.map((field) => [field.name, field.id]));
  const keyOf = (name: string) => keys.get(name) ?? "";
  return {
    id: type?.id ?? "",
    name: type?.name ?? "",
    nameEdited: type !== undefined,
    label: type?.label ?? "",
    kind: type?.kind ?? newKind,
    titleKey: keyOf(type?.titleField ?? ""),
    previewUrl: type?.previewUrl ?? "",
    public: type?.public ?? false,
    hidden: type?.hidden ?? false,
    revision: type?.revision ?? 0n,
    fields: type?.fields.map((field) => fromField(field, keyOf)) ?? [],
  };
}

/** The source of a slug must be a field of the kind text that stays. */
export const isText = (field: FieldState) => field.kind === "text" && !field.deleted;

/** A title field must also be visible. */
export const isVisibleText = (field: FieldState) => isText(field) && !field.hidden;

export function titleField(state: TypeState): FieldState | undefined {
  return state.fields.find((field) => field.key === state.titleKey && isVisibleText(field));
}

type FieldInit = MessageInitShape<typeof FieldSchema>;

const toLimit = (value: string) => (value === "" ? 0 : Number(value));
const toInteger = (value: string) => (value === "" ? undefined : BigInt(value));

function toSettings(
  field: FieldState,
  nameOf: (key: string) => string,
): NonNullable<FieldInit["settings"]> {
  switch (field.kind) {
    case "text":
      return {
        case: "text",
        value: {
          maxLength: toLimit(field.maxLength),
          pattern: field.pattern,
          format: field.format,
          unique: field.unique,
        },
      };
    case "longText":
      return { case: "longText", value: { maxLength: toLimit(field.maxLength) } };
    case "slug":
      return { case: "slug", value: { sourceField: nameOf(field.source) } };
    case "integer":
      return { case: "integer", value: { min: toInteger(field.min), max: toInteger(field.max) } };
    case "decimal":
      return { case: "decimal", value: { min: field.min, max: field.max } };
    case "select":
      return { case: "select", value: { options: field.options, multiple: field.multiple } };
    case "relation":
      return {
        case: "relation",
        value: { targetTypeId: field.target, multiple: field.multiple },
      };
    case "media":
      return { case: "media", value: { multiple: field.multiple, kinds: field.accepts } };
    case "blocks":
      return { case: "blocks", value: { blockTypeIds: field.blocks } };
    // The other kinds have no settings. The default is for the linter.
    case "richText":
    case "boolean":
    case "date":
    case "dateTime":
    default:
      return { case: field.kind, value: {} };
  }
}

function toField(field: FieldState, nameOf: (key: string) => string): FieldInit {
  return {
    id: field.id,
    name: field.name,
    label: field.label,
    help: field.help,
    // Also for a hidden field, which the server does not require. So the value
    // is there again when the field is visible again.
    required: field.required,
    translated: field.translated,
    hidden: field.hidden,
    settings: toSettings(field, nameOf),
  };
}

/** The message of PlanChange and ApplyChange. */
export function toChange(state: TypeState) {
  const names = new Map(state.fields.filter(isText).map((f) => [f.key, f.name]));
  const nameOf = (key: string) => names.get(key) ?? "";
  return create(TypeChangeSchema, {
    type: {
      id: state.id,
      name: state.name,
      label: state.label,
      kind: state.kind,
      titleField: titleField(state)?.name ?? "",
      previewUrl: state.previewUrl,
      public: state.public,
      hidden: state.hidden,
      revision: state.revision,
      fields: state.fields.filter((f) => !f.deleted).map((f) => toField(f, nameOf)),
    },
    deleteFieldIds: state.fields.filter((f) => f.deleted).map((f) => f.id),
  });
}

/** True if the field differs from the saved field. The order does not count. */
export function fieldChanged(field: FieldState, saved: FieldState): boolean {
  const message = (value: FieldState) =>
    create(
      FieldSchema,
      toField(value, (key) => key),
    );
  return !equals(FieldSchema, message(field), message(saved));
}

export function hasEdits(state: TypeState, saved: ContentType | undefined): boolean {
  return !equals(TypeChangeSchema, toChange(state), toChange(fromType(saved, state.kind)));
}

export interface Editor {
  /** The type as the server had it when the page loaded it. */
  saved: ContentType | undefined;
  edit: TypeState;
}

export type TypeAction =
  | { type: "load"; saved: ContentType | undefined }
  | {
      type: "set";
      values: Partial<
        Pick<TypeState, "label" | "name" | "kind" | "titleKey" | "previewUrl" | "public" | "hidden">
      >;
    }
  /** Adds the field, or replaces the field with the same key. */
  | { type: "saveField"; field: FieldState }
  /** Removes a new field. */
  | { type: "removeField"; key: string }
  | { type: "hideField"; key: string; hidden: boolean }
  | { type: "deleteField"; key: string; deleted: boolean }
  | { type: "moveField"; key: string; by: -1 | 1 };

export const openEditor = (saved: ContentType | undefined, newKind?: ContentTypeKind): Editor => ({
  saved,
  edit: fromType(saved, newKind),
});

function change(state: TypeState, action: Exclude<TypeAction, { type: "load" }>): TypeState {
  const update = (key: string, values: Partial<FieldState>) => ({
    ...state,
    fields: state.fields.map((f) => (f.key === key ? { ...f, ...values } : f)),
  });
  switch (action.type) {
    case "set": {
      const next = { ...state, ...action.values };
      if (action.values.name !== undefined) {
        next.nameEdited = true;
      } else if (action.values.label !== undefined && !next.nameEdited) {
        next.name = apiName(next.label);
      }
      return next;
    }
    case "saveField":
      return state.fields.some((f) => f.key === action.field.key)
        ? update(action.field.key, action.field)
        : { ...state, fields: [...state.fields, action.field] };
    case "removeField":
      return { ...state, fields: state.fields.filter((f) => f.key !== action.key) };
    case "hideField":
      return update(action.key, { hidden: action.hidden });
    case "deleteField":
      return update(action.key, { deleted: action.deleted });
    case "moveField":
    // The default is for the linter.
    default: {
      const from = state.fields.findIndex((f) => f.key === action.key);
      const to = from + action.by;
      const moved = state.fields[from];
      if (!moved || to < 0 || to >= state.fields.length) {
        return state;
      }
      const fields = state.fields.toSpliced(from, 1).toSpliced(to, 0, moved);
      return { ...state, fields };
    }
  }
}

export function editorReducer(editor: Editor, action: TypeAction): Editor {
  return action.type === "load"
    ? openEditor(action.saved)
    : { saved: editor.saved, edit: change(editor.edit, action) };
}

/** The kinds that a field can have. A saved field can change only in a safe way. */
export function kindsFor(saved: FieldState | undefined): readonly FieldKind[] {
  if (!saved) {
    return fieldKinds;
  }
  if (saved.kind === "integer") {
    return ["integer", "decimal"];
  }
  return saved.kind === "text" ? ["text", "longText"] : [saved.kind];
}

/** The block types that the blocks fields of a type accept, hidden fields too. */
const acceptedBy = (type: ContentType): string[] =>
  type.fields.flatMap((field) =>
    field.settings.case === "blocks" ? field.settings.value.blockTypeIds : [],
  );

/** The levels of blocks that a block of the type can have inside it. */
function levelsInside(id: string, types: ContentType[], seen: string[] = []): number {
  const type = types.find((item) => item.id === id);
  if (!type || seen.includes(id)) {
    return 0;
  }
  const inner = acceptedBy(type).map((other) => levelsInside(other, types, [...seen, id]) + 1);
  return Math.max(0, ...inner);
}

/** The levels of block types that accept the block type, above it. */
export function levelsAbove(id: string, types: ContentType[], seen: string[] = []): number {
  if (!id || seen.includes(id)) {
    return 0;
  }
  const outer = types
    .filter((item) => item.kind === ContentTypeKind.BLOCK && acceptedBy(item).includes(id))
    .map((item) => levelsAbove(item.id, types, [...seen, id]) + 1);
  return Math.max(0, ...outer);
}

/**
 * The block types that a blocks field of a type can accept. A block type can
 * only accept what keeps the number of levels.
 */
export function acceptableBlockTypes(
  typeId: string,
  kind: ContentTypeKind,
  types: ContentType[],
): ContentType[] {
  const blockTypes = types.filter((item) => item.kind === ContentTypeKind.BLOCK);
  if (kind !== ContentTypeKind.BLOCK) {
    return blockTypes;
  }
  const above = levelsAbove(typeId, types);
  return blockTypes.filter(
    (item) => item.id !== typeId && above + 1 + levelsInside(item.id, types) <= maxBlockDepth,
  );
}

export const apiNamePattern = /^[a-z][a-z0-9_]{0,39}$/;

// The server has the same lists. These only help the user early. The name "new"
// is the address of the form for a new type.
export const reservedTypeNames = new Set(["constructor", "new"]);
export const reservedFieldNames = new Set(
  (
    "doc_id state locale id type status revision fields created_at updated_at " +
    "published_at first_published_at constructor ctid xmin xmax cmin cmax tableoid"
  ).split(" "),
);
export const previewUrlPattern = /^(https?:\/\/[^\s]+)?$/;
export const decimalPattern = /^-?[0-9]{1,30}(\.[0-9]{1,30})?$/;

/** A number of an integer field is an int64. */
export function isInt64(value: string): boolean {
  if (!/^-?[0-9]{1,19}$/.test(value)) {
    return false;
  }
  const number = BigInt(value);
  return number >= -(2n ** 63n) && number < 2n ** 63n;
}

/** The decimal number as an integer with 30 digits after the point. */
function scaled(value: string): bigint {
  const [whole = "", fraction = ""] = value.split(".");
  return BigInt(whole + fraction.padEnd(30, "0"));
}

/** True if the first decimal number is larger. Both must match decimalPattern. */
export const isLarger = (a: string, b: string): boolean => scaled(a) > scaled(b);

/** One control for each kind of field. */
import type { JsonValue } from "@bufbuild/protobuf";
import { cn } from "cn";
import { type ComponentType, lazy, type ReactNode, Suspense, useState } from "react";
import { useTranslation } from "react-i18next";
import { useScope } from "@/api/scope-context";
import { Loading } from "@/components/query-state";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Textarea } from "@/components/ui/textarea";
import type { EntrySummary, FieldError as ServerError } from "@/gen/cmsy/v1/entries_pb";
import type { Asset } from "@/gen/cmsy/v1/media_pb";
import {
  type ContentType,
  ContentTypeKind,
  type Field as SchemaField,
  type SelectOption,
} from "@/gen/cmsy/v1/schema_pb";
import { homePath } from "@/lib/paths";
import type { NotTaken } from "./entry-store";
import { useFieldErrorText } from "./field-error-text";
import type { ChangeBlocks } from "./blocks-control";
import type { InsertPicture } from "./entry-store";
import { controlId } from "./focus";
import { fromLocalInput, hintFor, toLocalInput, visibleFields } from "./model";
import { RelationControl } from "./relation-control";

/**
 * A lazy component that shows at once if its code is there. With only a promise,
 * React shows the fallback for a moment, and the form moves.
 */
function lazyControl<Props>(load: () => Promise<{ default: ComponentType<Props> }>) {
  let loaded: { default: ComponentType<Props> } | undefined;
  const preload = async () => {
    loaded = await load();
  };
  const Control = lazy<ComponentType<Props>>(() => {
    const module = loaded;
    if (!module) {
      return load();
    }
    // React accepts each object with "then", and calls it at once.
    // oxlint-disable-next-line unicorn/no-thenable
    const ready = { then: (done: (value: typeof module) => void) => done(module) };
    // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- see above
    return ready as Promise<typeof module>;
  });
  return { Control, preload };
}

const { Control: RichTextEditor, preload: preloadRichText } = lazyControl(
  () => import("./rich-text-editor"),
);
const { Control: MediaControl, preload: preloadMedia } = lazyControl(
  () => import("../media/media-control"),
);
const { Control: BlocksControl, preload: preloadBlocks } = lazyControl(
  () => import("./blocks-control"),
);

/**
 * Loads the code of the controls of the type. The form waits for it, because a
 * control that comes later moves the form, and a click can miss its button.
 */
export async function loadControls(type: ContentType, types: ContentType[]) {
  const fields = visibleFields(type);
  if (fields.some((field) => field.settings.case === "blocks")) {
    const blockTypes = types.filter((item) => item.kind === ContentTypeKind.BLOCK);
    fields.push(...blockTypes.flatMap(visibleFields));
  }
  const has = (kind: SchemaField["settings"]["case"]) =>
    fields.some((field) => field.settings.case === kind);
  await Promise.all([
    has("richText") && preloadRichText(),
    has("media") && preloadMedia(),
    has("blocks") && preloadBlocks(),
  ]);
  return true;
}

/** From this number of options, a filter helps. */
const manyOptions = 10;

export interface ControlProps {
  field: SchemaField;
  locale: string;
  value: JsonValue | undefined;
  error: ServerError | undefined;
  /** The content type of the entry, and all types for relations. */
  type: ContentType;
  types: ContentType[];
  related: Record<string, EntrySummary>;
  assets: Record<string, Asset>;
  /** The language on the screen, also for a field that is not translated. */
  formLocale: { code: string; name: string };
  onChange: (value: JsonValue | null) => void;
  onSelect: (entry: EntrySummary) => void;
  onSelectAsset: (asset: Asset) => void;
  /** The uploads that this media field waits for. */
  uploads: number[];
  notTaken: NotTaken[];
  /** Uploads files for this field. Gives their IDs. */
  onUpload: (files: File[]) => number[];
  onRemakeSlug: () => void;
  /** For a field of a block: the ID of the block. */
  blockId?: string;
  /** For a blocks field: the problems of the values inside its blocks. */
  blockErrors?: ServerError[] | undefined;
  /** For a blocks field inside a block: the list that has the block. */
  updateBlocks?: ChangeBlocks;
  /** For rich text: the open editor puts uploaded pictures into its text. */
  registerEditor: (insert: InsertPicture) => () => void;
}

const asText = (value: JsonValue | undefined) => (typeof value === "string" ? value : "");

const asList = (value: JsonValue | undefined): string[] => {
  if (Array.isArray(value)) {
    return value.filter((item): item is string => typeof item === "string");
  }
  return typeof value === "string" ? [value] : [];
};

function RequiredMark() {
  const { t } = useTranslation();

  return (
    <>
      <span aria-hidden="true" className="text-destructive">
        *
      </span>
      <span className="sr-only">({t("entry.required")})</span>
    </>
  );
}

interface Aria {
  id: string;
  "aria-describedby": string | undefined;
  "aria-invalid": true | undefined;
  "aria-required": true | undefined;
}

interface FrameProps {
  field: SchemaField;
  id: string;
  error: ServerError | undefined;
  hint?: string;
  /** The address of the entry that has the same value. */
  other?: string;
  /**
   * For a group of controls, and for the editor, which a label cannot name. A
   * list of blocks is a group whose error does not color the blocks.
   */
  as?: "label" | "group" | "list" | "text";
  children: (aria: Aria) => ReactNode;
}

/** The label, the help and the problem of one field. */
function Frame({ field, id, error, hint, other, as = "label", children }: FrameProps) {
  const { t } = useTranslation();
  const errorText = useFieldErrorText();
  const describedBy = [
    field.help && `${id}-help`,
    error && `${id}-error`,
    !error && hint && `${id}-hint`,
  ]
    .filter(Boolean)
    .join(" ");
  const aria: Aria = {
    id,
    "aria-describedby": describedBy || undefined,
    "aria-invalid": error ? true : undefined,
    "aria-required": field.required ? true : undefined,
  };
  const name = (
    <>
      <span className="wrap-anywhere">{field.label}</span>
      {field.required && <RequiredMark />}
    </>
  );
  const after = (
    <>
      {field.help && (
        <FieldDescription id={`${id}-help`} className="wrap-anywhere">
          {field.help}
        </FieldDescription>
      )}
      {!error && hint && (
        <p id={`${id}-hint`} className="text-sm text-muted-foreground">
          {hint}
        </p>
      )}
      {error && (
        <FieldError id={`${id}-error`}>
          {errorText(error, field)}
          {other && (
            <>
              {" "}
              <a href={other} target="_blank" rel="noreferrer" className="underline">
                {t("fieldError.openOther")}
              </a>
            </>
          )}
        </FieldError>
      )}
    </>
  );

  if (as === "group" || as === "list") {
    return (
      <fieldset
        id={id}
        tabIndex={-1}
        aria-describedby={aria["aria-describedby"]}
        className={cn(
          "min-w-0 space-y-2 rounded-sm",
          as === "group" && "data-invalid:text-destructive",
        )}
        data-invalid={error ? true : undefined}
      >
        <legend className="mb-2 flex gap-1 text-sm font-medium">{name}</legend>
        {children(aria)}
        {after}
      </fieldset>
    );
  }
  return (
    <Field data-invalid={error ? true : undefined}>
      {as === "text" ? (
        // oxlint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions -- The keyboard reaches the editor with Tab.
        <span
          id={`${id}-label`}
          className="flex w-fit gap-1 text-sm font-medium"
          onClick={() => document.getElementById(id)?.focus()}
        >
          {name}
        </span>
      ) : (
        <FieldLabel htmlFor={id}>{name}</FieldLabel>
      )}
      {children(aria)}
      {after}
    </Field>
  );
}

function useHint(field: SchemaField, value: JsonValue | undefined) {
  const { t } = useTranslation();
  const hint = hintFor(field, value);
  return hint && t(`fieldError.${hint.key}`, { limit: "limit" in hint ? hint.limit : "" });
}

/** A date or a date and time. The browser checks the parts itself. */
function DateControl({ field, id, value, error, onChange }: ControlProps & { id: string }) {
  const { t } = useTranslation();
  const time = field.settings.case === "dateTime";
  // The input keeps its own text, so that a part that is typed stays.
  const [initial] = useState(() => (time ? toLocalInput(value) : asText(value)));
  const [incomplete, setIncomplete] = useState(false);
  const zone = new Intl.DateTimeFormat().resolvedOptions().timeZone;

  return (
    <Frame
      field={field}
      id={id}
      error={error}
      hint={incomplete ? t("entry.incompleteDate") : undefined}
    >
      {(aria) => (
        <>
          <Input
            {...aria}
            type={time ? "datetime-local" : "date"}
            defaultValue={initial}
            className="w-fit max-w-full"
            onChange={(event) => {
              const input = event.target;
              if (input.validity.badInput) {
                return;
              }
              setIncomplete(false);
              onChange(time ? fromLocalInput(input.value) : input.value || null);
            }}
            onBlur={(event) => setIncomplete(event.target.validity.badInput)}
          />
          {time && <p className="text-sm text-muted-foreground">{t("entry.timeZone", { zone })}</p>}
        </>
      )}
    </Frame>
  );
}

function ManyChoices({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: SelectOption[];
  value: string[];
  onChange: (value: string[]) => void;
}) {
  const { t } = useTranslation();
  const [filter, setFilter] = useState("");
  // An option that is not in the list now stays until the user removes it.
  const known = new Set(options.map((option) => option.value));
  const all = [
    ...options,
    ...value
      .filter((item) => !known.has(item))
      .map((item) => ({ value: item, label: t("entry.removedOption", { value: item }) })),
  ];
  const shown = all.filter((option) =>
    option.label.toLocaleLowerCase().includes(filter.toLocaleLowerCase()),
  );

  return (
    <>
      {all.length > manyOptions && (
        <Input
          type="search"
          aria-label={t("entry.filterOptions", { field: label })}
          placeholder={t("entry.filterOptions", { field: label })}
          value={filter}
          onChange={(event) => setFilter(event.target.value)}
        />
      )}
      <div className={all.length > manyOptions ? "max-h-60 overflow-y-auto p-1" : "p-1"}>
        {shown.map((option) => (
          <label key={option.value} className="flex items-start gap-2 py-1 text-sm">
            <input
              type="checkbox"
              className="mt-0.5 size-4 shrink-0 accent-primary"
              checked={value.includes(option.value)}
              onChange={(event) => {
                const picked = event.target.checked
                  ? [...value, option.value]
                  : value.filter((item) => item !== option.value);
                // The order of the options, not the order of the clicks.
                onChange(all.map((o) => o.value).filter((item) => picked.includes(item)));
              }}
            />
            <span className="wrap-anywhere">{option.label}</span>
          </label>
        ))}
      </div>
    </>
  );
}

export function FieldControl(props: ControlProps) {
  const { field, locale, value, error, type, types, related } = props;
  const { onChange, onSelect, onRemakeSlug } = props;
  const { t } = useTranslation();
  const id = controlId(locale, field.id, props.blockId);
  const hint = useHint(field, value);
  const { settings } = field;
  const text = (next: string) => onChange(next === "" ? null : next);
  const home = homePath(useScope());
  const other = error?.entryId ? `${home}/content/${type.name}/${error.entryId}` : undefined;
  const common = { field, id, error, hint, other };

  switch (settings.case) {
    case "longText":
      return (
        <Frame {...common}>
          {(aria) => (
            <Textarea {...aria} value={asText(value)} onChange={(e) => text(e.target.value)} />
          )}
        </Frame>
      );
    case "slug": {
      const source = type.fields.find(
        (item) => !item.hidden && item.name === settings.value.sourceField,
      );
      return (
        <Frame {...common}>
          {(aria) => (
            <div className="flex flex-wrap gap-2">
              <Input
                {...aria}
                className="min-w-40 flex-1"
                autoCapitalize="none"
                spellCheck={false}
                value={asText(value)}
                onChange={(e) => text(e.target.value)}
              />
              {source && (
                <Button
                  type="button"
                  variant="outline"
                  className="h-auto min-h-8 max-w-full shrink py-1 whitespace-normal"
                  onClick={onRemakeSlug}
                >
                  {t("entry.remakeSlug", { field: source.label })}
                </Button>
              )}
            </div>
          )}
        </Frame>
      );
    }
    case "integer":
    case "decimal":
      return (
        <Frame {...common}>
          {(aria) => (
            <Input
              {...aria}
              inputMode={settings.case === "integer" ? "numeric" : "decimal"}
              value={asText(value)}
              onChange={(e) => text(e.target.value)}
            />
          )}
        </Frame>
      );
    case "boolean": {
      const choices = [
        { label: t("entry.yes"), value: true },
        { label: t("entry.no"), value: false },
        ...(field.required ? [] : [{ label: t("entry.noValue"), value: null }]),
      ];
      return (
        <Frame {...common} as="group">
          {() => (
            <div className="flex flex-wrap gap-4">
              {choices.map((choice) => (
                <label key={choice.label} className="flex items-center gap-2 text-sm">
                  <input
                    type="radio"
                    name={id}
                    className="size-4 accent-primary"
                    checked={(value ?? null) === choice.value}
                    onChange={() => onChange(choice.value)}
                  />
                  {choice.label}
                </label>
              ))}
            </div>
          )}
        </Frame>
      );
    }
    case "date":
    case "dateTime":
      return <DateControl {...props} id={id} />;
    case "select": {
      const { options, multiple } = settings.value;
      if (multiple) {
        return (
          <Frame {...common} as="group">
            {() => (
              <ManyChoices
                label={field.label}
                options={options}
                value={asList(value)}
                onChange={(next) => onChange(next.length > 0 ? next : null)}
              />
            )}
          </Frame>
        );
      }
      const current = asText(value);
      const removed = current && !options.some((option) => option.value === current);
      return (
        <Frame {...common}>
          {(aria) => (
            <NativeSelect
              {...aria}
              className="w-full"
              value={current}
              onChange={(e) => text(e.target.value)}
            >
              <NativeSelectOption value="">{t("entry.selectNone")}</NativeSelectOption>
              {options.map((option) => (
                <NativeSelectOption key={option.value} value={option.value}>
                  {option.label}
                </NativeSelectOption>
              ))}
              {removed && (
                <NativeSelectOption value={current}>
                  {t("entry.removedOption", { value: current })}
                </NativeSelectOption>
              )}
            </NativeSelect>
          )}
        </Frame>
      );
    }
    case "relation": {
      const { targetTypeId, multiple } = settings.value;
      return (
        <Frame {...common} as="group">
          {() => (
            <RelationControl
              label={field.label}
              typeId={targetTypeId}
              multiple={multiple}
              target={types.find((item) => item.id === targetTypeId)}
              value={asList(value)}
              related={related}
              onSelect={onSelect}
              onChange={(next) => onChange(multiple && next.length > 0 ? next : (next[0] ?? null))}
            />
          )}
        </Frame>
      );
    }
    case "media": {
      const { multiple, kinds } = settings.value;
      return (
        <Frame {...common} as="group">
          {() => (
            <Suspense fallback={<Loading />}>
              <MediaControl
                label={field.label}
                multiple={multiple}
                kinds={kinds}
                value={asList(value)}
                assets={props.assets}
                locale={props.formLocale.code}
                localeName={props.formLocale.name}
                onSelect={props.onSelectAsset}
                uploads={props.uploads}
                notTaken={props.notTaken}
                onUpload={props.onUpload}
                onChange={(next) =>
                  onChange(multiple && next.length > 0 ? next : (next[0] ?? null))
                }
              />
            </Suspense>
          )}
        </Frame>
      );
    }
    case "richText":
      return (
        <Frame {...common} as="text">
          {(aria) => (
            <Suspense fallback={<Loading />}>
              <RichTextEditor
                id={id}
                labelledBy={`${id}-label`}
                field={field.label}
                describedBy={aria["aria-describedby"]}
                invalid={aria["aria-invalid"]}
                required={aria["aria-required"]}
                value={value}
                onChange={onChange}
                assets={props.assets}
                locale={props.formLocale.code}
                localeName={props.formLocale.name}
                uploads={props.uploads}
                notTaken={props.notTaken}
                onUpload={props.onUpload}
                onSelectAsset={props.onSelectAsset}
                register={props.registerEditor}
              />
            </Suspense>
          )}
        </Frame>
      );
    case "blocks":
      return (
        <Frame {...common} as="list">
          {() => (
            <Suspense fallback={<Loading />}>
              <BlocksControl
                field={field}
                locale={locale}
                value={value}
                errors={props.blockErrors}
                inner={
                  props.blockId && props.updateBlocks
                    ? { block: props.blockId, update: props.updateBlocks }
                    : undefined
                }
              />
            </Suspense>
          )}
        </Frame>
      );
    case "text":
    case undefined:
      return (
        <Frame {...common}>
          {(aria) => (
            <Input {...aria} value={asText(value)} onChange={(e) => text(e.target.value)} />
          )}
        </Frame>
      );
  }
}

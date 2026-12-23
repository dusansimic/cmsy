import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { DialogButtons, ModalDialog, type ReturnFocus } from "@/components/dialogs";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldLabel } from "@/components/ui/field";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import type { AssetKind } from "@/gen/cmsy/v1/media_pb";
import { type ContentType, TextFormat } from "@/gen/cmsy/v1/schema_pb";
import { apiName } from "@/lib/slug";
import { assetKinds, kindKey } from "../media/asset-kinds";
import {
  apiNamePattern,
  decimalPattern,
  type FieldKind,
  fieldKinds,
  type FieldState,
  isInt64,
  isLarger,
  isText,
  isVisibleText,
  kindsFor,
  newField,
  reservedFieldNames,
} from "./type-state";

// crypto.randomUUID needs https, and a self-hosted server can use http.
let added = 0;

const formats = [TextFormat.UNSPECIFIED, TextFormat.EMAIL, TextFormat.URL] as const;

const toFormat = (value: string): TextFormat =>
  formats.find((format) => String(format) === value) ?? TextFormat.UNSPECIFIED;

function KindChooser({ onSelect }: { onSelect: (kind: FieldKind) => void }) {
  const { t } = useTranslation();

  return (
    <ul aria-label={t("fieldDialog.kinds")} className="space-y-2">
      {fieldKinds.map((kind) => (
        <li key={kind} className="group relative rounded-lg border px-3 py-2 hover:bg-muted">
          {/* The name of the button is its visible text (WCAG 2.5.3), so the
              description is outside. The "after" element makes all of the card
              clickable, and it shows the focus. */}
          <button
            type="button"
            aria-describedby={`kind-${kind}-text`}
            className="block w-full text-left font-medium after:absolute after:inset-0 after:rounded-lg focus-visible:outline-none! focus-visible:after:outline-2 focus-visible:after:outline-offset-2 focus-visible:after:outline-foreground"
            onClick={() => onSelect(kind)}
          >
            {t(`fieldKinds.${kind}.name`)}
          </button>
          <span
            id={`kind-${kind}-text`}
            className="block text-muted-foreground group-hover:text-foreground"
          >
            {t(`fieldKinds.${kind}.text`)}
          </span>
        </li>
      ))}
    </ul>
  );
}

/** The value of a select is text, but the format is a number. */
function FormatSelect({
  value,
  onChange,
}: {
  value: TextFormat;
  onChange: (value: TextFormat) => void;
}) {
  const { t } = useTranslation();
  const id = useId();

  return (
    <Field>
      <FieldLabel htmlFor={id}>{t("fieldDialog.format")}</FieldLabel>
      <NativeSelect
        id={id}
        className="w-full"
        value={String(value)}
        onChange={(event) => onChange(toFormat(event.target.value))}
      >
        <NativeSelectOption value={String(TextFormat.UNSPECIFIED)}>
          {t("fieldDialog.formatNone")}
        </NativeSelectOption>
        <NativeSelectOption value={String(TextFormat.EMAIL)}>
          {t("fieldDialog.formatEmail")}
        </NativeSelectOption>
        <NativeSelectOption value={String(TextFormat.URL)}>
          {t("fieldDialog.formatUrl")}
        </NativeSelectOption>
      </NativeSelect>
    </Field>
  );
}

/** The kinds of files of a media field. */
function AcceptedKinds({
  value,
  onChange,
}: {
  value: AssetKind[];
  onChange: (value: AssetKind[]) => void;
}) {
  const { t } = useTranslation();
  const help = useId();

  return (
    <fieldset aria-describedby={help} className="space-y-2">
      <legend className="mb-2 font-medium">{t("fieldDialog.accepts")}</legend>
      {assetKinds.map((kind) => (
        <label key={kind} className="flex items-center gap-2">
          <input
            type="checkbox"
            className="size-4 accent-primary"
            checked={value.includes(kind)}
            onChange={(event) =>
              // Always in the same order, so that a change and its undo are equal.
              onChange(
                assetKinds.filter((other) =>
                  other === kind ? event.target.checked : value.includes(other),
                ),
              )
            }
          />
          {t(`media.kinds.${kindKey(kind)}`)}
        </label>
      ))}
      <p id={help} className="text-muted-foreground">
        {t("fieldDialog.acceptsHelp")}
      </p>
    </fieldset>
  );
}

interface Props {
  /** Undefined for a new field. */
  field: FieldState | undefined;
  /** The field as the server has it. Undefined for a field that is not saved. */
  saved: FieldState | undefined;
  /** All fields of the type. */
  fields: FieldState[];
  /** All content types of the tenant. */
  types: ContentType[];
  newType: boolean;
  onSave: (field: FieldState) => void;
  onClose: () => void;
  returnFocus: ReturnFocus;
}

export function FieldDialog({
  field,
  saved,
  fields,
  types,
  newType,
  onSave,
  onClose,
  returnFocus,
}: Props) {
  const { t } = useTranslation();
  const validators = useValidators();
  const server = useServerError();
  const [initial] = useState(() => field ?? newField(`new-${++added}`));
  const [choosing, setChoosing] = useState(!field);
  // The API name of a new field follows the label until the user changes it.
  const madeName = useRef(field ? undefined : "");
  const body = useRef<HTMLDivElement>(null);
  const others = fields.filter((other) => other.key !== initial.key);

  const form = useAppForm({
    defaultValues: initial,
    validationLogic,
    onSubmit: ({ value }) => onSave(value),
  });

  // The button of the chosen kind is gone. The focus goes to the first input.
  const chose = useRef(false);
  useEffect(() => {
    if (!choosing && chose.current) {
      chose.current = false;
      body.current?.querySelector("input")?.focus();
    }
  }, [choosing]);

  const name = ({ value }: { value: string }) => {
    if (!apiNamePattern.test(value)) {
      return t("validation.apiName");
    }
    // A saved field keeps its name, also if the list got longer later.
    if (value !== saved?.name && reservedFieldNames.has(value)) {
      return t("errors.reason.NAME_RESERVED", { subject: value });
    }
    const taken = others.some((other) => !other.deleted && other.name === value);
    return taken ? t("validation.fieldNameTaken") : undefined;
  };
  const maxLength =
    (max: number) =>
    ({ value }: { value: string }) =>
      value === "" || (/^[0-9]+$/.test(value) && Number(value) >= 1 && Number(value) <= max)
        ? undefined
        : t("validation.wholeNumber", { min: 1, max });
  const bound =
    (kind: FieldKind, min?: string) =>
    ({ value }: { value: string }) => {
      if (value === "") {
        return undefined;
      }
      if (kind === "integer") {
        if (!isInt64(value)) {
          return t("validation.integer");
        }
        return min && isInt64(min) && BigInt(min) > BigInt(value)
          ? t("validation.maxBelowMin")
          : undefined;
      }
      if (!decimalPattern.test(value)) {
        return t("validation.decimal");
      }
      return min && decimalPattern.test(min) && isLarger(min, value)
        ? t("validation.maxBelowMin")
        : undefined;
    };
  const optionValue = ({ value }: { value: string }) => {
    if (/\p{Cc}/u.test(value)) {
      return t("validation.controlCharacter");
    }
    const same = form.state.values.options.filter((option) => option.value === value).length;
    return validators.text(100)({ value }) ?? (same > 1 ? t("validation.optionTaken") : undefined);
  };

  const title = field
    ? t("fieldDialog.editTitle", { field: field.label })
    : t("fieldDialog.addTitle");

  return (
    <ModalDialog
      title={title}
      description={choosing ? t("fieldDialog.chooseKind") : undefined}
      onClose={onClose}
      returnFocus={returnFocus}
    >
      {choosing ? (
        <>
          <KindChooser
            onSelect={(kind) => {
              form.setFieldValue("kind", kind);
              chose.current = true;
              setChoosing(false);
            }}
          />
          <DialogButtons onCancel={onClose}>{null}</DialogButtons>
        </>
      ) : (
        <div ref={body}>
          <form.AppForm>
            <form.Form server={server}>
              <form.Subscribe selector={(state) => state.values.kind}>
                {(kind) => {
                  const kinds = kindsFor(saved);
                  if (!saved) {
                    return (
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <p>
                          <span className="font-medium">{t(`fieldKinds.${kind}.name`)}</span>
                          {". "}
                          <span className="text-muted-foreground">
                            {t(`fieldKinds.${kind}.text`)}
                          </span>
                        </p>
                        {!field && (
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={() => setChoosing(true)}
                          >
                            {t("fieldDialog.changeKind")}
                          </Button>
                        )}
                      </div>
                    );
                  }
                  return kinds.length > 1 ? (
                    <form.AppField name="kind">
                      {(control) => (
                        <control.SelectField
                          label={t("fieldDialog.kind")}
                          help={t("fieldDialog.kindHelp")}
                          options={kinds.map((value) => ({
                            value,
                            label: t(`fieldKinds.${value}.name`),
                          }))}
                        />
                      )}
                    </form.AppField>
                  ) : (
                    <p>
                      <span className="font-medium">{t("fieldDialog.kind")}:</span>{" "}
                      {t(`fieldKinds.${kind}.name`)}
                    </p>
                  );
                }}
              </form.Subscribe>
              <form.AppField
                name="label"
                validators={{ onDynamic: validators.text(100) }}
                listeners={{
                  onChange: ({ value }) => {
                    if (form.getFieldValue("name") === madeName.current) {
                      madeName.current = apiName(value);
                      form.setFieldValue("name", madeName.current);
                    }
                  },
                }}
              >
                {(control) => (
                  <control.TextField label={t("types.label")} autoComplete="off" required />
                )}
              </form.AppField>
              <form.AppField name="name" validators={{ onDynamic: name }}>
                {(control) => (
                  <control.TextField
                    label={t("types.apiName")}
                    help={t("types.apiNameHelp")}
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    className="font-mono"
                    required
                  />
                )}
              </form.AppField>
              <form.Subscribe selector={(state) => state.values.name}>
                {(value) =>
                  saved &&
                  value !== saved.name && (
                    <Alert>
                      <AlertTitle>{t("types.renameWarningTitle")}</AlertTitle>
                      <AlertDescription className="wrap-anywhere">
                        {t("types.renameWarning", { name: saved.name })}
                      </AlertDescription>
                    </Alert>
                  )
                }
              </form.Subscribe>
              <form.AppField name="help" validators={{ onDynamic: validators.optionalText(500) }}>
                {(control) => (
                  <control.TextField
                    label={t("fieldDialog.help")}
                    help={t("fieldDialog.helpHelp")}
                    autoComplete="off"
                  />
                )}
              </form.AppField>
              <form.AppField name="required">
                {(control) => (
                  <control.CheckboxField
                    label={t("fieldDialog.required")}
                    help={
                      initial.hidden
                        ? t("fieldDialog.requiredHidden")
                        : t("fieldDialog.requiredHelp")
                    }
                  />
                )}
              </form.AppField>
              <form.AppField name="translated">
                {(control) => (
                  <control.CheckboxField
                    label={t("fieldDialog.translated")}
                    help={t("fieldDialog.translatedHelp")}
                  />
                )}
              </form.AppField>
              <form.Subscribe selector={(state) => state.values.kind}>
                {(kind) => {
                  switch (kind) {
                    case "text":
                      return (
                        <>
                          <form.AppField
                            name="maxLength"
                            validators={{ onDynamic: maxLength(500) }}
                          >
                            {(control) => (
                              <control.TextField
                                label={t("fieldDialog.maxLength")}
                                help={t("fieldDialog.maxLengthHelp", { max: 500 })}
                                inputMode="numeric"
                                autoComplete="off"
                              />
                            )}
                          </form.AppField>
                          <form.AppField
                            name="pattern"
                            validators={{ onDynamic: validators.optionalText(200) }}
                          >
                            {(control) => (
                              <control.TextField
                                label={t("fieldDialog.pattern")}
                                help={t("fieldDialog.patternHelp")}
                                autoComplete="off"
                                autoCapitalize="none"
                                spellCheck={false}
                                className="font-mono"
                              />
                            )}
                          </form.AppField>
                          <form.Field name="format">
                            {(control) => (
                              <FormatSelect
                                value={control.state.value}
                                onChange={control.handleChange}
                              />
                            )}
                          </form.Field>
                          <form.AppField name="unique">
                            {(control) => (
                              <control.CheckboxField
                                label={t("fieldDialog.unique")}
                                help={t("fieldDialog.uniqueHelp")}
                              />
                            )}
                          </form.AppField>
                        </>
                      );
                    case "longText":
                      return (
                        <>
                          {saved?.kind === "text" && (
                            <p className="text-muted-foreground">{t("fieldDialog.toLongText")}</p>
                          )}
                          <form.AppField
                            name="maxLength"
                            validators={{ onDynamic: maxLength(100_000) }}
                          >
                            {(control) => (
                              <control.TextField
                                label={t("fieldDialog.maxLength")}
                                help={t("fieldDialog.maxLengthHelp", { max: 100_000 })}
                                inputMode="numeric"
                                autoComplete="off"
                              />
                            )}
                          </form.AppField>
                        </>
                      );
                    case "slug":
                      return (
                        <form.AppField name="source">
                          {(control) => (
                            <control.SelectField
                              label={t("fieldDialog.source")}
                              help={t("fieldDialog.sourceHelp")}
                              options={[
                                { value: "", label: t("fieldDialog.noSource") },
                                ...others
                                  .filter(
                                    (other) =>
                                      isVisibleText(other) ||
                                      (isText(other) && other.key === initial.source),
                                  )
                                  .map((other) => ({ value: other.key, label: other.label })),
                              ]}
                            />
                          )}
                        </form.AppField>
                      );
                    case "integer":
                    case "decimal":
                      return (
                        <>
                          <form.AppField name="min" validators={{ onDynamic: bound(kind) }}>
                            {(control) => (
                              <control.TextField
                                label={t("fieldDialog.min")}
                                help={t("fieldDialog.noLimit")}
                                autoComplete="off"
                              />
                            )}
                          </form.AppField>
                          <form.AppField
                            name="max"
                            validators={{
                              onDynamic: ({ value }) =>
                                bound(kind, form.state.values.min)({ value }),
                            }}
                          >
                            {(control) => (
                              <control.TextField
                                label={t("fieldDialog.max")}
                                help={t("fieldDialog.noLimit")}
                                autoComplete="off"
                              />
                            )}
                          </form.AppField>
                        </>
                      );
                    case "select":
                      return (
                        <>
                          <form.Field name="options" mode="array">
                            {(list) => (
                              <fieldset className="space-y-3">
                                <legend className="mb-2 font-medium">
                                  {t("fieldDialog.options")}
                                </legend>
                                {list.state.value.map((_, index) => {
                                  const number = index + 1;
                                  return (
                                    // Options have no ID. The index is their place in the form.
                                    <div key={index} className="flex flex-wrap items-start gap-2">
                                      <div className="min-w-24 flex-1">
                                        <form.AppField
                                          name={`options[${index}].value`}
                                          validators={{ onDynamic: optionValue }}
                                        >
                                          {(control) => (
                                            <control.TextField
                                              label={t("fieldDialog.optionValue", { number })}
                                              autoComplete="off"
                                              autoCapitalize="none"
                                              spellCheck={false}
                                            />
                                          )}
                                        </form.AppField>
                                      </div>
                                      <div className="min-w-24 flex-1">
                                        <form.AppField
                                          name={`options[${index}].label`}
                                          validators={{ onDynamic: validators.text(100) }}
                                        >
                                          {(control) => (
                                            <control.TextField
                                              label={t("fieldDialog.optionLabel", { number })}
                                              autoComplete="off"
                                            />
                                          )}
                                        </form.AppField>
                                      </div>
                                      <Button
                                        type="button"
                                        variant="ghost"
                                        size="sm"
                                        className="mt-7"
                                        aria-label={t("fieldDialog.removeOptionName", { number })}
                                        disabled={list.state.value.length === 1}
                                        onClick={() => list.removeValue(index)}
                                      >
                                        {t("fieldList.remove")}
                                      </Button>
                                    </div>
                                  );
                                })}
                                <Button
                                  type="button"
                                  variant="outline"
                                  size="sm"
                                  disabled={list.state.value.length >= 200}
                                  onClick={() => list.pushValue({ value: "", label: "" })}
                                >
                                  {t("fieldDialog.addOption")}
                                </Button>
                              </fieldset>
                            )}
                          </form.Field>
                          <form.AppField name="multiple">
                            {(control) => (
                              <control.CheckboxField
                                label={t("fieldDialog.multipleOptions")}
                                help={t("fieldDialog.multipleOptionsHelp")}
                                disabled={saved?.multiple}
                              />
                            )}
                          </form.AppField>
                        </>
                      );
                    case "relation": {
                      const targets = types.filter(
                        (type) => !type.hidden || type.id === saved?.target,
                      );
                      return (
                        <>
                          <form.AppField
                            name="target"
                            validators={{ onDynamic: validators.required }}
                          >
                            {(control) => (
                              <control.SelectField
                                label={t("fieldDialog.target")}
                                help={
                                  saved
                                    ? t("fieldDialog.targetFixed")
                                    : newType
                                      ? t("fieldDialog.targetNewType")
                                      : undefined
                                }
                                disabled={saved !== undefined}
                                options={[
                                  { value: "", label: t("fieldDialog.noTarget") },
                                  ...targets.map((type) => ({
                                    value: type.id,
                                    label: type.label,
                                  })),
                                ]}
                              />
                            )}
                          </form.AppField>
                          <form.AppField name="multiple">
                            {(control) => (
                              <control.CheckboxField
                                label={t("fieldDialog.multipleEntries")}
                                help={t("fieldDialog.multipleEntriesHelp")}
                                disabled={saved !== undefined}
                              />
                            )}
                          </form.AppField>
                        </>
                      );
                    }
                    case "media":
                      return (
                        <>
                          <form.AppField name="multiple">
                            {(control) => (
                              <control.CheckboxField
                                label={t("fieldDialog.multipleFiles")}
                                help={t("fieldDialog.multipleEntriesHelp")}
                                disabled={saved !== undefined}
                              />
                            )}
                          </form.AppField>
                          <form.Field name="accepts">
                            {(control) => (
                              <AcceptedKinds
                                value={control.state.value}
                                onChange={control.handleChange}
                              />
                            )}
                          </form.Field>
                        </>
                      );
                    case "richText":
                    case "boolean":
                    case "date":
                    case "dateTime":
                    default:
                      return null;
                  }
                }}
              </form.Subscribe>
              <DialogButtons onCancel={onClose}>
                <form.SubmitButton>
                  {field ? t("fieldDialog.update") : t("fieldDialog.add")}
                </form.SubmitButton>
              </DialogButtons>
            </form.Form>
          </form.AppForm>
        </div>
      )}
    </ModalDialog>
  );
}

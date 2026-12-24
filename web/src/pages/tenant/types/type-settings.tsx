import { type ReactNode, useId } from "react";
import { useTranslation } from "react-i18next";
import { useScope } from "@/api/scope-context";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { ContentTypeKind } from "@/gen/cmsy/v1/schema_pb";
import { type Editor, isVisibleText, titleField, type TypeAction } from "./type-state";

export interface SettingsErrors {
  label?: string;
  name?: string;
  previewUrl?: string;
}

interface Control {
  id: string;
  "aria-invalid": true | undefined;
  "aria-describedby": string | undefined;
}

/** A control with its label, help and error. */
function Row({
  label,
  help,
  error,
  children,
}: {
  label: string;
  help?: string;
  error?: string;
  children: (control: Control) => ReactNode;
}) {
  const id = useId();
  const describedBy = [help ? `${id}-help` : "", error ? `${id}-error` : ""]
    .filter(Boolean)
    .join(" ");

  return (
    <Field data-invalid={error ? true : undefined}>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      {children({
        id,
        "aria-invalid": error ? true : undefined,
        "aria-describedby": describedBy || undefined,
      })}
      {help && (
        // The help can have a long address, which must not make the page wider.
        <FieldDescription id={`${id}-help`} className="wrap-anywhere">
          {help}
        </FieldDescription>
      )}
      {error && <FieldError id={`${id}-error`}>{error}</FieldError>}
    </Field>
  );
}

function Check({
  label,
  help,
  checked,
  disabled,
  onChange,
}: {
  label: string;
  help: ReactNode;
  checked: boolean;
  disabled?: boolean;
  onChange: (checked: boolean) => void;
}) {
  const id = useId();

  return (
    <div className="space-y-1">
      <div className="flex items-start gap-2">
        <input
          id={id}
          type="checkbox"
          className="mt-0.5 size-4 shrink-0 accent-primary"
          checked={checked}
          disabled={disabled}
          aria-describedby={`${id}-help`}
          onChange={(event) => onChange(event.target.checked)}
        />
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
      </div>
      <FieldDescription id={`${id}-help`} className="pl-6">
        {help}
      </FieldDescription>
    </div>
  );
}

interface Props {
  editor: Editor;
  dispatch: (action: TypeAction) => void;
  errors: SettingsErrors;
  isAdmin: boolean;
}

export function TypeSettings({ editor, dispatch, errors, isAdmin }: Props) {
  const { t } = useTranslation();
  const { saved, edit } = editor;
  const { tenant } = useScope();
  const set = (values: Extract<TypeAction, { type: "set" }>["values"]) =>
    dispatch({ type: "set", values });
  // Only an admin can turn it on. Keeping the saved value is no change.
  const publicLocked = !isAdmin && !saved?.public;
  // A block type has no entries, so it has no address and is never public.
  const isBlock = edit.kind === ContentTypeKind.BLOCK;

  return (
    <div className="max-w-lg space-y-5">
      <Row label={t("types.label")} error={errors.label}>
        {(control) => (
          <Input
            {...control}
            required
            autoComplete="off"
            value={edit.label}
            onChange={(event) => set({ label: event.target.value })}
          />
        )}
      </Row>
      <Row label={t("types.apiName")} help={t("types.apiNameHelp")} error={errors.name}>
        {(control) => (
          <Input
            {...control}
            required
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            className="font-mono"
            value={edit.name}
            onChange={(event) => set({ name: event.target.value })}
          />
        )}
      </Row>
      {/* This element stays in the page, so that screen readers announce the warning. */}
      {/* oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- <output> cannot contain blocks. */}
      <div role="status" className="empty:hidden">
        {saved && edit.name !== saved.name && (
          <Alert role="note">
            <AlertTitle>{t("types.renameWarningTitle")}</AlertTitle>
            <AlertDescription className="wrap-anywhere">
              {t("types.renameWarning", { name: saved.name })}
            </AlertDescription>
          </Alert>
        )}
      </div>
      {saved || isBlock ? (
        <div className="space-y-1 text-sm">
          <p className="font-medium">{t("types.kind")}</p>
          <p className="text-muted-foreground">
            {t(
              isBlock
                ? "types.block"
                : edit.kind === ContentTypeKind.SINGLE
                  ? "types.single"
                  : "types.collection",
            )}
          </p>
        </div>
      ) : (
        <Row label={t("types.kind")} help={t("types.kindHelp")}>
          {(control) => (
            <NativeSelect
              {...control}
              className="w-full"
              value={String(edit.kind)}
              onChange={(event) =>
                set({
                  kind:
                    event.target.value === String(ContentTypeKind.SINGLE)
                      ? ContentTypeKind.SINGLE
                      : ContentTypeKind.COLLECTION,
                })
              }
            >
              <NativeSelectOption value={String(ContentTypeKind.COLLECTION)}>
                {t("types.collectionOption")}
              </NativeSelectOption>
              <NativeSelectOption value={String(ContentTypeKind.SINGLE)}>
                {t("types.singleOption")}
              </NativeSelectOption>
            </NativeSelect>
          )}
        </Row>
      )}
      <Row
        label={t("types.titleField")}
        help={t(isBlock ? "types.blockTitleFieldHelp" : "types.titleFieldHelp")}
      >
        {(control) => (
          <NativeSelect
            {...control}
            className="w-full"
            value={titleField(edit)?.key ?? ""}
            onChange={(event) => set({ titleKey: event.target.value })}
          >
            <NativeSelectOption value="">{t("types.noTitleField")}</NativeSelectOption>
            {edit.fields.filter(isVisibleText).map((field) => (
              <NativeSelectOption key={field.key} value={field.key}>
                {field.label}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        )}
      </Row>
      {!isBlock && (
        <>
          <Row
            label={t("types.previewUrl")}
            help={t("types.previewUrlHelp")}
            error={errors.previewUrl}
          >
            {(control) => (
              <Input
                {...control}
                type="url"
                autoComplete="off"
                value={edit.previewUrl}
                onChange={(event) => set({ previewUrl: event.target.value })}
              />
            )}
          </Row>
          <Check
            label={t("types.public")}
            help={
              <>
                {t("types.publicHelp")}
                {publicLocked && ` ${t("types.publicAdminOnly")}`}
                {saved && (
                  <span className="mt-1 block wrap-anywhere">
                    {t("types.apiAddress")}{" "}
                    <code>{`${window.location.origin}/api/v1/${tenant}/content/${saved.name}`}</code>
                  </span>
                )}
              </>
            }
            checked={edit.public}
            disabled={publicLocked}
            onChange={(checked) => set({ public: checked })}
          />
        </>
      )}
      <Check
        label={t("types.hidden")}
        help={t(isBlock ? "types.blockHiddenHelp" : "types.hiddenHelp")}
        checked={edit.hidden}
        onChange={(hidden) => set({ hidden })}
      />
    </div>
  );
}

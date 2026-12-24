import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useTranslation } from "react-i18next";
import { DialogButtons, ModalDialog, type ReturnFocus } from "@/components/dialogs";
import { useAppForm, useServerError, validationLogic } from "@/components/form";
import { LoadError, Loading } from "@/components/query-state";
import { Button } from "@/components/ui/button";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { type ContentType, ContentTypeKind, SchemaService } from "@/gen/cmsy/v1/schema_pb";

interface Props {
  type: ContentType;
  onDeleted: () => Promise<unknown>;
  onClose: () => void;
  returnFocus: ReturnFocus;
}

export function DeleteTypeDialog({ type, onDeleted, onClose, returnFocus }: Props) {
  const { t } = useTranslation();
  const server = useServerError();
  const remove = useMutation(SchemaService.method.deleteContentType);
  // Each opening reads the numbers again.
  const plan = useQuery(SchemaService.method.planTypeDeletion, { typeId: type.id }, { gcTime: 0 });

  const form = useAppForm({
    defaultValues: { confirmName: "" },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(
        async () => {
          await remove.mutateAsync({ typeId: type.id, confirmName: value.confirmName });
          await onDeleted();
        },
        { [ErrorReason.NAME_MISMATCH]: "confirmName" },
      );
    },
  });

  const block = type.kind === ContentTypeKind.BLOCK;

  const content = () => {
    if (!plan.data) {
      return plan.isError ? <LoadError error={plan.error} onRetry={plan.refetch} /> : <Loading />;
    }
    const { entryCount, usedBy } = plan.data;
    if (usedBy.length > 0) {
      return (
        <>
          <p>{t(block ? "types.deleteBlockUsed" : "types.deleteUsed")}</p>
          <ul className="list-disc pl-5 wrap-anywhere">
            {usedBy.map((use) => (
              <li key={`${use.typeName}.${use.fieldName}`}>
                {t("types.deleteUse", { field: use.fieldLabel, type: use.typeLabel })}
              </li>
            ))}
          </ul>
          <div className="flex justify-end">
            <Button onClick={onClose}>{t("common.close")}</Button>
          </div>
        </>
      );
    }
    // Stored blocks stay, so entries with such blocks keep the type.
    if (block && entryCount > 0n) {
      return (
        <>
          <p>{t("types.deleteBlockEntries", { count: Number(entryCount) })}</p>
          <div className="flex justify-end">
            <Button onClick={onClose}>{t("common.close")}</Button>
          </div>
        </>
      );
    }
    return (
      <>
        <p>
          {block
            ? t("types.deleteNoBlocks")
            : t("types.deleteEntries", { count: Number(entryCount) })}
        </p>
        <form.AppForm>
          <form.Form server={server}>
            <form.FormError />
            <form.AppField
              name="confirmName"
              validators={{
                onDynamic: ({ value }) =>
                  value === type.name ? undefined : t("errors.reason.NAME_MISMATCH"),
              }}
            >
              {(field) => (
                <field.TextField
                  label={t("types.deleteConfirm", { name: type.name })}
                  autoComplete="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  required
                />
              )}
            </form.AppField>
            <DialogButtons onCancel={onClose}>
              <form.SubmitButton variant="destructive">{t("types.delete")}</form.SubmitButton>
            </DialogButtons>
          </form.Form>
        </form.AppForm>
      </>
    );
  };

  return (
    <ModalDialog
      title={t("types.deleteTitle", { label: type.label })}
      description={t("types.deleteText")}
      onClose={onClose}
      returnFocus={returnFocus}
    >
      {content()}
    </ModalDialog>
  );
}

import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { CopyField } from "@/components/copy-field";
import { DataTable } from "@/components/data-table";
import { ConfirmDialog, DialogButtons, ModalDialog, returnFocusTo } from "@/components/dialogs";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { LoadError, Loading } from "@/components/query-state";
import { Button } from "@/components/ui/button";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { type Invite, UserService } from "@/gen/cmsy/v1/users_pb";
import { formatDateTime, toDate } from "@/lib/format";
import { toRole, useLabels } from "@/lib/labels";
import { useNoticeStore } from "@/stores/notices";

function InviteDialog({ onClose, button }: { onClose: () => void; button: HTMLElement }) {
  const { t } = useTranslation();
  const labels = useLabels();
  const queryClient = useQueryClient();
  const validators = useValidators();
  const server = useServerError();
  // The link is a secret. It is only in the state of this dialog.
  const invite = useMutation(UserService.method.inviteUser);

  const form = useAppForm({
    defaultValues: { email: "", name: "", role: String(Role.WRITER) },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(
        async () => {
          await invite.mutateAsync({
            email: value.email.trim(),
            name: value.name.trim(),
            role: toRole(value.role),
          });
          await queryClient.invalidateQueries();
        },
        { [ErrorReason.EMAIL_TAKEN]: "email" },
      );
    },
  });

  if (invite.data) {
    return (
      <ModalDialog
        title={t("invites.readyTitle", { email: invite.data.invite?.email ?? "" })}
        description={t("invites.once")}
        onClose={onClose}
        returnFocus={returnFocusTo(button)}
      >
        <CopyField label={t("invites.linkLabel")} value={invite.data.link} />
        <div className="flex justify-end">
          <Button onClick={onClose}>{t("common.done")}</Button>
        </div>
      </ModalDialog>
    );
  }
  return (
    <ModalDialog
      title={t("invites.dialogTitle")}
      description={t("invites.dialogText")}
      onClose={onClose}
      returnFocus={returnFocusTo(button)}
    >
      <form.AppForm>
        <form.Form server={server}>
          <form.FormError />
          <form.AppField name="email" validators={{ onDynamic: validators.email }}>
            {(field) => (
              // Not the address of the person who fills the form.
              <field.TextField
                label={t("fields.email")}
                type="email"
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                required
              />
            )}
          </form.AppField>
          <form.AppField name="name" validators={{ onDynamic: validators.optionalText(200) }}>
            {(field) => (
              <field.TextField
                label={t("fields.name")}
                help={t("invites.nameHelp")}
                autoComplete="off"
              />
            )}
          </form.AppField>
          <form.AppField name="role">
            {(field) => <field.SelectField label={t("fields.role")} options={labels.roleOptions} />}
          </form.AppField>
          <DialogButtons onCancel={onClose}>
            <form.SubmitButton>{t("invites.create")}</form.SubmitButton>
          </DialogButtons>
        </form.Form>
      </form.AppForm>
    </ModalDialog>
  );
}

export function InviteButton() {
  const { t } = useTranslation();
  const [button, setButton] = useState<HTMLElement>();

  return (
    <>
      <Button onClick={(event) => setButton(event.currentTarget)}>{t("users.invite")}</Button>
      {button && <InviteDialog button={button} onClose={() => setButton(undefined)} />}
    </>
  );
}

export function InviteList() {
  const { t } = useTranslation();
  const labels = useLabels();
  const queryClient = useQueryClient();
  const show = useNoticeStore((state) => state.show);
  const invites = useQuery(UserService.method.listInvites);
  const revoke = useMutation(UserService.method.revokeInvite);
  const [revoking, setRevoking] = useState<{ invite: Invite; button: HTMLElement }>();
  const id = useId();

  const content = () => {
    if (!invites.data) {
      return invites.isError ? (
        <LoadError error={invites.error} onRetry={invites.refetch} />
      ) : (
        <Loading />
      );
    }
    if (invites.data.invites.length === 0) {
      return <p className="text-sm text-muted-foreground">{t("invites.empty")}</p>;
    }
    return (
      <DataTable
        label={t("invites.title")}
        rows={invites.data.invites}
        rowKey={(invite) => invite.id}
        columns={[
          { header: t("fields.email") },
          { header: t("fields.name") },
          { header: t("fields.role") },
          { header: t("invites.expires") },
          { header: t("users.actions"), hideHeader: true, className: "text-right" },
        ]}
        renderCells={(invite) => {
          const expires = toDate(invite.expiresAt);
          return [
            invite.email,
            invite.name,
            labels.role(invite.role),
            expires && formatDateTime(expires),
            <Button
              key="revoke"
              variant="outline"
              size="sm"
              aria-label={t("invites.revokeName", { email: invite.email })}
              onClick={(event) => setRevoking({ invite, button: event.currentTarget })}
            >
              {t("invites.revoke")}
            </Button>,
          ];
        }}
      />
    );
  };

  return (
    <section aria-labelledby={id} className="space-y-3">
      <h2 id={id} tabIndex={-1} className="rounded-sm text-lg font-medium">
        {t("invites.title")}
      </h2>
      {content()}
      {revoking && (
        <ConfirmDialog
          title={t("invites.revokeTitle", { email: revoking.invite.email })}
          description={t("invites.revokeText")}
          confirmLabel={t("invites.revoke")}
          onConfirm={async () => {
            await revoke.mutateAsync({ inviteId: revoking.invite.id });
            await queryClient.invalidateQueries();
            show(t("invites.revoked", { email: revoking.invite.email }));
          }}
          onClose={() => setRevoking(undefined)}
          returnFocus={returnFocusTo(revoking.button, `[id="${id}"]`)}
        />
      )}
    </section>
  );
}

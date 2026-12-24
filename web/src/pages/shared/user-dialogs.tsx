import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState, useId } from "react";
import { useTranslation } from "react-i18next";
import {
  ConfirmDialog,
  DialogButtons,
  ModalDialog,
  type ReturnFocus,
  rendered,
  returnFocusTo,
} from "@/components/dialogs";
import { useAppForm, useServerError } from "@/components/form";
import { CopyField } from "@/components/copy-field";
import { LoadError, Loading } from "@/components/query-state";
import { Button } from "@/components/ui/button";
import { Role, type User } from "@/gen/cmsy/v1/types_pb";
import { UserService } from "@/gen/cmsy/v1/users_pb";
import { formatDateTime, toDate } from "@/lib/format";
import { toRole, useLabels } from "@/lib/labels";
import { useNoticeStore } from "@/stores/notices";
import { SessionList } from "./session-list";

export interface UserDialogProps {
  user: User;
  /** Loads the lists again after a change. */
  onDone: () => Promise<unknown>;
  onClose: () => void;
  returnFocus?: ReturnFocus;
}

export const displayName = (user: User) => user.name || user.email;

/** A form that only selects a role. It is for approval and for a role change. */
function RoleDialog({
  user,
  title,
  description,
  submitLabel,
  initialRole,
  save,
  onClose,
  returnFocus,
}: Omit<UserDialogProps, "onDone"> & {
  title: string;
  description: string;
  submitLabel: string;
  initialRole: Role;
  save: (role: Role) => Promise<unknown>;
}) {
  const { t } = useTranslation();
  const labels = useLabels();
  const server = useServerError();

  const form = useAppForm({
    defaultValues: { role: String(initialRole) },
    onSubmit: async ({ value }) => {
      if (await server.run(() => save(toRole(value.role)))) {
        await rendered();
        onClose();
      }
    },
  });

  return (
    <ModalDialog
      title={title}
      description={description}
      onClose={onClose}
      returnFocus={returnFocus}
    >
      <form.AppForm>
        <form.Form server={server}>
          <form.FormError />
          <form.AppField name="role">
            {(field) => (
              <field.SelectField
                label={t("fields.role")}
                options={labels.roleOptions}
                help={user.email}
              />
            )}
          </form.AppField>
          <DialogButtons onCancel={onClose}>
            <form.SubmitButton>{submitLabel}</form.SubmitButton>
          </DialogButtons>
        </form.Form>
      </form.AppForm>
    </ModalDialog>
  );
}

export function ApproveDialog({ user, onDone, onClose, returnFocus }: UserDialogProps) {
  const { t } = useTranslation();
  const show = useNoticeStore((state) => state.show);
  const approve = useMutation(UserService.method.approveUser);
  const name = displayName(user);

  return (
    <RoleDialog
      user={user}
      title={t("users.approveTitle", { name })}
      description={t(user.emailUnverified ? "users.approveUnverified" : "users.approveText", {
        email: user.email,
      })}
      submitLabel={t("users.approve")}
      initialRole={Role.WRITER}
      save={async (role) => {
        await approve.mutateAsync({ userId: user.id, role });
        await onDone();
        show(t("users.done.approved", { name }));
      }}
      onClose={onClose}
      returnFocus={returnFocus}
    />
  );
}

export function ChangeRoleDialog({ user, onDone, onClose, returnFocus }: UserDialogProps) {
  const { t } = useTranslation();
  const show = useNoticeStore((state) => state.show);
  const change = useMutation(UserService.method.changeUserRole);
  const name = displayName(user);

  return (
    <RoleDialog
      user={user}
      title={t("users.changeRoleTitle", { name })}
      description={t("users.changeRoleText")}
      submitLabel={t("users.changeRole")}
      initialRole={user.role}
      save={async (role) => {
        await change.mutateAsync({ userId: user.id, role });
        await onDone();
        show(t("users.done.roleChanged", { name }));
      }}
      onClose={onClose}
      returnFocus={returnFocus}
    />
  );
}

export function RejectDialog({ user, onDone, onClose, returnFocus }: UserDialogProps) {
  const { t } = useTranslation();
  const show = useNoticeStore((state) => state.show);
  const reject = useMutation(UserService.method.rejectUser);
  const name = displayName(user);

  return (
    <ConfirmDialog
      title={t("users.rejectTitle", { name })}
      description={t("users.rejectText", { email: user.email })}
      confirmLabel={t("users.reject")}
      onConfirm={async () => {
        await reject.mutateAsync({ userId: user.id });
        await onDone();
        show(t("users.done.rejected", { name }));
      }}
      onClose={onClose}
      returnFocus={returnFocus}
    />
  );
}

export function DisableDialog({ user, onDone, onClose, returnFocus }: UserDialogProps) {
  const { t } = useTranslation();
  const show = useNoticeStore((state) => state.show);
  const disable = useMutation(UserService.method.disableUser);
  const name = displayName(user);

  return (
    <ConfirmDialog
      title={t("users.disableTitle", { name })}
      description={t("users.disableText", { email: user.email })}
      confirmLabel={t("users.disable")}
      onConfirm={async () => {
        await disable.mutateAsync({ userId: user.id });
        await onDone();
        show(t("users.done.disabled", { name }));
      }}
      onClose={onClose}
      returnFocus={returnFocus}
    />
  );
}

export function ResetLinkDialog({ user, onDone, onClose, returnFocus }: UserDialogProps) {
  const { t } = useTranslation();
  const server = useServerError();
  const create = useMutation(UserService.method.createPasswordReset);
  const name = displayName(user);

  // The link is a secret. It is only in the state of this dialog.
  if (create.data) {
    const expires = toDate(create.data.expiresAt);
    return (
      <ModalDialog
        title={t("users.resetReady", { name })}
        description={t("users.resetOnce")}
        onClose={onClose}
        returnFocus={returnFocus}
      >
        <CopyField
          label={t("users.resetLinkLabel")}
          value={create.data.link}
          help={expires && `${t("invites.expires")}: ${formatDateTime(expires)}`}
        />
        <div className="flex justify-end">
          <Button onClick={onClose}>{t("common.done")}</Button>
        </div>
      </ModalDialog>
    );
  }
  return (
    <ModalDialog
      title={t("users.resetTitle", { name })}
      description={t("users.resetText")}
      onClose={onClose}
      returnFocus={returnFocus}
    >
      {server.error && <p role="alert">{server.error.message}</p>}
      <DialogButtons onCancel={onClose}>
        <Button
          disabled={create.isPending}
          focusableWhenDisabled
          onClick={() =>
            void server.run(async () => {
              await create.mutateAsync({ userId: user.id });
              await onDone();
            })
          }
        >
          {t("users.resetCreate")}
        </Button>
      </DialogButtons>
    </ModalDialog>
  );
}

export function SessionsDialog({ user, onDone, onClose, returnFocus }: UserDialogProps) {
  const { t } = useTranslation();
  const show = useNoticeStore((state) => state.show);
  const sessions = useQuery(UserService.method.listUserSessions, { userId: user.id });
  const end = useMutation(UserService.method.endUserSession);
  const endAll = useMutation(UserService.method.endUserSessions);
  const [asking, setAsking] = useState<HTMLElement>();
  const closeId = useId();
  const name = displayName(user);

  return (
    <ModalDialog
      title={t("sessions.titleFor", { name })}
      description={user.email}
      onClose={onClose}
      returnFocus={returnFocus}
    >
      {sessions.data ? (
        <SessionList
          sessions={sessions.data.sessions}
          endText={(session, device) =>
            session.current ? t("sessions.endCurrentText") : t("sessions.endText", { device })
          }
          onEnd={async (session) => {
            await end.mutateAsync({ userId: user.id, sessionId: session.id });
            await onDone();
            show(t("sessions.ended"));
          }}
        />
      ) : sessions.isError ? (
        <LoadError error={sessions.error} onRetry={sessions.refetch} />
      ) : (
        <Loading />
      )}
      <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
        <Button id={closeId} variant="outline" onClick={onClose}>
          {t("common.close")}
        </Button>
        {sessions.data && sessions.data.sessions.length > 0 && (
          <Button variant="destructive" onClick={(event) => setAsking(event.currentTarget)}>
            {t("sessions.endAll")}
          </Button>
        )}
      </div>
      {asking && (
        <ConfirmDialog
          title={t("sessions.endAllTitle", { name })}
          description={t("sessions.endAllText", { name })}
          confirmLabel={t("sessions.endAll")}
          onConfirm={async () => {
            await endAll.mutateAsync({ userId: user.id });
            await onDone();
            show(t("sessions.endedAll"));
          }}
          onClose={() => setAsking(undefined)}
          returnFocus={returnFocusTo(asking, `[id="${closeId}"]`)}
        />
      )}
    </ModalDialog>
  );
}

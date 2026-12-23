import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate, useSearchParams } from "react-router";
import { useScope, useScopes } from "@/api/scope-context";
import {
  ConfirmDialog,
  DialogButtons,
  ModalDialog,
  type ReturnFocus,
  returnFocusTo,
} from "@/components/dialogs";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { PageHeading } from "@/components/page-heading";
import { LoadError, Loading } from "@/components/query-state";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { ProfileService } from "@/gen/cmsy/v1/profile_pb";
import { browser } from "@/lib/browser";
import { loginPath } from "@/lib/paths";
import { useProviderErrorText } from "@/lib/provider-error";
import { useNoticeStore } from "@/stores/notices";
import { useTenant } from "../public/tenant-context";
import { useMe } from "./me";
import { SessionList } from "./session-list";

function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();

  return (
    <section aria-labelledby={id} className="space-y-4 border-t pt-6">
      <h2 id={id} className="text-lg font-medium">
        {title}
      </h2>
      {children}
    </section>
  );
}

function NameForm() {
  const { t } = useTranslation();
  const { user } = useMe();
  const queryClient = useQueryClient();
  const validators = useValidators();
  const server = useServerError();
  const show = useNoticeStore((state) => state.show);
  const update = useMutation(ProfileService.method.updateName);

  const form = useAppForm({
    defaultValues: { name: user?.name ?? "" },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(async () => {
        await update.mutateAsync(value);
        await queryClient.invalidateQueries();
        show(t("common.saved"));
      });
    },
  });

  return (
    <form.AppForm>
      <form.Form server={server}>
        <form.FormError />
        <form.AppField name="name" validators={{ onDynamic: validators.text(200) }}>
          {(field) => <field.TextField label={t("fields.name")} autoComplete="name" required />}
        </form.AppField>
        <form.SubmitButton>{t("profile.saveName")}</form.SubmitButton>
      </form.Form>
    </form.AppForm>
  );
}

function PasswordForm({ email, linked }: { email: string; linked: boolean }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const validators = useValidators();
  const server = useServerError();
  const show = useNoticeStore((state) => state.show);
  const change = useMutation(ProfileService.method.changePassword);

  const form = useAppForm({
    defaultValues: { currentPassword: "", newPassword: "" },
    validationLogic,
    onSubmit: async ({ value, formApi }) => {
      await server.run(
        async () => {
          await change.mutateAsync(value);
          formApi.reset();
          await queryClient.invalidateQueries();
          show(t("profile.passwordChanged"));
        },
        { [ErrorReason.WRONG_PASSWORD]: "currentPassword" },
      );
    },
  });

  return (
    <form.AppForm>
      <form.Form server={server}>
        <p className="text-sm text-muted-foreground">{t("profile.passwordLead")}</p>
        {linked && <p className="text-sm text-muted-foreground">{t("profile.passwordUnlinks")}</p>}
        <form.FormError />
        {/* Password managers need the user name in the same form. */}
        <input type="text" autoComplete="username" value={email} readOnly hidden />
        <form.AppField name="currentPassword" validators={{ onDynamic: validators.required }}>
          {(field) => (
            <field.PasswordField
              label={t("fields.currentPassword")}
              autoComplete="current-password"
              required
            />
          )}
        </form.AppField>
        <form.AppField name="newPassword" validators={{ onDynamic: validators.newPassword }}>
          {(field) => (
            <field.PasswordField
              label={t("fields.newPassword")}
              help={t("fields.passwordHelp")}
              autoComplete="new-password"
              required
            />
          )}
        </form.AppField>
        <form.SubmitButton>{t("profile.changePassword")}</form.SubmitButton>
      </form.Form>
    </form.AppForm>
  );
}

/**
 * Asks for the password and then opens the provider. A stolen session alone must
 * not connect another way to sign in.
 */
function ConnectDialog({
  label,
  email,
  onClose,
  returnFocus,
}: {
  label: string;
  email: string;
  onClose: () => void;
  returnFocus: ReturnFocus;
}) {
  const { t } = useTranslation();
  const validators = useValidators();
  const server = useServerError();
  const link = useMutation(ProfileService.method.startProviderLink);

  const form = useAppForm({
    defaultValues: { currentPassword: "" },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(
        async () => {
          const { url } = await link.mutateAsync(value);
          browser.assign(url);
        },
        { [ErrorReason.WRONG_PASSWORD]: "currentPassword" },
      );
    },
  });

  return (
    <ModalDialog
      title={t("profile.connectTitle", { label })}
      description={t("profile.connectText")}
      onClose={onClose}
      returnFocus={returnFocus}
    >
      <form.AppForm>
        <form.Form server={server}>
          <form.FormError />
          {/* Password managers need the user name in the same form. */}
          <input type="text" autoComplete="username" value={email} readOnly hidden />
          <form.AppField name="currentPassword" validators={{ onDynamic: validators.required }}>
            {(field) => (
              <field.PasswordField
                label={t("fields.currentPassword")}
                autoComplete="current-password"
                required
              />
            )}
          </form.AppField>
          <DialogButtons onCancel={onClose}>
            <form.SubmitButton>{t("profile.connectContinue")}</form.SubmitButton>
          </DialogButtons>
        </form.Form>
      </form.AppForm>
    </ModalDialog>
  );
}

/** Connects the account with the login provider of the tenant, or removes that. */
function ProviderSection() {
  const { t } = useTranslation();
  const tenant = useTenant();
  const { user, providerLinked } = useMe();
  const queryClient = useQueryClient();
  const providerErrorText = useProviderErrorText();
  const show = useNoticeStore((state) => state.show);
  const [search] = useSearchParams();
  const [asking, setAsking] = useState<HTMLElement>();
  const [connecting, setConnecting] = useState<HTMLElement>();
  const unlink = useMutation(ProfileService.method.unlinkProvider);

  if (!tenant || (!tenant.providerLabel && !providerLinked)) {
    return null;
  }
  const error = search.get("error");
  const label = tenant.providerLabel || t("profile.connectDefault");

  return (
    <Section title={t("profile.providerSection")}>
      {search.get("linked") === "1" && providerLinked && (
        <Alert>
          <AlertDescription>{t("profile.justLinked")}</AlertDescription>
        </Alert>
      )}
      {error && (
        <Alert variant="destructive">
          <AlertDescription>{providerErrorText(error)}</AlertDescription>
        </Alert>
      )}
      <p className="text-sm text-muted-foreground">
        {providerLinked ? t("profile.providerLinked") : t("profile.providerNotLinked")}
      </p>
      {providerLinked ? (
        <>
          <Button
            variant="outline"
            disabled={!user?.hasPassword}
            onClick={(event) => setAsking(event.currentTarget)}
          >
            {t("profile.disconnect")}
          </Button>
          {!user?.hasPassword && (
            <p className="text-sm text-muted-foreground">{t("profile.disconnectNeedsPassword")}</p>
          )}
        </>
      ) : (
        <>
          <Button
            variant="outline"
            className="h-auto min-h-8 py-1 whitespace-normal"
            disabled={!user?.hasPassword}
            onClick={(event) => setConnecting(event.currentTarget)}
          >
            {t("profile.connect", { label })}
          </Button>
          {!user?.hasPassword && (
            <p className="text-sm text-muted-foreground">{t("profile.connectNeedsPassword")}</p>
          )}
        </>
      )}
      {connecting && (
        <ConnectDialog
          label={label}
          email={user?.email ?? ""}
          onClose={() => setConnecting(undefined)}
          returnFocus={returnFocusTo(connecting)}
        />
      )}
      {asking && (
        <ConfirmDialog
          title={t("profile.disconnectTitle")}
          description={t("profile.disconnectText")}
          confirmLabel={t("profile.disconnect")}
          onConfirm={async () => {
            await unlink.mutateAsync({});
            await queryClient.invalidateQueries();
            show(t("profile.disconnected"));
          }}
          onClose={() => setAsking(undefined)}
          returnFocus={returnFocusTo(asking)}
        />
      )}
    </Section>
  );
}

function MySessions() {
  const { t } = useTranslation();
  const scope = useScope();
  const scopes = useScopes();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const show = useNoticeStore((state) => state.show);
  const sessions = useQuery(ProfileService.method.listMySessions);
  const end = useMutation(ProfileService.method.endMySession);
  const endOthers = useMutation(ProfileService.method.endMyOtherSessions);
  const [asking, setAsking] = useState<HTMLElement>();

  if (!sessions.data) {
    return sessions.isError ? (
      <LoadError error={sessions.error} onRetry={sessions.refetch} />
    ) : (
      <Loading />
    );
  }
  return (
    <>
      <SessionList
        sessions={sessions.data.sessions}
        endText={(session, device) =>
          session.current ? t("sessions.endCurrentText") : t("sessions.endText", { device })
        }
        onEnd={async (session) => {
          await end.mutateAsync({ sessionId: session.id });
          if (session.current) {
            await navigate(loginPath(scope));
            scopes.reset();
            return;
          }
          await queryClient.invalidateQueries();
          show(t("sessions.ended"));
        }}
      />
      {sessions.data.sessions.some((session) => !session.current) && (
        <Button variant="outline" onClick={(event) => setAsking(event.currentTarget)}>
          {t("sessions.endOthers")}
        </Button>
      )}
      {asking && (
        <ConfirmDialog
          title={t("sessions.endOthersTitle")}
          description={t("sessions.endOthersText")}
          confirmLabel={t("sessions.endOthers")}
          onConfirm={async () => {
            await endOthers.mutateAsync({});
            await queryClient.invalidateQueries();
            show(t("sessions.endedAll"));
          }}
          onClose={() => setAsking(undefined)}
          returnFocus={returnFocusTo(asking)}
        />
      )}
    </>
  );
}

export function ProfilePage() {
  const { t } = useTranslation();
  const { user, providerLinked } = useMe();

  return (
    <div className="max-w-lg space-y-6">
      <PageHeading title={t("profile.title")}>
        <span className="wrap-anywhere">{user?.email}</span>
      </PageHeading>
      <Section title={t("profile.nameSection")}>
        <NameForm />
      </Section>
      <Section title={t("profile.passwordSection")}>
        {user?.hasPassword ? (
          <PasswordForm email={user.email} linked={providerLinked} />
        ) : (
          <p className="text-sm text-muted-foreground">{t("profile.noPassword")}</p>
        )}
      </Section>
      <ProviderSection />
      <Section title={t("sessions.title")}>
        <MySessions />
      </Section>
    </div>
  );
}

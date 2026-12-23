import { createClient } from "@connectrpc/connect";
import { useMutation, useTransport } from "@connectrpc/connect-query";
import { useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { errorDetail } from "@/api/errors";
import { useScope, useScopes } from "@/api/scope-context";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { PageFrame } from "@/components/page-frame";
import { PageHeading } from "@/components/page-heading";
import { LoadError, Loading } from "@/components/query-state";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { AuthService, type GetInviteResponse } from "@/gen/cmsy/v1/auth_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { useLabels } from "@/lib/labels";
import { homePath } from "@/lib/paths";
import { useLinkToken } from "@/lib/use-link-token";
import { LinkMissing } from "./link-missing";

function AcceptForm({ token, invite }: { token: string; invite: GetInviteResponse }) {
  const { t } = useTranslation();
  const scope = useScope();
  const scopes = useScopes();
  const navigate = useNavigate();
  const validators = useValidators();
  const server = useServerError();
  const accept = useMutation(AuthService.method.acceptInvite);
  const emailId = useId();

  const form = useAppForm({
    defaultValues: { name: invite.name, password: "" },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(async () => {
        await accept.mutateAsync({ ...value, token });
        scopes.reset();
        await navigate(homePath(scope), { replace: true });
      });
    },
  });

  return (
    <form.AppForm>
      <form.Form server={server}>
        <form.FormError />
        {/* Password managers need the user name in the same form. */}
        <div className="space-y-2">
          <Label htmlFor={emailId}>{t("fields.email")}</Label>
          <Input id={emailId} type="email" autoComplete="username" readOnly value={invite.email} />
        </div>
        <form.AppField name="name" validators={{ onDynamic: validators.text(200) }}>
          {(field) => <field.TextField label={t("fields.name")} autoComplete="name" required />}
        </form.AppField>
        <form.AppField name="password" validators={{ onDynamic: validators.newPassword }}>
          {(field) => (
            <field.PasswordField
              label={t("fields.password")}
              help={t("fields.passwordHelp")}
              autoComplete="new-password"
              required
            />
          )}
        </form.AppField>
        <form.SubmitButton className="w-full">{t("invite.submit")}</form.SubmitButton>
      </form.Form>
    </form.AppForm>
  );
}

function Invite({ token }: { token: string }) {
  const { t } = useTranslation();
  const labels = useLabels();
  const transport = useTransport();
  const id = useId();
  // The token is not in the key: the cache must not keep it.
  const invite = useQuery({
    queryKey: ["invite", id],
    queryFn: () => createClient(AuthService, transport).getInvite({ token }),
    meta: { public: true },
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  });

  if (invite.data) {
    return (
      <div className="space-y-6">
        <PageHeading title={t("invite.title", { tenant: invite.data.tenantName })}>
          {t("invite.lead", { role: labels.role(invite.data.role) })}
        </PageHeading>
        <AcceptForm token={token} invite={invite.data} />
      </div>
    );
  }
  if (errorDetail(invite.error)?.reason === ErrorReason.INVITE_INVALID) {
    return <PageHeading title={t("invite.invalidTitle")}>{t("invite.invalidText")}</PageHeading>;
  }
  return invite.isError ? <LoadError error={invite.error} onRetry={invite.refetch} /> : <Loading />;
}

export function InvitePage() {
  const scope = useScope();
  const token = useLinkToken();

  return (
    <PageFrame home={homePath(scope)}>
      {token ? <Invite key={token} token={token} /> : <LinkMissing />}
    </PageFrame>
  );
}
